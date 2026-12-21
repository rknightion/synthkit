// SPDX-License-Identifier: AGPL-3.0-only

package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/ha"
)

const areaPath = "/control/graph2otel/areas"
const areaOff = `{"blueprint":"custom/example","area":"entra-signin","enabled":false}`

type areaRuntimeStub struct {
	rows []Graph2otelAreaStatus
	sets int
	err  error
}

func (*areaRuntimeStub) ControlSchema() Schema                     { return Schema{} }
func (s *areaRuntimeStub) Graph2otelAreas() []Graph2otelAreaStatus { return s.rows }
func (s *areaRuntimeStub) SetGraph2otelArea(_ context.Context, blueprint, area string, enabled bool) (Graph2otelAreaStatus, error) {
	s.sets++
	if s.err != nil {
		return Graph2otelAreaStatus{}, s.err
	}
	loaded := false
	for i := range s.rows {
		row := &s.rows[i]
		if row.Blueprint != blueprint {
			continue
		}
		loaded = true
		if row.Area == area {
			row.RequestedEnabled = enabled
			row.Pending = enabled != row.EffectiveEnabled
			return *row, nil
		}
	}
	if !loaded {
		return Graph2otelAreaStatus{}, fmt.Errorf("rejected %q: %w", blueprint, ErrGraph2otelBlueprintNotLoaded)
	}
	return Graph2otelAreaStatus{}, fmt.Errorf("rejected %q: %w", area, ErrGraph2otelUnsupportedArea)
}

func areaRequest(h http.Handler, method, path, body, mediaType string, authorized bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if authorized {
		r.SetBasicAuth(controlUser, "example-password")
	}
	if mediaType != "" {
		r.Header.Set("Content-Type", mediaType)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestGraph2otelAreaHTTPReadAndSet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store := NewStore(path)
	before := store.Snapshot()
	runtime := &areaRuntimeStub{rows: []Graph2otelAreaStatus{
		{Blueprint: "other", Area: "exchange-config", BlockedBy: "blueprint_disabled"},
		{Blueprint: "custom/example", Area: "teams-phone", RequestedEnabled: true, EffectiveEnabled: true},
		{Blueprint: "custom/example", Area: "entra-signin", RequestedEnabled: true, EffectiveEnabled: true},
	}}
	h := NewHandler(store, func(State) { t.Error("applied persisted controls") }, "example-password", runtime).
		SetChangeObserver(func(State) { t.Error("reported a persisted-state event") }).SetBasePath("/example")

	for _, route := range []string{areaPath, "/example" + areaPath} {
		got := areaRequest(h, http.MethodGet, route, "", "", true)
		if got.Code != http.StatusOK || got.Header().Get("Cache-Control") != "no-store" || got.Header().Get("Content-Type") != "application/json" {
			t.Errorf("GET %s: %d %v %s", route, got.Code, got.Header(), got.Body)
			continue
		}
		body := got.Body.String()
		var rows []Graph2otelAreaStatus
		want := []Graph2otelAreaStatus{runtime.rows[2], runtime.rows[1], runtime.rows[0]}
		if err := json.Unmarshal(got.Body.Bytes(), &rows); err != nil || !reflect.DeepEqual(rows, want) {
			t.Errorf("GET %s returned no sorted list: %s", route, body)
		}
	}
	if runtime.rows[0].Blueprint != "other" || runtime.sets != 0 {
		t.Error("GET modified the runtime snapshot")
	}
	const wantOff = `{"blueprint":"custom/example","area":"entra-signin","requested_enabled":false,"effective_enabled":true,"pending":true,"blocked_by":""}`
	for _, route := range []string{areaPath, "/example" + areaPath} {
		got := areaRequest(h, http.MethodPost, route, areaOff, "application/json; charset=utf-8", true)
		var row, want map[string]any
		_ = json.Unmarshal([]byte(wantOff), &want)
		if err := json.Unmarshal(got.Body.Bytes(), &row); got.Code != http.StatusOK || err != nil || !reflect.DeepEqual(row, want) {
			t.Errorf("POST %s: %d %s", route, got.Code, got.Body)
		}
	}
	if !reflect.DeepEqual(store.Snapshot(), before) {
		t.Error("area operation changed the control snapshot")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("area operation wrote control state: %v", err)
	}
}

func TestGraph2otelAreaHTTPAuthorization(t *testing.T) {
	store := NewStore(filepath.Join(t.TempDir(), "state.json"))
	runtime := &areaRuntimeStub{}
	h := NewHandler(store, nil, "example-password", runtime).SetBasePath("/example").SetAllowedOrigins([]string{"https://example.com"})
	for _, route := range []string{areaPath, "/example" + areaPath} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
			got := areaRequest(h, method, route+"?token=example-password", areaOff, "application/json", false)
			if got.Code != http.StatusUnauthorized || !strings.HasPrefix(got.Header().Get("WWW-Authenticate"), "Basic ") {
				t.Errorf("anonymous %s %s: %d %s", method, route, got.Code, got.Body)
			}
		}
		got := areaRequest(h, http.MethodPut, route, areaOff, "application/json", false)
		if got.Code != http.StatusMethodNotAllowed {
			t.Errorf("wrong method %s: %d %s", route, got.Code, got.Body)
		}
		preflight := httptest.NewRequest(http.MethodOptions, route, nil)
		preflight.Header.Set("Origin", "https://example.com")
		preflight.Header.Set("Access-Control-Request-Headers", "authorization, content-type")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, preflight)
		if w.Code != http.StatusNoContent || w.Body.Len() != 0 || w.Header().Get("Access-Control-Allow-Origin") != "https://example.com" || w.Header().Get("Access-Control-Allow-Headers") != "authorization, content-type" {
			t.Errorf("preflight %s: %d %v %s", route, w.Code, w.Header(), w.Body)
		}
	}
	if runtime.sets != 0 {
		t.Fatal("unauthorised request reached setter")
	}
	got := areaRequest(h, http.MethodGet, areaPath, "", "", true)
	if got.Code != http.StatusOK || strings.TrimSpace(got.Body.String()) != "[]" {
		t.Errorf("empty runtime: %d %s", got.Code, got.Body)
	}
	absent := NewHandler(store, nil, "example-password", fakeSchemaSource{})
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		got := areaRequest(absent, method, areaPath, areaOff, "application/json", true)
		if got.Code != http.StatusNotFound {
			t.Errorf("no runtime: %s gave %d %s", method, got.Code, got.Body)
		}
	}
}

