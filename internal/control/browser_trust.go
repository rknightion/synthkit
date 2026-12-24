// SPDX-License-Identifier: AGPL-3.0-only

package control

import (
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/rknightion/synthkit/internal/config"
)

// SetAllowedOrigins names the other browser origins (CONTROL_ALLOWED_ORIGINS, already
// normalised by config) that may read and change control state. Call it before serving.
func (h *Handler) SetAllowedOrigins(origins []string) *Handler {
	h.allowedOrigins = origins
	return h
}

// BrowserTrust applies the control plane's browser policy in front of next. The server's own
// origin and the allowed origins get CORS headers and may send changes. Other browser origins
// get neither. Requests without browser headers (command line, server-side datasources) pass.
// The public readiness and startup probes stay readable from any origin, including under basePath.
func BrowserTrust(allowed []string, basePath string, next http.Handler) http.Handler {
	if err := config.ValidateControlBasePath(basePath); err != nil {
		panic(err)
	}
	return browserTrust(func() []string { return allowed }, basePath, next)
}

// browserTrust echoes the requested headers for trusted origins (I26: Grafana's fetch adds
// x-grafana-device-id, which a fixed header list would reject).
func browserTrust(allowed func() []string, basePath string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		read := r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
		trusted := trustedRequest(r, allowed())
		public := read && isPublicProbePath(r.URL.Path, basePath)
		if origin != "" {
			w.Header().Set("Vary", "Origin")
			if trusted || public {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				if headers := r.Header.Get("Access-Control-Request-Headers"); headers != "" {
					w.Header().Set("Access-Control-Allow-Headers", headers)
				}
			}
		}
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if !read && !trusted {
			http.Error(w, "origin not allowed (see CONTROL_ALLOWED_ORIGINS)", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isPublicProbePath(path, basePath string) bool {
	if path == "/control/readiness" || path == "/control/startup" {
		return true
	}
	return basePath != "" && (path == basePath+"/control/readiness" || path == basePath+"/control/startup")
}

func trustedRequest(r *http.Request, allowed []string) bool {
	origins := r.Header.Values("Origin")
	if len(origins) > 1 {
		return false
	}
	if len(origins) == 1 && slices.ContainsFunc(allowed, func(a string) bool { return strings.EqualFold(a, origins[0]) }) {
		return true
	}
	// Sec-Fetch-Site is set by the browser and cannot be set by a page. It also covers reverse
	// proxies that rewrite Host.
	if sites := r.Header.Values("Sec-Fetch-Site"); len(sites) > 0 {
		return !slices.ContainsFunc(sites, func(s string) bool { return s != "same-origin" && s != "none" })
	}
	if len(origins) == 0 {
		return true
	}
	// Browsers omit Sec-Fetch-Site on plain HTTP to a non-loopback host, so compare the host.
	// The scheme is not compared: a TLS-terminating proxy hides it.
	u, err := url.Parse(origins[0])
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}
