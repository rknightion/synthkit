// SPDX-License-Identifier: AGPL-3.0-only

package control

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnlistedBrowserOriginIsNotTrusted(t *testing.T) {
	for _, token := range []string{"", "secret"} {
		st := NewStore(filepath.Join(t.TempDir(), "x.json"))
		h := NewHandler(st, nil, token)
		do := func(method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
			req := httptest.NewRequest(method, path, strings.NewReader(body))
			if token != "" {
				req.SetBasicAuth("control", token)
			}
			for k, v := range headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			return rec
		}
		foreign := map[string]string{"Origin": "https://other.example", "Content-Type": "text/plain"}
		for _, path := range []string{"/control/load", "/control/reset"} {
			if rec := do(http.MethodPost, path, `{"volume_multiplier":2}`, foreign); rec.Code != http.StatusForbidden {
				t.Errorf("token=%q foreign-origin POST %s = %d, want 403", token, path, rec.Code)
			}
		}
		fetchSite := map[string]string{"Sec-Fetch-Site": "cross-site"}
		if rec := do(http.MethodPost, "/control/reset", "", fetchSite); rec.Code != http.StatusForbidden {
			t.Errorf("token=%q cross-site POST without Origin = %d, want 403", token, rec.Code)
		}
		for _, method := range []string{http.MethodGet, http.MethodOptions} {
			if got := do(method, "/control/state", "", foreign).Header().Get("Access-Control-Allow-Origin"); got != "" {
				t.Errorf("token=%q foreign-origin %s allowed origin %q", token, method, got)
			}
		}
		// Same-origin browser calls and command-line clients keep working.
		for name, headers := range map[string]map[string]string{
			"command line":             {},
			"same origin":              {"Origin": "http://example.com"},
			"same origin behind TLS":   {"Origin": "https://example.com"},
			"browser says same origin": {"Origin": "https://proxy.example", "Sec-Fetch-Site": "same-origin"},
		} {
			if rec := do(http.MethodPost, "/control/reset", "", headers); rec.Code != http.StatusOK {
				t.Errorf("token=%q %s POST = %d %s, want 200", token, name, rec.Code, rec.Body)
			}
		}
	}
}

func TestCORSPreflightAllowsDelete(t *testing.T) {
	st := NewStore(filepath.Join(t.TempDir(), "x.json"))
	h := NewHandler(st, nil, "secret").SetAllowedOrigins([]string{"https://g.example.net"})
	req := httptest.NewRequest(http.MethodOptions, "/control/incidents/rt-1", nil)
	req.Header.Set("Origin", "https://g.example.net")
	req.Header.Set("Access-Control-Request-Method", http.MethodDelete)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("OPTIONS /control/incidents/rt-1 = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://g.example.net" {
		t.Fatalf("Access-Control-Allow-Origin = %q, want https://g.example.net", got)
	}
	methods := rec.Header().Get("Access-Control-Allow-Methods")
	if !strings.Contains(methods, http.MethodDelete) {
		t.Fatalf("Access-Control-Allow-Methods = %q, want %s", methods, http.MethodDelete)
	}
}

func TestCORSPreflightAllowsPrefixedPublicProbes(t *testing.T) {
	var reached int
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			t.Fatalf("preflight %s must not reach next", r.URL.Path)
		}
		reached++
		w.WriteHeader(http.StatusOK)
	})
	h := BrowserTrust(nil, "/proxy", next)
	for _, tc := range []struct {
		method string
		path   string
		want   string
	}{
		{http.MethodOptions, "/proxy/control/readiness", "https://other.example"},
		{http.MethodOptions, "/proxy/control/startup", "https://other.example"},
		{http.MethodOptions, "/control/readiness", "https://other.example"},
		{http.MethodGet, "/proxy/control/readiness", "https://other.example"},
		{http.MethodOptions, "/other/control/readiness", ""},
		{http.MethodOptions, "/proxy/control/state", ""},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Origin", "https://other.example")
		if tc.method == http.MethodOptions {
			req.Header.Set("Access-Control-Request-Method", http.MethodGet)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tc.want {
			t.Errorf("%s %s Access-Control-Allow-Origin = %q, want %q", tc.method, tc.path, got, tc.want)
		}
	}
	if reached != 1 {
		t.Errorf("non-preflight GET reached next %d times, want 1", reached)
	}
}