func areaProblem(t *testing.T, got *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(got.Body.Bytes(), &body); got.Code != status || got.Header().Get("Content-Type") != "application/json" || err != nil || len(body) != 1 || body["code"] != code {
		t.Errorf("want %d %s, got %d %v %s", status, code, got.Code, got.Header(), got.Body)
	}
}

func TestGraph2otelAreaHTTPStrictRequest(t *testing.T) {
	runtime := &areaRuntimeStub{}
	h := NewHandler(NewStore(filepath.Join(t.TempDir(), "state.json")), nil, "example-password", runtime)
	invalid := map[string]string{
		"missing blueprint": `{"area":"entra-signin","enabled":false}`,
		"missing area":      `{"blueprint":"custom/example","enabled":false}`,
		"missing enabled":   `{"blueprint":"custom/example","area":"entra-signin"}`,
		"empty blueprint":   strings.Replace(areaOff, `"custom/example"`, `""`, 1),
		"empty area":        strings.Replace(areaOff, `"entra-signin"`, `""`, 1),
		"null blueprint":    strings.Replace(areaOff, `"custom/example"`, `null`, 1),
		"null area":         strings.Replace(areaOff, `"entra-signin"`, `null`, 1),
		"null enabled":      strings.Replace(areaOff, `false`, `null`, 1),
		"string enabled":    strings.Replace(areaOff, `false`, `"false"`, 1),
		"numeric name":      strings.Replace(areaOff, `"custom/example"`, `7`, 1),
		"unknown":           areaOff[:len(areaOff)-1] + `,"unrecognised-field":false}`,
		"duplicate":         areaOff[:len(areaOff)-1] + `,"enabled":false}`,
		"escaped duplicate": areaOff[:len(areaOff)-1] + `,"enabl\u0065d":true}`,
		"case variant":      strings.Replace(areaOff, `"area"`, `"Area"`, 1),
		"trailing JSON":     areaOff + ` {}`,
		"trailing junk":     areaOff + ` extra`,
		"invalid UTF-8":     strings.Replace(areaOff, "custom/example", "\xff", 1),
		"oversized body":    areaOff + strings.Repeat(" ", 8<<10),
		"incomplete":        areaOff[:len(areaOff)-1],
		"no object":         `[` + areaOff + `]`,
		"null object":       `null`,
	}
	for name, body := range invalid {
		t.Run(name, func(t *testing.T) {
			got := areaRequest(h, http.MethodPost, areaPath, body, "application/json", true)
			areaProblem(t, got, http.StatusBadRequest, "invalid_graph2otel_area_request")
		})
	}
	for _, mediaType := range []string{"", "text/plain", "application/json;" + ` charset="`} {
		got := areaRequest(h, http.MethodPost, areaPath, areaOff, mediaType, true)
		areaProblem(t, got, http.StatusUnsupportedMediaType, "invalid_graph2otel_area_request")
	}
	r := httptest.NewRequest(http.MethodPost, areaPath, strings.NewReader(areaOff))
	r.SetBasicAuth(controlUser, "example-password")
	r.Header.Add("Content-Type", "application/json")
	r.Header.Add("Content-Type", "text/plain")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	areaProblem(t, w, http.StatusUnsupportedMediaType, "invalid_graph2otel_area_request")
	if runtime.sets != 0 {
		t.Fatalf("invalid requests reached setter %d times", runtime.sets)
	}
}

