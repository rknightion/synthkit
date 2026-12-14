// SPDX-License-Identifier: AGPL-3.0-only

package control

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/demosetup"
	"github.com/rknightion/synthkit/internal/ha"
)

type setupFunc func(context.Context, string, string) (demosetup.Report, error)

func (f setupFunc) Run(ctx context.Context, action, revision string) (demosetup.Report, error) {
	return f(ctx, action, revision)
}

func demoRequest(method, target, payload string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(payload))
	r.SetBasicAuth("control", "control-key")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://"+r.Host)
	return r
}

func TestDemoSetupNeverEchoesCrossOrigin(t *testing.T) {
	h := NewHandler(NewStore(""), nil, "control-key")
	for _, method := range []string{http.MethodOptions, http.MethodGet, http.MethodPost} {
		r := httptest.NewRequest(method, "/control/demo-setup", nil)
		r.Header.Set("Origin", "https://untrusted.example")
		r.SetBasicAuth("control", "control-key")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s demo setup returned %d with CORS origin %q", method, w.Code, w.Header().Get("Access-Control-Allow-Origin"))
		}
	}
}

func TestDemoSetupDisabledByDefault(t *testing.T) {
	h := NewHandler(NewStore(""), nil, "")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/control/demo-setup", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"enabled": false`) {
		t.Errorf("disabled check %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/control/demo-setup/guard", strings.NewReader("{}")))
	if w.Code != http.StatusForbidden {
		t.Errorf("disabled write returned %d", w.Code)
	}
}

func TestDemoSetupAllowsOnlyTheFixedActions(t *testing.T) {
	var calls []string
	service := setupFunc(func(ctx context.Context, action, revision string) (demosetup.Report, error) {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 12*time.Second {
			t.Fatal("missing action deadline")
		}
		calls = append(calls, action+" "+revision)
		return demosetup.Report{Enabled: true}, nil
	})
	h := NewHandler(NewStore(""), nil, "control-key").SetDemoSetup(t.Context(), service, true).SetBasePath("/prefix")
	for _, tc := range []struct{ method, path, payload, want string }{
		{"GET", "/control/demo-setup", "", "check "},
		{"POST", "/prefix/control/demo-setup/guard", "{}", "guard "},
		{"POST", "/control/demo-setup/exercise", "{ }", "exercise "},
		{"POST", "/control/demo-setup/redaction", "{}", "redaction "},
		{"POST", "/control/demo-setup/exercise-redaction", "{}", "exercise-redaction "},
		{"POST", "/control/demo-setup/graph", "{}", "graph "},
		{"POST", "/control/demo-setup/evaluation", "{}", "evaluation "},
		{"POST", "/control/demo-setup/feedback", "{}", "feedback "},
		{"POST", "/control/demo-setup/generator", `{"revision":"current-1"}`, "generator current-1"},
	} {
		r := demoRequest(tc.method, tc.path, tc.payload)
		r.Header.Set("Origin", "https://"+r.Host)
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK || len(calls) != 1 || calls[0] != tc.want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s = %d %s calls=%v", tc.path, w.Code, w.Body.String(), calls)
		}
		calls = nil
	}
}

func TestDemoSetupRejectsSuppliedDestinationsAndInvalidConfirmation(t *testing.T) {
	service := setupFunc(func(context.Context, string, string) (demosetup.Report, error) {
		t.Fatal("invalid request reached demo service")
		return demosetup.Report{}, nil
	})
	h := NewHandler(NewStore(""), nil, "control-key").SetDemoSetup(t.Context(), service, false)
	for _, tc := range []struct {
		method, path, payload string
		code                  int
	}{
		{"GET", "", "private", 400},
		{"GET", "?stack=private", "", 400},
		{"POST", "/guard?stack=private", "{}", 400},
		{"POST", "/redaction", `{"rule_id":"other"}`, 400},
		{"POST", "/exercise-redaction", `{"ticket":"private"}`, 400},
		{"GET", "/exercise-redaction", "", 405},
		{"POST", "/evaluation", `{"evaluator_id":"other"}`, 400},
		{"POST", "/feedback", `{"conversation_id":"private"}`, 400},
		{"POST", "/review", `{"conversation_id":"private"}`, 400},
		{"POST", "/review", `{"answers":[]}`, 400},
		{"GET", "/review", "", 405},
		{"POST", "/guard", `{"url":"https://private.example"}`, 400},
		{"POST", "/exercise", `{"token":"private"}`, 400},
		{"POST", "/exercise", `{"revision":"private"}`, 400},
		{"POST", "/graph", "null", 400},
		{"POST", "/graph", "[]", 400},
		{"POST", "/graph", "", 400},
		{"POST", "/guard", "{}{}", 400},
		{"POST", "/guard", "{}" + strings.Repeat(" ", 1024), 400},
		{"POST", "/generator", "{}", 400},
		{"POST", "/generator", `{"revision":" "}`, 400},
		{"POST", "/generator", `{"revision":123}`, 400},
		{"POST", "/generator", `{"revision":"private","revision":"other"}`, 400},
		{"POST", "/generator", `{"revision":"private","stack":"other"}`, 400},
		{"POST", "/generator", `{"revision":"a\nb"}`, 400},
		{"POST", "/generator", `{"revision":"` + strings.Repeat("x", 257) + `"}`, 400},
		{"DELETE", "/guard", "{}", 405},
		{"GET", "/graph", "", 405},
		{"POST", "", "{}", 405},
		{"POST", "/other", "{}", 404},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, demoRequest(tc.method, "/control/demo-setup"+tc.path, tc.payload))
		if w.Code != tc.code || strings.Contains(w.Body.String(), "private") {
			t.Errorf("%s %s %q = %d %s", tc.method, tc.path, tc.payload, w.Code, w.Body.String())
		}
	}
}

