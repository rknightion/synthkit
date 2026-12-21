// SPDX-License-Identifier: AGPL-3.0-only

package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rknightion/synthkit/internal/demosetup"
)

const demoSetupPath = "/control/demo-setup"

type DemoSetup interface {
	Run(context.Context, string, string) (demosetup.Report, error)
}

type demoSetupHandler struct {
	service  DemoSetup
	tlsProxy bool
	writing  sync.Mutex
	schedule guardSchedule
}

// SetDemoSetup installs the optional server-side client before serving.
func (h *Handler) SetDemoSetup(lifetime context.Context, service DemoSetup, tlsProxy bool) *Handler {
	h.demo.schedule.lifetime = lifetime
	h.demo.service = service
	h.demo.tlsProxy = tlsProxy
	return h
}

// Stack administration must never inherit the dashboard's cross-origin access.
// Handle even preflight and unknown subpaths outside the browser-origin wrapper.
func (h *Handler) withDemoSetup(token string, other http.Handler) http.Handler {
	protected := RequireToken(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enabled := strings.TrimSpace(token) != "" && h.demo.service != nil && !h.haMode && !h.status.DryRun
		h.demo.serve(w, r, enabled)
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != demoSetupPath && !strings.HasPrefix(r.URL.Path, demoSetupPath+"/") {
			other.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if !h.demo.sameOrigin(r) {
			http.Error(w, "cross-origin demo setup denied", http.StatusForbidden)
			return
		}
		protected.ServeHTTP(w, r)
	})
}

func (d *demoSetupHandler) sameOrigin(r *http.Request) bool {
	for _, site := range r.Header.Values("Sec-Fetch-Site") {
		if site != "same-origin" && site != "none" {
			return false
		}
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true // Same-origin browser reads and authenticated command-line clients.
	}
	scheme := "http"
	if r.TLS != nil || d.tlsProxy {
		scheme = "https"
	}
	return len(origins) == 1 && strings.EqualFold(origins[0], scheme+"://"+r.Host)
}

func (d *demoSetupHandler) serve(w http.ResponseWriter, r *http.Request, enabled bool) {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.Error(w, "demo setup takes no parameters", http.StatusBadRequest)
		return
	}
	// Leave response time inside the control server's 15 second write budget.
	deadline := time.Now().Add(12 * time.Second)
	action, revision := "check", ""
	switch r.URL.Path {
	case demoSetupPath:
		if r.Method != http.MethodGet {
			http.Error(w, "GET required", http.StatusMethodNotAllowed)
			return
		}
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			http.Error(w, "unexpected request body", http.StatusBadRequest)
			return
		}
		if !enabled {
			writeJSON(w, map[string]bool{"enabled": false})
			return
		}
	case demoSetupPath + "/redaction", demoSetupPath + "/exercise-redaction",
		demoSetupPath + "/guard", demoSetupPath + "/exercise", demoSetupPath + "/graph", demoSetupPath + "/generator",
		demoSetupPath + "/start", demoSetupPath + "/stop", demoSetupPath + "/evaluation", demoSetupPath + "/feedback",
		demoSetupPath + "/review":
		if r.Method != http.MethodPost {
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		if !enabled {
			http.Error(w, "demo setup disabled", http.StatusForbidden)
			return
		}
		action = strings.TrimPrefix(r.URL.Path, demoSetupPath+"/")
		var ok bool
		if revision, ok = setupPayload(w, r, action); !ok {
			http.Error(w, "invalid demo setup request", http.StatusBadRequest)
			return
		}
		if action == "stop" {
			// Always allow a local stop, even during a probe or a Cloud outage.
			d.schedule.stop()
			writeJSON(w, d.withSchedule(demosetup.Report{
				Enabled: true, Mapping: "unavailable", Review: "unavailable",
				Guard:      demosetup.GuardStatus{State: "unavailable"},
				Redaction:  demosetup.RedactionStatus{State: "unavailable"},
				Generator:  demosetup.GeneratorStatus{State: "unavailable"},
				Evaluation: demosetup.EvaluationStatus{State: "unavailable"},
				Agent:      "Check again", KnowledgeGraph: "Check again", Frontend: "Check again",
				ServiceGraph: "Check again", SpanMetrics: "Check again", Conversations: "Check again",
			}))
			return
		}
		if !d.writing.TryLock() {
			http.Error(w, "demo setup is busy", http.StatusConflict)
			return
		}
		defer d.writing.Unlock()
		if action == "review" {
			// The six creates each need a separate Cloud readback. Extend
			// only this authenticated request, keeping time to send the reply.
			extended := time.Now().Add(time.Minute)
			err := http.NewResponseController(w).SetWriteDeadline(extended.Add(3 * time.Second))
			if err == nil {
				deadline = extended
			} else if !errors.Is(err, http.ErrNotSupported) {
				http.Error(w, "could not prepare demo setup request", http.StatusInternalServerError)
				return
			}
		}
	default:
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	defer cancel()
	if ctx.Err() != nil {
		http.Error(w, "demo setup timed out", http.StatusGatewayTimeout)
		return
	}
	starting := action == "start"
	_, stops := d.schedule.snapshot()
	if starting {
		action = "check"
	}
	report, err := d.service.Run(ctx, action, revision)
	if ctx.Err() != nil {
		http.Error(w, "demo setup timed out", http.StatusGatewayTimeout)
		return
	}
	if err != nil {
		http.Error(w, "demo setup failed", http.StatusBadGateway)
		return
	}
	if starting && (!report.Enabled || report.Guard.State != "ready" || !d.start(stops)) {
		http.Error(w, "check the demo guard before starting", http.StatusConflict)
		return
	}
	writeJSON(w, d.withSchedule(report))
}

// Only the stack-wide metrics generator action accepts a revision. Consume
// one complete JSON object and reject duplicate keys as well as extra fields.
func setupPayload(w http.ResponseWriter, r *http.Request, action string) (string, bool) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return "", false
	}
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil || !utf8.Valid(payload) || !json.Valid(payload) {
		return "", false
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return "", false
	}
	if action != "generator" {
		return "", !decoder.More()
	}
	key, err := decoder.Token()
	var revision string
	if err != nil || key != "revision" || decoder.Decode(&revision) != nil || decoder.More() ||
		len(revision) == 0 || len(revision) > 256 || strings.TrimSpace(revision) != revision || strings.IndexFunc(revision, unicode.IsControl) >= 0 {
		return "", false
	}
	return revision, true
}
