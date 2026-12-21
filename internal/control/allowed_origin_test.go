// SPDX-License-Identifier: AGPL-3.0-only

package control

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rknightion/synthkit/internal/config"
)

func TestConfiguredOriginMaySendChanges(t *testing.T) {
	origins, err := config.ParseControlAllowedOrigins(" https://Grafana.example:443/, http://localhost:3000 ")
	if err != nil || !slices.Equal(origins, []string{"https://grafana.example", "http://localhost:3000"}) {
		t.Fatalf("parsed %q, %v", origins, err)
	}
	for _, bad := range []string{"*", "null", "grafana.example", "https://*.example", "https://grafana.example/d", "https://u@grafana.example"} {
		if _, err := config.ParseControlAllowedOrigins(bad); err == nil {
			t.Errorf("ParseControlAllowedOrigins(%q) accepted", bad)
		}
	}
	h := NewHandler(NewStore(filepath.Join(t.TempDir(), "x.json")), nil, "").SetAllowedOrigins(origins)
	// The shape of a Grafana fetch action: cross-site, text/plain.
	req := httptest.NewRequest(http.MethodPost, "/control/load", strings.NewReader(`{"volume_multiplier":2}`))
	req.Header.Set("Origin", "https://grafana.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Content-Type", "text/plain;charset=UTF-8")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != "https://grafana.example" {
		t.Fatalf("allowed origin POST = %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	// The public probes stay readable from anywhere.
	req = httptest.NewRequest(http.MethodGet, "/control/readiness", nil)
	req.Header.Set("Origin", "https://other.example")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://other.example" {
		t.Fatalf("readiness allowed origin = %q", got)
	}
}