func TestGraph2otelAreaHTTPRuntimeErrors(t *testing.T) {
	runtime := &areaRuntimeStub{rows: []Graph2otelAreaStatus{{Blueprint: "custom/example", Area: "entra-signin"}}}
	h := NewHandler(NewStore(filepath.Join(t.TempDir(), "state.json")), nil, "example-password", runtime)
	for _, name := range []string{"example", "custom/*", " custom/example "} {
		got := areaRequest(h, http.MethodPost, areaPath, strings.Replace(areaOff, "custom/example", name, 1), "application/json", true)
		areaProblem(t, got, http.StatusNotFound, "blueprint_not_loaded")
	}
	for _, area := range []string{"entra", "teams-network", "selfobs-exporter", "exchange-config", "*", " entra-signin "} {
		got := areaRequest(h, http.MethodPost, areaPath, strings.Replace(areaOff, "entra-signin", area, 1), "application/json", true)
		areaProblem(t, got, http.StatusUnprocessableEntity, "unsupported_graph2otel_area")
	}
	for _, tc := range []struct {
		err  error
		code string
	}{
		{ha.ErrNotLeader, "not_leader"},
		{context.Canceled, "state_operation_timeout"},
		{context.DeadlineExceeded, "state_operation_timeout"},
	} {
		runtime.err = fmt.Errorf("internal detail: %w", tc.err)
		got := areaRequest(h, http.MethodPost, areaPath, areaOff, "application/json", true)
		areaProblem(t, got, http.StatusServiceUnavailable, tc.code)
	}
}

func TestGraph2otelAreaHTTPHAAdmission(t *testing.T) {
	gate := ha.NewGate()
	store := NewStore(filepath.Join(t.TempDir(), "state.json"))
	runtime := &areaRuntimeStub{rows: []Graph2otelAreaStatus{{Blueprint: "custom/example", Area: "entra-signin", BlockedBy: "kind_disabled"}}}
	h := NewHandler(store, nil, "example-password", runtime).SetHA(gate, ha.Bounded{Timeout: time.Second, Margin: time.Second})
	post := func(ctx context.Context, auth bool) *httptest.ResponseRecorder {
		body := strings.NewReader(areaOff)
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, areaPath, body)
		r.Header.Set("Content-Type", "application/json")
		if auth {
			r.SetBasicAuth(controlUser, "example-password")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if body.Len() != len(areaOff) {
			t.Error("refused request body was read")
		}
		return w
	}
	if got := post(t.Context(), false); got.Code != http.StatusUnauthorized {
		t.Errorf("unauthenticated standby request: %d %s", got.Code, got.Body)
	}
	areaProblem(t, post(t.Context(), true), http.StatusServiceUnavailable, "not_leader")
	if err := gate.Activate(t.Context(), func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	areaProblem(t, post(cancelled, true), http.StatusServiceUnavailable, "state_operation_timeout")
	if runtime.sets != 0 {
		t.Fatalf("refused requests reached setter %d times", runtime.sets)
	}
	got := areaRequest(h, http.MethodPost, areaPath, strings.Replace(areaOff, "false", "true", 1), "application/json", true)
	var row Graph2otelAreaStatus
	if err := json.Unmarshal(got.Body.Bytes(), &row); got.Code != http.StatusOK || err != nil || !row.RequestedEnabled || !row.Pending || row.EffectiveEnabled || row.BlockedBy != "kind_disabled" {
		t.Errorf("leader's request to a blocked area: %d %s", got.Code, got.Body)
	}
	gate.Quiesce()
	areaProblem(t, post(t.Context(), true), http.StatusServiceUnavailable, "not_leader")
	if runtime.sets != 1 {
		t.Fatalf("expected only one admitted request, got %d", runtime.sets)
	}
}
