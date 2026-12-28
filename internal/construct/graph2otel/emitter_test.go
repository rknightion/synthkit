// SPDX-License-Identifier: AGPL-3.0-only

package graph2otel

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestSeriesTotalDistinguishesAttributes(t *testing.T) {
	e := newEmitter("sample", time.Unix(1, 0), new(bool))
	e.SeriesTotal()
	e.Metric(otlp.Metric{Name: "teams.calls", Kind: otlp.MetricGauge, Numbers: []otlp.NumberPoint{
		{Attrs: map[string]any{"a": "x", "b": "yz"}},
		{Attrs: map[string]any{"b": "yz", "a": "x"}, Value: 2},
		{Attrs: map[string]any{"a": "xy", "b": "z"}},
	}})
	e.Metric(otlp.Metric{Name: "teams.streams", Kind: otlp.MetricGauge, Numbers: []otlp.NumberPoint{
		{Attrs: map[string]any{"a": "1"}},
		{Attrs: map[string]any{"b": "1"}},
		{Attrs: map[string]any{"a": 1}},
		{Attrs: map[string]any{"a": int64(1)}},
	}})
	e.emitSeriesTotal()
	if e.err != nil {
		t.Fatal(e.err)
	}
	got := e.metrics["graph2otel.series.total"].Numbers
	if len(got) != 1 || got[0].Value != 5 {
		t.Fatalf("want two string series and three mixed series, got %+v", got)
	}
}

// The pinned horizon wrapper compares event time to collection, not export.
// Neither a boundary event nor a source without an event clock is expired.
func TestEmitterEventHorizon(t *testing.T) {
	at := time.Date(2026, 12, 28, 15, 0, 0, 0, time.UTC)
	want := []time.Time{{}, at.Add(-165 * time.Hour), at.Add(-time.Minute)}
	e := newEmitter("sample", at, new(bool))
	for _, stamp := range append([]time.Time{want[1].Add(-time.Nanosecond)}, want...) {
		e.Log("graph", otlp.LogRecord{EventName: "intune.device_startup", Time: stamp})
	}
	if got := len(e.logs["intune"]); e.err != nil || got != len(want) {
		t.Fatalf("admitted %d logs, want %d, error %v", got, len(want), e.err)
	}
	for i, row := range e.logs["intune"] {
		if !row.Time.Equal(want[i]) || !row.ObservedTime.Equal(at) {
			t.Errorf("row %d: source %v observed %v", i, row.Time, row.ObservedTime)
		}
	}
	e.scheduleKey = "required"
	e.ScheduledLog("required", "graph", otlp.LogRecord{EventName: "teams.ip_phone_policy", Time: at.Add(-168 * time.Hour)})
	if e.err != nil || e.marked {
		t.Fatal("an expired witness must not mark another record as a scheduled write")
	}
}
