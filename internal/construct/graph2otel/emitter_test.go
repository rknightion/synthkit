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
