// SPDX-License-Identifier: AGPL-3.0-only

package selfobsexporter

import (
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestSeriesMetricsPreservesTypedIdentity(t *testing.T) {
	const name = "graph2otel.ingest.emitted_points"
	// Two keys with the same concatenated values must stay distinct. Compare
	// overlapping batches with both a common and an exceptional first point.
	rows := []map[string]any{
		{"a": "x", "b": "yz"}, {"a": "xy", "b": "z"}, {"b": "yz", "a": "x"},
		{"a": "x", "c": "yz"}, {"a": "x"}, {"a": "x", "b": ""},
		{"a": "x", "b": "\x00;\xff"}, {"a": "x", "b": "\x00;\xfe"},
		{"a": "x", "b": "1"}, {"a": "x", "b": 1}, {"a": "x", "b": int64(1)}, {"a": "x", "b": 1.0},
		{"a": "x", "b": true}, {"a": "x", "b": []string{"a", "b"}}, {"a": "x", "b": []string{"a;b"}},
		nil, {}, {"a": "", "b": "", "c": "", "d": "", "e": "", "f": ""},
	}
	m := otlp.Metric{Name: name, Kind: otlp.MetricSum}
	for _, attrs := range rows {
		m.Numbers = append(m.Numbers, otlp.NumberPoint{Attrs: attrs})
	}
	hist := otlp.Metric{Name: name, Kind: otlp.MetricHistogram, Histograms: []otlp.HistogramPoint{{Attrs: rows[9]}, {Attrs: rows[0]}}}
	exp := otlp.Metric{Name: name, Kind: otlp.MetricExponentialHistogram, ExpHistograms: []otlp.ExponentialHistogramPoint{{Attrs: map[string]any{"b": "other", "a": "x"}}}}
	for _, first := range []otlp.Metric{m, hist, exp} {
		ms, err := SeriesMetrics(processStart, []otlp.Metric{first}, []otlp.Metric{m, hist, exp, m})
		if err != nil {
			t.Fatal(err)
		}
		// Three duplicate pairs (key order, integer width, nil/empty) and one new exponential point.
		assertNumber(t, ms, "graph2otel.series.active", "{series}", processStart, time.Time{}, 16, map[string]any{"metric.name": name})
		assertNumber(t, ms, "graph2otel.series.total", "{series}", processStart, time.Time{}, 16, nil)
	}
	bad := m
	bad.Numbers = []otlp.NumberPoint{{Attrs: map[string]any{"a": "x", "b": uint64(1)}}}
	if _, err := SeriesMetrics(processStart, []otlp.Metric{m, bad}); err == nil || !strings.Contains(err.Error(), `unsupported attribute type uint64 for "b"`) {
		t.Fatalf("missing invalid attribute error: %v", err)
	}
}

func TestTenantMetricsDiscoversLateCounterKeys(t *testing.T) {
	p := NewProjection(processStart)
	a := Attribution{CollectorSource{"tenant-a", "teams.call_records", "graph"}, SteadyState}
	for i, result := range []RunResult{RunEmpty, RunSuccess, RunSuccess} {
		at := processStart.Add(time.Duration(i) * time.Minute)
		n := uint64(i)
		if err := p.ObservePoll(CompletedPoll{a, at, result, RecordCounts{Fetched: n, Mapped: n, Emitted: n}}); err != nil {
			t.Fatal(err)
		}
		ms := p.TenantMetrics(at)
		if i == 0 && len(ms) != 2 {
			t.Fatalf("unexpected empty run metrics: %+v", ms)
		}
		if i != 0 {
			assertNumber(t, ms, recordOutcomes, "{record}", at, processStart, float64(i*(i+1)/2), map[string]any{"tenant_id": "tenant-a", "io.m7kni.exporter.collector.name": "teams.call_records", "ingest_transport": "graph", "outcome": "mapped"})
		}
	}
}