type demoDeadlineRecorder struct {
	*httptest.ResponseRecorder
	writeBy time.Time
}

func (w *demoDeadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	w.writeBy = deadline
	return nil
}

func TestDemoSetupReviewDeadline(t *testing.T) {
	w := &demoDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	service := setupFunc(func(ctx context.Context, action, revision string) (demosetup.Report, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) <= 15*time.Second || time.Until(deadline) > 60*time.Second || !w.writeBy.After(deadline) {
			t.Errorf("review action has an insufficient or unbounded deadline")
		}
		if action != "review" || revision != "" {
			t.Errorf("unexpected action %s %q", action, revision)
		}
		return demosetup.Report{Enabled: true}, nil
	})
	h := NewHandler(NewStore(""), nil, "control-key").SetDemoSetup(t.Context(), service, false)
	h.ServeHTTP(w, demoRequest("POST", "/control/demo-setup/review", "{}"))
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || w.writeBy.IsZero() {
		t.Errorf("review request: %d %s", w.Code, w.Body.String())
	}
}

func TestDemoSetupRejectsInvalidAuthAndOrigin(t *testing.T) {
	service := setupFunc(func(context.Context, string, string) (demosetup.Report, error) {
		t.Fatal("unauthorised request reached demo service")
		return demosetup.Report{}, nil
	})
	h := NewHandler(NewStore(""), nil, "control-key").SetDemoSetup(t.Context(), service, false)
	for _, tc := range []struct {
		key, value string
		code       int
	}{
		{"Authorization", "", 401}, {"Authorization", "Bearer private", 401},
		{"Origin", "null", 403}, {"Origin", "https://example.com", 403},
		{"Origin", "http://untrusted.example", 403}, {"Sec-Fetch-Site", "cross-site", 403},
		{"Sec-Fetch-Site", "same-site", 403}, {"Content-Type", "text/plain", 400},
	} {
		r := demoRequest("POST", "/control/demo-setup/guard", "{}")
		r.Header.Set(tc.key, tc.value)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s = %d", tc.key, w.Code)
		}
	}
	for _, handler := range []*Handler{
		NewHandler(NewStore(""), nil, "").SetDemoSetup(t.Context(), service, false),
		NewHandler(NewStore(""), nil, "control-key").SetDemoSetup(t.Context(), service, false).SetStatus(StatusSources{DryRun: true}),
		NewHandler(NewStore(""), nil, "control-key").SetDemoSetup(t.Context(), service, false).SetHA(ha.AlwaysLeader{}, ha.Bounded{}),
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, demoRequest("POST", "/control/demo-setup/graph", "{}"))
		if w.Code != http.StatusForbidden {
			t.Errorf("disabled mode write = %d", w.Code)
		}
	}
}

func TestDemoSetupConcurrentWritesAndServiceErrors(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	h := NewHandler(NewStore(""), nil, "control-key").SetDemoSetup(t.Context(), setupFunc(func(ctx context.Context, action, revision string) (demosetup.Report, error) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return demosetup.Report{Destination: "private"}, errors.New("private")
	}), false)
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(w, demoRequest("POST", "/control/demo-setup/guard", "{}"))
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("first write did not start")
	}
	concurrent := httptest.NewRecorder()
	h.ServeHTTP(concurrent, demoRequest("POST", "/control/demo-setup/graph", "{}"))
	close(release)
	<-done
	if concurrent.Code != http.StatusConflict || w.Code != http.StatusBadGateway || strings.Contains(w.Body.String(), "private") {
		t.Fatalf("concurrent = %d, failed = %d %s", concurrent.Code, w.Code, w.Body.String())
	}
}
