// SPDX-License-Identifier: AGPL-3.0-only

package loki

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/httpretry"
)

func TestHTTPConnectionReuse(t *testing.T) {
	for _, tc := range []struct {
		name           string
		senders, waves int
		body           string
	}{
		{"success_body", 1, 10, "accepted"},
		{"concurrent_waves", 8, 25, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var dials, requests atomic.Int32
			// No response until every sender in this wave holds a connection.
			// A new wave starts only once every Write in the last one returned.
			ready := make([]chan struct{}, tc.waves)
			for i := range ready {
				ready[i] = make(chan struct{})
			}
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				n := int(requests.Add(1))
				if n > tc.senders*tc.waves {
					t.Error("unexpected extra push")
					return
				}
				barrier := ready[(n-1)/tc.senders]
				if n%tc.senders == 0 {
					close(barrier)
				}
				select {
				case <-barrier:
					_, _ = io.WriteString(w, tc.body)
				case <-r.Context().Done():
				}
			}))
			srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateNew {
					dials.Add(1)
				}
			}
			srv.Start()
			defer srv.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			s := New(srv.URL, "", "", false)
			batch := []Stream{{Labels: map[string]string{"job": "test"}, Lines: []Line{{Body: "synthetic"}}}}
			results := make(chan error, tc.senders)
			for range tc.waves {
				for range tc.senders {
					go func() { results <- s.Write(ctx, batch) }()
				}
				for range tc.senders {
					if err := <-results; err != nil {
						t.Fatal(err)
					}
				}
			}
			if got := int(requests.Load()); got != tc.senders*tc.waves {
				t.Fatalf("got %d pushes, want %d", got, tc.senders*tc.waves)
			}
			t.Logf("%d pushes over %d TCP dials", requests.Load(), dials.Load())
			if int(dials.Load()) != tc.senders {
				t.Errorf("HTTP/1.1 connection churn: got %d dials, want %d", dials.Load(), tc.senders)
			}
		})
	}
}

type successTransport struct{ body *strings.Reader }

func (tr successTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	_ = req.Body.Close()
	return &http.Response{StatusCode: http.StatusAccepted, Body: io.NopCloser(tr.body)}, nil
}

func TestBoundedSuccessRead(t *testing.T) {
	// Close can itself drain a small response in net/http. Measure the
	// sink's read independently, including when the gateway sends too much.
	previous := http.DefaultTransport
	defer func() { http.DefaultTransport = previous }()
	for _, size := range []int{8, 1 << 20} {
		body := strings.NewReader(strings.Repeat("x", size))
		http.DefaultTransport = successTransport{body}
		s := New("http://loki.invalid", "", "", false)
		s.SetDelivery(httpretry.DefaultDelivery())
		if err := s.Write(t.Context(), []Stream{{Lines: []Line{{Body: "synthetic"}}}}); err != nil {
			t.Fatal(err)
		}
		if got := size - body.Len(); got != min(size, 64<<10) {
			t.Errorf("Loki success body: consumed %d of %d bytes, want %d", got, size, min(size, 64<<10))
		}
	}
}
