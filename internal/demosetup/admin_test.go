// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestAdminRequestBoundary(t *testing.T) {
	for _, raw := range []string{
		"", "//example.test", "http://example.test", "https://:443", (&url.URL{Scheme: "https", Host: "example.test", User: url.UserPassword("name", "private")}).String(),
		"https://example.test/path", "https://example.test?private", "https://example.test#private",
	} {
		if _, err := newAdmin(raw, "secret"); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatalf("bad origin %q accepted or exposed", raw)
		}
	}
	if _, err := newAdmin("https://example.test", " "); err == nil {
		t.Fatal("missing token accepted")
	}
	for _, code := range []int{http.StatusTemporaryRedirect, http.StatusForbidden, http.StatusOK} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			var requests atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Header.Get("Authorization") != "Bearer admin-token" || r.URL.RequestURI() != "/api/item?test=1" {
					t.Error("unexpected credentials or path")
				}
				w.Header().Set("Location", "/private")
				w.WriteHeader(code)
				fmt.Fprint(w, "private")
			}))
			defer srv.Close()
			admin, err := newAdmin(srv.URL+"/", "admin-token")
			if err != nil {
				t.Fatal(err)
			}
			admin.client.Transport = srv.Client().Transport
			got, err := admin.do(t.Context(), http.MethodGet, "/api/item?test=1", nil, new(any))
			if got != code || err == nil || strings.Contains(err.Error(), "private") || requests.Load() != 1 {
				t.Fatalf("unsafe request result %d, %v, requests %d", got, err, requests.Load())
			}
			if _, err = admin.do(t.Context(), http.MethodGet, "https://example.test/api/", nil, nil); err == nil || requests.Load() != 1 {
				t.Fatal("absolute path sent a request")
			}
			srv.Close()
			if _, err = admin.do(t.Context(), http.MethodGet, "/api/private", nil, nil); err == nil || strings.Contains(err.Error(), "private") {
				t.Fatalf("transport error %v", err)
			}
		})
	}
}
