// SPDX-License-Identifier: AGPL-3.0-only

package control

import (
	"context"
	"encoding/json"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/config"
	"github.com/rknightion/synthkit/internal/ha"
	"github.com/rknightion/synthkit/internal/preflight"
)

func probeConfig(base string) *config.Config {
	return &config.Config{
		Token:     "sink-canary",
		PromRWURL: base + "/api/prom/push", PromUser: "111",
		LokiURL: base + "/loki/api/v1/push", LokiUser: "222",
		OTLPEndpoint: base + "/otlp", OTLPUser: "333",
	}
}

func connectionRequest(h http.Handler, method, query, body, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/control/preflight"+query, strings.NewReader(body))
	if token != "" {
		r.SetBasicAuth("control", token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func checkReport(t *testing.T, w *httptest.ResponseRecorder, want map[string]string) {
	t.Helper()
	var got map[string]string
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || !maps.Equal(got, want) {
		t.Fatalf("unexpected preflight response %d %q, want %v", w.Code, w.Body.String(), want)
	}
}

func TestControlPreflight(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		user, token, ok := r.BasicAuth()
		if !ok || token != "sink-canary" || r.Method != "POST" {
			t.Error("missing configured probe credentials or wrong method")
		}
		switch r.URL.Path + " " + user {
		case "/api/prom/push 111":
			w.WriteHeader(401)
		case "/loki/api/v1/push 222":
			w.WriteHeader(403)
		case "/otlp/v1/traces 333":
			w.WriteHeader(404)
		default:
			t.Error("unexpected probe target or user")
		}
		_, _ = w.Write([]byte("upstream-canary"))
	}))
	defer srv.Close()
	opts := preflight.Options{Client: srv.Client()}
	cfg := probeConfig(srv.URL)
	h := NewHandler(NewStore(""), nil, "control-canary").SetPreflight(cfg, opts)
	for _, tc := range []struct {
		method, query, body, token string
		want                       int
	}{
		{"POST", "", "", "", 401},
		{"POST", "", "", "wrong", 401},
		{"GET", "", "", "control-canary", 405},
		{"POST", "?lane=loki", "", "control-canary", 400},
		{"POST", "", "{\"token\":\"private-canary\"}", "control-canary", 400},
	} {
		w := connectionRequest(h, tc.method, tc.query, tc.body, tc.token)
		if w.Code != tc.want || strings.Contains(w.Body.String(), "canary") || strings.Contains(w.Body.String(), srv.URL) {
			t.Fatalf("%s: got %d %q, want %d", tc.method, w.Code, w.Body.String(), tc.want)
		}
	}
	open := NewHandler(NewStore(""), nil, "").SetPreflight(cfg, opts)
	if w := connectionRequest(open, "POST", "", "", ""); w.Code != 401 {
		t.Fatalf("token-free POST: %d", w.Code)
	}
	invalid := probeConfig(srv.URL)
	invalid.OTLPEndpoint += "/private-canary"
	for _, bad := range []*config.Config{nil, {}, invalid} {
		handler := NewHandler(NewStore(""), nil, "control-canary").SetPreflight(bad, opts)
		checkReport(t, connectionRequest(handler, "POST", "", "", "control-canary"), map[string]string{"code": "not-configured"})
	}
	if calls.Load() != 0 {
		t.Fatal("unexpected probe before valid authorised POST")
	}
	checkReport(t, connectionRequest(h, "POST", "", "", "control-canary"), map[string]string{"prometheus": "http-401", "loki": "http-403", "otlp": "endpoint-path"})
	if calls.Load() != 3 {
		t.Fatalf("got %d probes, want 3", calls.Load())
	}
}

type probeTransport func(*http.Request) (*http.Response, error)

func (f probeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestControlPreflightOverlapAndRecovery(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	client := &http.Client{Transport: probeTransport(func(r *http.Request) (*http.Response, error) {
		switch calls.Add(1) {
		case 1:
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return nil, &net.DNSError{Name: "private-canary.invalid"}
		case 2:
			return nil, context.DeadlineExceeded
		}
		return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
	})}
	h := NewHandler(NewStore(""), nil, "control-canary").SetHA(ha.AlwaysLeader{}, ha.Bounded{}).
		SetPreflight(probeConfig("https://private-canary.invalid"), preflight.Options{Client: client})
	post := func() *httptest.ResponseRecorder { return connectionRequest(h, "POST", "", "", "control-canary") }
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- post() }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("probe did not start")
	}
	overlap := post()
	close(release)
	checkReport(t, <-done, map[string]string{"prometheus": "dns", "loki": "timeout", "otlp": "ready"})
	if overlap.Code != 409 {
		t.Fatalf("concurrent POST: %d", overlap.Code)
	}
	checkReport(t, post(), map[string]string{"prometheus": "ready", "loki": "ready", "otlp": "ready"})
	if calls.Load() != 6 {
		t.Fatalf("got %d probes, want 6", calls.Load())
	}
}
