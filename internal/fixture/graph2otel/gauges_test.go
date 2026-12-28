// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type gaugeOutput struct {
	Emitter
	metrics []otlp.Metric
	logs    int
}

func (o *gaugeOutput) Metric(m otlp.Metric)          { o.metrics = append(o.metrics, m) }
func (o *gaugeOutput) Log(Transport, otlp.LogRecord) { o.logs++ }

func TestGaugeSnapshot(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var s GaugeSnapshot
	var first, next gaugeOutput
	tick := &Tick{Now: start, Emitter: &first}
	poll := s.Poll(tick)
	poll.Emitter.Log(TransportGraph, otlp.LogRecord{})
	g := otlp.Metric{Name: "entra.directory.objects.total", Kind: otlp.MetricGauge,
		Numbers: []otlp.NumberPoint{{Time: start, Value: 5, Attrs: map[string]any{"type": "service_principal"}}}}
	poll.Emitter.Metric(g)
	poll.Emitter.Metric(otlp.Metric{Kind: otlp.MetricSum, Numbers: []otlp.NumberPoint{{Time: start, Value: 1}}})
	poll.Emitter.Metric(otlp.Metric{Kind: otlp.MetricHistogram})
	s.Observe(tick)
	if first.logs != 1 || len(first.metrics) != 3 || tick.Emitter != &first {
		t.Fatalf("source output changed: %+v", first)
	}
	tick.Now, tick.Emitter = start.Add(time.Minute), &next
	s.Observe(tick)
	s.Observe(tick)
	if next.logs != 0 || len(next.metrics) != 1 || next.metrics[0].Name != g.Name {
		t.Fatalf("expected only the gauge once: %+v", next)
	}
	p := next.metrics[0].Numbers[0]
	if !p.Time.Equal(tick.Now) || p.Value != 5 || p.Attrs["type"] != "service_principal" || !first.metrics[0].Numbers[0].Time.Equal(start) {
		t.Fatalf("gauge value or observation time changed: %+v", p)
	}
	// An empty refresh retires the old label set.
	tick.Now = start.Add(5 * time.Minute)
	s.Poll(tick)
	tick.Now = start.Add(6 * time.Minute)
	s.Observe(tick)
	if len(next.metrics) != 1 {
		t.Fatal("empty refresh retained an old gauge")
	}
}
