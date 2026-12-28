// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func gzipSessionUpload(t *testing.T, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSessionCollectorInterruptedUpload(t *testing.T) {
	// ExportMetricsServiceRequest with one ResourceMetrics containing an empty Resource.
	body := gzipSessionUpload(t, []byte{0x0a, 0x02, 0x0a, 0x00})
	collector := &sessionCollector{t: t, api: &namedLeaseRecorder{}, process: "fixture", buffering: true}
	srv := httptest.NewServer(collector)
	defer srv.Close()

	const timeout = 5 * time.Second
	addr := srv.Listener.Addr().String()
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(conn, "POST /v1/metrics HTTP/1.1\r\nHost: %s\r\nContent-Encoding: gzip\r\nContent-Length: %d\r\n\r\n%s",
		addr, len(body), body[:len(body)-1]); err != nil {
		t.Fatal(err)
	}
	// Interrupt the upload during the gzip trailer. Keep the read side open
	// to verify that the receiver never acknowledges this request as accepted.
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("interrupted upload got HTTP %d, want 400", resp.StatusCode)
	}
	collector.mu.Lock()
	defer collector.mu.Unlock()
	if len(collector.pending) != 0 || len(collector.observations) != 0 {
		t.Errorf("interrupted upload entered the observer: pending=%d observations=%d", len(collector.pending), len(collector.observations))
	}
}

// Capture the receiver's test failures so a negative control can assert on them.
type sessionUploadReport struct {
	*testing.T
	failures []string
}

func (r *sessionUploadReport) Errorf(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}

func TestSessionCollectorMalformedUpload(t *testing.T) {
	body := gzipSessionUpload(t, []byte{0x0a, 0x02, 0x0a, 0x00})
	for _, tc := range []struct {
		name, diagnostic string
		body             []byte
	}{
		// The interrupted fixture sends the same bytes with a larger Content-Length.
		{name: "gzip", diagnostic: "decode gzip", body: body[:len(body)-1]},
		// A valid first resource is followed by a second field with a missing length.
		{name: "protobuf", diagnostic: "decode protobuf", body: gzipSessionUpload(t, []byte{0x0a, 0x02, 0x0a, 0x00, 0x0a})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := &sessionUploadReport{T: t}
			collector := &sessionCollector{t: report, api: &namedLeaseRecorder{}}
			req := httptest.NewRequest(http.MethodPost, "/v1/metrics", bytes.NewReader(tc.body))
			req.Header.Set("Content-Encoding", "gzip")
			collector.ServeHTTP(httptest.NewRecorder(), req)
			if len(report.failures) != 1 || !strings.Contains(report.failures[0], tc.diagnostic) {
				t.Errorf("malformed complete upload should fail at %s, got %v", tc.diagnostic, report.failures)
			}
			if len(collector.pending) != 0 || len(collector.observations) != 0 {
				t.Errorf("malformed upload entered the observer: pending=%d observations=%d", len(collector.pending), len(collector.observations))
			}
		})
	}
}
