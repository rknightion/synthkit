// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestCaptureMDCAClocks(t *testing.T) {
	observedAt := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	sourceAt := observedAt.Add(-5 * time.Minute)
	for _, name := range []string{"mdca.discovery_stream", "mdca.discovered_app"} {
		t.Run(name, func(t *testing.T) {
			record := otlp.LogRecord{EventName: name, ObservedTime: observedAt, Attrs: map[string]any{"ingest_transport": "graph"}}
			if at, clock, err := logObservationTime(record); err != nil || at != observedAt || clock != "collection" {
				t.Fatalf("clock = %v/%q, err = %v; want %v/collection", at, clock, err, observedAt)
			}
			record.Time = sourceAt
			if _, _, err := logObservationTime(record); err == nil || !strings.Contains(err.Error(), "invented source timestamp") {
				t.Errorf("invented snapshot time accepted: %v", err)
			}
			record.Time = time.Time{}
			record.ObservedTime = time.Time{}
			if _, _, err := logObservationTime(record); err == nil || !strings.Contains(err.Error(), "missing collection timestamp") {
				t.Errorf("missing snapshot observation time accepted: %v", err)
			}
			record.ObservedTime = observedAt
			record.Attrs["ingest_transport"] = "mdca"
			if _, _, err := logObservationTime(record); err == nil || !strings.Contains(err.Error(), "requires graph transport") {
				t.Errorf("snapshot on governance transport accepted: %v", err)
			}
		})
	}
	t.Run("mdca.discovery_parse", func(t *testing.T) {
		record := otlp.LogRecord{
			EventName: "mdca.discovery_parse", Time: sourceAt, ObservedTime: observedAt,
			Attrs: map[string]any{"ingest_transport": "mdca"},
		}
		if at, clock, err := logObservationTime(record); err != nil || at != sourceAt || clock != "event" {
			t.Fatalf("clock = %v/%q, err = %v; want %v/event", at, clock, err, sourceAt)
		}
		record.Time = time.Time{}
		if _, _, err := logObservationTime(record); err == nil || !strings.Contains(err.Error(), "missing source timestamp") {
			t.Errorf("parse event without source time accepted: %v", err)
		}
		record.Time = observedAt.Add(time.Second)
		if _, _, err := logObservationTime(record); err == nil || !strings.Contains(err.Error(), "source timestamp follows collection") {
			t.Errorf("parse event after observation time accepted: %v", err)
		}
	})
}
