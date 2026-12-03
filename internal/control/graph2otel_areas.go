// SPDX-License-Identifier: AGPL-3.0-only

package control

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"slices"
	"unicode/utf8"

	"github.com/rknightion/synthkit/internal/ha"
)

var (
	// ErrGraph2otelBlueprintNotLoaded means the exact runtime name is not loaded.
	ErrGraph2otelBlueprintNotLoaded = errors.New("graph2otel blueprint not loaded")
	// ErrGraph2otelUnsupportedArea means the loaded blueprint does not support this area.
	ErrGraph2otelUnsupportedArea = errors.New("unsupported graph2otel area")
)

// Graph2otelAreaStatus reports intent and policy eligibility, not delivery.
type Graph2otelAreaStatus struct {
	Blueprint        string `json:"blueprint"`
	Area             string `json:"area"`
	RequestedEnabled bool   `json:"requested_enabled"`
	EffectiveEnabled bool   `json:"effective_enabled"`
	Pending          bool   `json:"pending"`
	BlockedBy        string `json:"blocked_by"`
}

// Graph2otelAreaRuntime reads and sets process-local intent for built areas.
type Graph2otelAreaRuntime interface {
	Graph2otelAreas() []Graph2otelAreaStatus
	SetGraph2otelArea(context.Context, string, string, bool) (Graph2otelAreaStatus, error)
}

const graph2otelAreasPath = "/control/graph2otel/areas"
const maxGraph2otelAreaBody = 4 << 10

func getGraph2otelAreas(w http.ResponseWriter, r *http.Request, runtime Graph2otelAreaRuntime) {
	w.Header().Set("Cache-Control", "no-store")
	if runtime == nil {
		http.NotFound(w, r)
		return
	}
	rows := slices.Clone(runtime.Graph2otelAreas())
	if rows == nil {
		rows = []Graph2otelAreaStatus{}
	}
	slices.SortFunc(rows, func(a, b Graph2otelAreaStatus) int {
		return cmp.Or(cmp.Compare(a.Blueprint, b.Blueprint), cmp.Compare(a.Area, b.Area))
	})
	writeJSON(w, rows)
}

func setGraph2otelArea(w http.ResponseWriter, r *http.Request, runtime Graph2otelAreaRuntime) {
	if runtime == nil {
		http.NotFound(w, r)
		return
	}
	if err := r.Context().Err(); err != nil {
		graph2otelAreaError(w, err)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		graph2otelAreaProblem(w, http.StatusUnsupportedMediaType, "invalid_graph2otel_area_request")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxGraph2otelAreaBody)
	raw, err := io.ReadAll(r.Body)
	if ctxErr := r.Context().Err(); ctxErr != nil {
		graph2otelAreaError(w, ctxErr)
		return
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		graph2otelAreaError(w, context.DeadlineExceeded)
		return
	}
	if err != nil {
		graph2otelAreaProblem(w, http.StatusBadRequest, "invalid_graph2otel_area_request")
		return
	}
	body, valid := decodeGraph2otelAreaRequest(raw)
	if !valid {
		graph2otelAreaProblem(w, http.StatusBadRequest, "invalid_graph2otel_area_request")
		return
	}
	if err := r.Context().Err(); err != nil {
		graph2otelAreaError(w, err)
		return
	}
	row, err := runtime.SetGraph2otelArea(r.Context(), body.Blueprint, body.Area, *body.Enabled)
	if err != nil {
		graph2otelAreaError(w, err)
		return
	}
	if err := r.Context().Err(); err != nil {
		graph2otelAreaError(w, err)
		return
	}
	writeJSON(w, row)
}

type graph2otelAreaRequest struct {
	Blueprint, Area string
	Enabled         *bool
}

func decodeGraph2otelAreaRequest(raw []byte) (body graph2otelAreaRequest, valid bool) {
	if !utf8.Valid(raw) {
		return body, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return body, false
	}
	// Check decoded keys before their values. Struct decoding alone accepts case
	// variants and lets the last value of a duplicate key win.
	fields := map[string]any{"blueprint": &body.Blueprint, "area": &body.Area, "enabled": &body.Enabled}
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		dst, known := fields[name]
		if err != nil || !ok || !known || dec.Decode(dst) != nil {
			return body, false
		}
		delete(fields, name)
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') {
		return body, false
	}
	_, err := dec.Token()
	return body, err == io.EOF && len(fields) == 0 && body.Blueprint != "" && body.Area != "" && body.Enabled != nil
}

func graph2otelAreaProblem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	writeJSON(w, map[string]string{"code": code})
}

func graph2otelAreaError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ha.ErrNotLeader):
		mutationError(w, err)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		graph2otelAreaProblem(w, http.StatusServiceUnavailable, "state_operation_timeout")
	case errors.Is(err, ErrGraph2otelBlueprintNotLoaded):
		graph2otelAreaProblem(w, http.StatusNotFound, "blueprint_not_loaded")
	case errors.Is(err, ErrGraph2otelUnsupportedArea):
		graph2otelAreaProblem(w, http.StatusUnprocessableEntity, "unsupported_graph2otel_area")
	default:
		mutationError(w, err)
	}
}
