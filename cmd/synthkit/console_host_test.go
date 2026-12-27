// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// TestTokenFreeConsoleHostNames starts the shipped binary on a loopback exposure and requests the
// console by different names. Only the Host header varies; every request reaches the same listener.
func TestTokenFreeConsoleHostNames(t *testing.T) {
	binary := buildSynthkit(t, t.TempDir())
	start := func(t *testing.T, extra ...string) func(method, host, path string) int {
		ctx, cancel := context.WithCancel(context.Background())
		addr := awaitLoggedControlAddr(t, startNonHA(t, ctx, binary, t.TempDir(), extra...))
		t.Cleanup(cancel) // runs before startNonHA's wait
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatal(err)
		}
		client := &http.Client{Timeout: 5 * time.Second}
		return func(method, host, path string) int {
			t.Helper()
			req, err := http.NewRequest(method, "http://127.0.0.1:"+port+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = host
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			_, _ = io.Copy(io.Discard, resp.Body)
			return resp.StatusCode
		}
	}

	t.Run("no token", func(t *testing.T) {
		status := start(t, "CONTROL_BASE_PATH=/console", "CONTROL_ALLOWED_ORIGINS=https://console.example")
		for _, tc := range []struct {
			method, host, path string
			want               int
		}{
			{http.MethodGet, "127.0.0.1:8088", "/control/state", http.StatusOK},
			{http.MethodGet, "localhost:9000", "/control/ui/", http.StatusOK},
			{http.MethodPost, "[::1]:8088", "/control/reset", http.StatusOK},
			{http.MethodGet, "console.example", "/console/control/state", http.StatusOK},
			{http.MethodGet, "other.example:8088", "/control/state", http.StatusForbidden},
			{http.MethodGet, "other.example:8088", "/console/control/ui/", http.StatusForbidden},
			{http.MethodPost, "localhost.other.example", "/control/reset", http.StatusForbidden},
			// Health checks and the JSON data host are asked for by container or network name.
			{http.MethodGet, "synthkit:8088", "/console/control/startup", http.StatusOK},
			{http.MethodGet, "synthkit:8088", "/blueprints", http.StatusOK},
		} {
			if got := status(tc.method, tc.host, tc.path); got != tc.want {
				t.Errorf("%s %s with Host %s = %d, want %d", tc.method, tc.path, tc.host, got, tc.want)
			}
		}
	})
	t.Run("token", func(t *testing.T) {
		status := start(t, "CONTROL_TOKEN=example-token")
		if got := status(http.MethodGet, "other.example", "/control/state"); got != http.StatusUnauthorized {
			t.Errorf("token-protected read by another name = %d, want 401", got)
		}
	})
}
