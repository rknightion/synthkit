// SPDX-License-Identifier: AGPL-3.0-only

package otlp

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/ha"
	"github.com/rknightion/synthkit/internal/operationalerr"
	"github.com/rknightion/synthkit/internal/pushhook"
	"github.com/rknightion/synthkit/internal/pushstatus"
	"github.com/rknightion/synthkit/internal/sink/httpretry"
	"google.golang.org/protobuf/encoding/protowire"
)

func TestLogRejectionReason(t *testing.T) {
	// Loki OTLPError sends google.rpc.Status with the zero code omitted.
	status := func(message string) string {
		return string(protowire.AppendString([]byte{0x12}, message))
	}
	const age = "entry for stream 'private' has timestamp too old: 2025-01-01T00:00:00Z, oldest acceptable timestamp is: 2025-01-02T00:00:00Z"
	const rate = "ingestion rate limit exceeded for user private (limit: 100 bytes/sec)"
	const old = "greater_than_max_sample_age"
	for _, tc := range []struct {
		name   string
		status int
		body   string
		code   operationalerr.Code
		ack    pushhook.AckStatus
	}{
		{"age", 400, status(age), old, pushhook.AckUnknown},
		{"grouped", 400, status(strings.Repeat("2 errors like: "+age+"; ", 10)), old, pushhook.AckUnknown},
		{"rate", 400, status(rate), "rate_limited", pushhook.AckUnknown},
		{"unknown", 400, status("private entry too far behind"), "rejected", pushhook.AckUnknown},
		{"beyond bound", 400, status(strings.Repeat("x", 512) + age), "rejected", pushhook.AckUnknown},
		{"details only", 400, string(protowire.AppendString([]byte{0x1a}, age)), "rejected", pushhook.AckUnknown},
		{"partial", 200, `{"partialSuccess":{"rejectedLogRecords":"1","errorMessage":"private"}}`, "rejected", pushhook.AckPartial},
		{"retry", 429, status(rate), "", pushhook.AckUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, received, _ := payloadReceiver(t, 4096, func(w http.ResponseWriter, n int) {
				if n > 1 {
					w.WriteHeader(204)
					return
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			s.SetDelivery(httpretry.Delivery{Gate: ha.AlwaysLeader{}, HTTPTimeout: time.Second, RetryMaxElapsed: 400 * time.Millisecond})
			store := pushstatus.NewStore()
			s.Observe = store.Observer()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			err := s.Write(ctx, payloadFixture())
			bodies := received()
			stat := store.Snapshot()[0]
			if stat.Pushes != 1 || stat.LastItems != 10 || stat.LastAcknowledgement.Status != tc.ack {
				t.Fatalf("unexpected log receipt: %+v", stat)
			}
			if tc.status == 429 {
				if len(bodies) != 2 || !bytes.Equal(bodies[0], bodies[1]) || stat.LastStatus != 204 || stat.Failures != 0 || stat.TotalItems != 10 {
					t.Fatalf("retry: %d requests, %+v", len(bodies), stat)
				}
			} else if len(bodies) != 1 || stat.LastStatus != tc.status || stat.Failures != 1 || stat.TotalItems != 0 {
				t.Fatalf("rejection: %d requests, %+v", len(bodies), stat)
			}
			if tc.ack == pushhook.AckPartial && (stat.LastAcknowledgement.Accepted != 9 || stat.LastAcknowledgement.Rejected != 1) {
				t.Fatalf("partial receipt: %+v", stat.LastAcknowledgement)
			}
			if got := operationalerr.CodeOf(err); got != tc.code || stat.LastErrorCode != tc.code {
				t.Fatalf("write code %q, history code %q, want %q", got, stat.LastErrorCode, tc.code)
			}
			if stat.LastError != operationalerr.Message(tc.code) || (err != nil && err.Error() != stat.LastError) {
				t.Fatal("receiver text escaped fixed operational message")
			}
		})
	}
}

func TestLogRejectionReasonReadBound(t *testing.T) {
	r := &boundedAckReader{remaining: 20 << 20}
	if code := logRejection(r); code != operationalerr.CodeRejected || r.read > 512 {
		t.Fatalf("oversized invalid response: read=%d code=%q", r.read, code)
	}
}
