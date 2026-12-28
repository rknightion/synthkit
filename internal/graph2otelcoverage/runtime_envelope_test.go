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
		Records: []otlp.LogRecord{{Time: now, ObservedTime: now.Add(time.Minute), EventName: "teams.call", Attrs: map[string]any{"call_id": "example-call", "tenant_id": fixtureTenant, "ingest_transport": "graph", "start_time": now.Format(time.RFC3339Nano)}}},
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

func TestCaptureM365LogClocks(t *testing.T) {
	observedAt := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	sourceAt := observedAt.Add(-2 * time.Hour)
	cases := []struct {
		event, clock string
		resolved     any
	}{
		{event: "m365.team", clock: "collection"},
		{event: "m365.team_channel", clock: "collection"},
		{event: "m365.teams_app", clock: "collection"},
		{event: "m365.service_message", clock: "collection"},
		{event: "m365.collaboration_activity_user", clock: "collection"},
		{event: "m365.sharepoint_settings", clock: "collection"},
		{event: "m365.drive_storage", clock: "collection"},
		{event: "m365.service_health_issue", clock: "collection", resolved: "false"},
		{event: "m365.service_health_issue", clock: "event", resolved: "true"},
		{event: "m365.service_health_post", clock: "event"},
		{event: "m365.team_activity", clock: "event"},
		{event: "m365.teams_device_usage", clock: "event"},
		{event: "graph2otel.startup", clock: "event"},
	}
	for _, tc := range cases {
		t.Run(tc.event+"/"+tc.clock, func(t *testing.T) {
			record := otlp.LogRecord{EventName: tc.event, ObservedTime: observedAt}
			if tc.resolved != nil {
				record.Attrs = map[string]any{"is_resolved": tc.resolved}
			}
			want := observedAt
			wrongTime, wrong := sourceAt, "invented source timestamp"
			if tc.clock == "event" {
				record.Time, want = sourceAt, sourceAt
				wrongTime, wrong = time.Time{}, "missing source timestamp"
			}
			if at, clock, err := logObservationTime(record); err != nil || at != want || clock != tc.clock {
				t.Fatalf("clock = %v/%q, err = %v; want %v/%q", at, clock, err, want, tc.clock)
			}
			record.Time = wrongTime
			if _, _, err := logObservationTime(record); err == nil || !strings.Contains(err.Error(), wrong) {
				t.Fatalf("wrong clock accepted: %v", err)
			}
			record.ObservedTime = time.Time{}
			if _, _, err := logObservationTime(record); err == nil || !strings.Contains(err.Error(), "missing collection timestamp") {
				t.Fatalf("missing collection clock accepted: %v", err)
			}
		})
	}
	for _, state := range []any{nil, false, "unknown"} {
		record := otlp.LogRecord{EventName: "m365.service_health_issue", Time: sourceAt, ObservedTime: observedAt, Attrs: map[string]any{"is_resolved": state}}
		if _, _, err := logObservationTime(record); err == nil || !strings.Contains(err.Error(), "is_resolved") {
			t.Errorf("ambiguous issue state %v accepted: %v", state, err)
		}
	}
}

func TestCapturePurviewLogClocks(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	events := 0
	for name, spec := range pinnedCatalogue(t).logs {
		if spec.family != "purview" {
			continue
		}
		events++
		t.Run(name, func(t *testing.T) {
			record := otlp.LogRecord{EventName: name, ObservedTime: now, Attrs: map[string]any{"ingest_transport": "graph"}}
			if at, clock, err := logObservationTime(record); err != nil || at != now || clock != "collection" {
				t.Fatalf("want collection time, got %v/%q: %v", at, clock, err)
			}
			record.Time = now
			if _, _, err := logObservationTime(record); err == nil || !strings.Contains(err.Error(), "invented source timestamp") {
				t.Fatalf("accepted fabricated source time: %v", err)
			}
			record.Time = time.Time{}
			record.Attrs["ingest_transport"] = "exchange_online"
			if _, _, err := logObservationTime(record); err == nil || !strings.Contains(err.Error(), "graph transport") {
				t.Fatalf("accepted wrong transport: %v", err)
			}
		})
	}
	if events != 9 {
		t.Fatalf("checked %d Purview events, want all nine pinned snapshots", events)
	}
	record := otlp.LogRecord{EventName: "purview.ediscovery_case.unlisted", ObservedTime: now, Attrs: map[string]any{"ingest_transport": "graph"}}
	if _, _, err := logObservationTime(record); err == nil || !strings.Contains(err.Error(), "missing source timestamp") {
		t.Fatalf("unlisted event assumed to be a snapshot: %v", err)
	}
}
