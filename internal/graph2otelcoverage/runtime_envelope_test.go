// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestCaptureSeparatesLogResourceAndRecord(t *testing.T) {
	c := pinnedCatalogue(t)
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	envelope := otlp.LogResource{
		Attrs:   map[string]any{"service.name": "graph2otel", "graph2otel.event_domain": "teams"},
		Scope:   otlp.Scope{Name: exporterScope},
		Records: []otlp.LogRecord{{Time: now, ObservedTime: now.Add(time.Minute), EventName: "teams.call", Attrs: map[string]any{"call_id": "example-call", "tenant_id": fixtureTenant, "ingest_transport": "graph"}}},
	}
	i, err := observed(c, fixtureTenant, nil, []otlp.LogResource{envelope})
	if err != nil {
		t.Fatal(err)
	}
	for _, shape := range i.shapes {
		if shape.Domain != "teams" || shape.Signal != "teams.call" || !slices.Contains(shape.AttributeKeys, "call_id") || slices.Contains(shape.AttributeKeys, "graph2otel.event_domain") {
			t.Fatalf("bad log shape: %+v", shape)
		}
	}
	rows := i.records["teams.call"]
	if len(rows) != 1 || rows[0].indexed["graph2otel_event_domain"] != "teams" || rows[0].indexed["call_id"] != "" || rows[0].metadata["call_id"] != "example-call" {
		t.Fatalf("did not preserve the record/resource boundary: %v", rows)
	}
	envelope.Attrs["graph2otel.event_domain"] = "m365"
	if _, err := observed(c, fixtureTenant, nil, []otlp.LogResource{envelope}); err == nil || !strings.Contains(err.Error(), "teams.call") {
		t.Fatalf("wrong domain did not fail with event context: %v", err)
	}
	envelope.Attrs["graph2otel.event_domain"] = "teams"
	envelope.Records[0].Attrs["graph2otel.event_domain"] = "teams"
	if _, err := observed(c, fixtureTenant, nil, []otlp.LogResource{envelope}); err == nil || !strings.Contains(err.Error(), "conflicting record attribute") {
		t.Fatalf("metadata was able to override stream domain: %v", err)
	}
}

func TestCaptureUsesCollectionClockOnlyForSourcedSnapshots(t *testing.T) {
	c := pinnedCatalogue(t)
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	frames := []otlp.LogResource{{
		Attrs:   map[string]any{"service.name": "graph2otel", "graph2otel.event_domain": "teams"},
		Scope:   otlp.Scope{Name: exporterScope},
		Records: []otlp.LogRecord{{EventName: "teams.network_region", ObservedTime: now, Attrs: map[string]any{"tenant_id": fixtureTenant, "ingest_transport": "teams_admin"}}},
	}}
	i, err := observed(c, fixtureTenant, nil, frames)
	if err != nil {
		t.Fatal(err)
	}
	if len(i.shapes) != 1 {
		t.Fatalf("got %d snapshot shapes", len(i.shapes))
	}
	for _, row := range i.shapes {
		if row.TimeBasis != "collection" || row.First != now || row.Last != now {
			t.Fatalf("lost collection clock provenance: %+v", row)
		}
	}
	row := &frames[0].Records[0]
	row.Time = now
	if _, err := observed(c, fixtureTenant, nil, frames); err == nil || !strings.Contains(err.Error(), "invented source timestamp") {
		t.Fatalf("snapshot accepted an invented source timestamp: %v", err)
	}
	row.EventName, row.Time = "teams.call", time.Time{}
	if _, err := observed(c, fixtureTenant, nil, frames); err == nil || !strings.Contains(err.Error(), "missing source timestamp") {
		t.Fatalf("a call without source time was accepted: %v", err)
	}
	row.EventName, row.ObservedTime = "teams.network_region", time.Time{}
	if _, err := observed(c, fixtureTenant, nil, frames); err == nil || !strings.Contains(err.Error(), "collection timestamp") {
		t.Fatalf("an untimed snapshot was accepted: %v", err)
	}
}
