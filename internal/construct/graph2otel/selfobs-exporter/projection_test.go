// SPDX-License-Identifier: AGPL-3.0-only

package selfobsexporter

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

var processStart = time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

func TestSeriesReportCountsUnionOfStampedPoints(t *testing.T) {
	at := processStart.Add(time.Minute)
	point := func(tenant, state string, value float64) otlp.NumberPoint {
		return otlp.NumberPoint{Time: at, Value: value, Attrs: map[string]any{"tenant_id": tenant, "call_health": state}}
	}
	const calls = "teams.calls"
	const distribution = "teams.stream.jitter"
	a := []otlp.Metric{
		{Name: calls, Kind: otlp.MetricSum, Monotonic: true, Numbers: []otlp.NumberPoint{
			point("tenant-a", "good", 3), point("tenant-a", "good", 4), point("tenant-a", "poor", 2),
		}},
		{Name: distribution, Kind: otlp.MetricHistogram, Histograms: []otlp.HistogramPoint{
			{Count: 200, Attrs: map[string]any{"tenant_id": "tenant-a"}},
		}},
		{Name: "graph2otel.series.limit", Kind: otlp.MetricGauge, Numbers: []otlp.NumberPoint{{Value: 10}}},
	}
	b := []otlp.Metric{{Name: calls, Kind: otlp.MetricSum, Monotonic: true, Numbers: []otlp.NumberPoint{point("tenant-b", "good", 11)}}}
	c := []otlp.Metric{{Name: calls, Kind: otlp.MetricSum, Monotonic: true, Numbers: []otlp.NumberPoint{point("tenant-c", "good", 29)}}}

	check := func(at time.Time, total, active int, batches ...[]otlp.Metric) {
		t.Helper()
		got, err := SeriesMetrics(at, batches...)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 {
			t.Fatalf("series report = %v, want active and total instruments", got)
		}
		assertNumber(t, got, "graph2otel.series.total", "{series}", at, time.Time{}, float64(total), nil)
		assertNumber(t, got, "graph2otel.series.active", "{series}", at, time.Time{}, float64(active), map[string]any{"metric.name": calls})
		wantActivePoints := 1
		if total > active {
			assertNumber(t, got, "graph2otel.series.active", "{series}", at, time.Time{}, 1, map[string]any{"metric.name": distribution})
			wantActivePoints++
		}
		if m := findMetric(t, got, "graph2otel.series.active"); len(m.Numbers) != wantActivePoints {
			t.Fatalf("active points = %+v, want %d", m.Numbers, wantActivePoints)
		}
	}
	check(at, 5, 4, a, b, c, a) // Replayed observations are not extra series.
	check(at, 5, 4, c, b, a)
	check(at, 3, 2, a)
	check(at.Add(time.Minute), 1, 1, b) // A new report does not inherit missing series.
}

func TestHandoffCountsTypedPointsNotValuesOrUniqueSeries(t *testing.T) {
	p := NewProjection(processStart)
	at := processStart.Add(time.Minute)
	const collector = "teams.call_records"
	a := Attribution{CollectorSource: CollectorSource{"tenant-a", collector, "graph"}, TrafficClass: ColdStartBackfill}
	b := Attribution{CollectorSource: CollectorSource{"tenant-b", collector, "graph"}, TrafficClass: SteadyState}
	attrsA := map[string]any{"tenant_id": a.TenantID}
	attrsB := map[string]any{"tenant_id": b.TenantID}

	point := otlp.NumberPoint{Value: 200, Attrs: attrsA}
	handoff := []otlp.Metric{
		{Name: "teams.calls", Kind: otlp.MetricSum, Monotonic: true, Numbers: []otlp.NumberPoint{point, point}},
		{Name: "teams.stream.jitter", Kind: otlp.MetricHistogram, Histograms: []otlp.HistogramPoint{
			{Count: 500, Attrs: attrsA},
		}},
	}
	call := otlp.LogRecord{EventName: "teams.call", Attrs: attrsA}
	stream := otlp.LogRecord{EventName: "teams.call_stream", Attrs: attrsA}
	if err := p.ObserveHandoff(a, handoff, []otlp.LogRecord{call, stream, stream}); err != nil {
		t.Fatal(err)
	}
	if err := p.ObserveHandoff(b, nil, []otlp.LogRecord{{EventName: "teams.call", Attrs: attrsB}}); err != nil {
		t.Fatal(err)
	}

	const name = "graph2otel.ingest.emitted_points"
	check := func(ms []otlp.Metric, at time.Time, aMetric, aLog float64) {
		t.Helper()
		if len(ms) != 1 || len(findMetric(t, ms, name).Numbers) != 3 {
			t.Fatalf("handoff-only metrics = %+v, want exactly three nonzero attributed rows", ms)
		}
		for _, row := range []struct {
			a      Attribution
			signal string
			value  float64
		}{{a, "metric", aMetric}, {a, "log", aLog}, {b, "log", 1}} {
			assertNumber(t, ms, name, "{point}", at, processStart, row.value, map[string]any{
				"tenant_id": row.a.TenantID, "io.m7kni.exporter.collector.name": collector, "ingest_transport": "graph",
				"traffic_class": string(row.a.TrafficClass), "signal": row.signal,
			})
		}
	}
	check(p.TenantMetrics(at), at, 3, 3)
	if err := p.ObserveHandoff(b, handoff, nil); err == nil {
		t.Fatal("accepted points stamped for a different tenant")
	}
	if err := p.ObserveHandoff(a, handoff[:1], nil); err != nil {
		t.Fatal(err)
	}
	at = at.Add(time.Minute)
	check(p.TenantMetrics(at), at, 5, 3)
	check(p.TenantMetrics(at), at, 5, 3) // Reporting does not consume or add evidence.
}

func TestCompletedPollsReconcileFetchedWithoutInferringFromEmittedPoints(t *testing.T) {
	p := NewProjection(processStart)
	at := processStart.Add(time.Minute)
	const collector = "teams.call_records"
	const source = "graph2otel.ingest.source_records"
	const records = "graph2otel.record.outcomes"
	const runs = "graph2otel.collection.outcomes"
	a := CollectorSource{"tenant-a", collector, "graph"}
	b := CollectorSource{"tenant-b", collector, "graph"}
	observe := func(c CollectorSource, phase TrafficClass, result RunResult, counts RecordCounts) {
		t.Helper()
		if err := p.ObservePoll(CompletedPoll{Attribution{c, phase}, at, result, counts}); err != nil {
			t.Fatal(err)
		}
	}
	if got := p.TenantMetrics(at); len(got) != 0 {
		t.Fatalf("absent polls produced %v", got)
	}
	observe(a, ColdStartBackfill, RunPartial, RecordCounts{Fetched: 8, Mapped: 4, Emitted: 3, Deduped: 1, Filtered: 2, Dropped: 1, Errored: 1})
	observe(b, SteadyState, RunEmpty, RecordCounts{})
	attrs := func(c CollectorSource, key, val string) map[string]any {
		return map[string]any{"tenant_id": c.TenantID, "io.m7kni.exporter.collector.name": collector, "ingest_transport": "graph", key: val}
	}
	check := func(name, unit string, value float64, attrs map[string]any) {
		t.Helper()
		assertNumber(t, p.TenantMetrics(at), name, unit, at, processStart, value, attrs)
	}
	check(source, "{record}", 8, attrs(a, "traffic_class", "cold_start_backfill"))
	check(source, "{record}", 0, attrs(b, "traffic_class", "steady_state")) // Witnessed empty, not missing.
	check(runs, "{run}", 1, attrs(a, "result", "partial"))
	check(runs, "{run}", 1, attrs(b, "result", "empty"))
	for k, v := range map[string]float64{"fetched": 8, "mapped": 4, "emitted": 3, "deduped": 1, "filtered": 2, "dropped": 1, "errored": 1} {
		check(records, "{record}", v, attrs(a, "outcome", k))
	}
	if ms := p.TenantMetrics(at); len(ms) != 3 || len(findMetric(t, ms, records).Numbers) != 7 {
		t.Fatalf("unexpected evidence for empty or unobserved outcomes: %+v", ms)
	}

	at = at.Add(time.Minute)
	observe(a, SteadyState, RunSuccess, RecordCounts{Fetched: 2, Mapped: 2, Emitted: 2})
	observe(b, SteadyState, RunEmpty, RecordCounts{})
	check(source, "{record}", 8, attrs(a, "traffic_class", "cold_start_backfill"))
	check(source, "{record}", 2, attrs(a, "traffic_class", "steady_state"))
	check(records, "{record}", 10, attrs(a, "outcome", "fetched"))
	check(records, "{record}", 5, attrs(a, "outcome", "emitted"))
	check(runs, "{run}", 2, attrs(b, "result", "empty"))
	check(runs, "{run}", 1, attrs(a, "result", "success"))
	if err := p.ObservePoll(CompletedPoll{Attribution{a, SteadyState}, at, "unbounded", RecordCounts{}}); err == nil {
		t.Fatal("accepted an unsourced run label")
	}
}

func TestEventLagUsesOfferClockBeforeAdmissionAndRetainsCumulativeBuckets(t *testing.T) {
	p := NewProjection(processStart)
	at := processStart.Add(time.Minute)
	c := CollectorSource{"tenant-a", "teams.call_records", "graph"}
	offer := func(eventAt time.Time, transport string) {
		t.Helper()
		if err := p.ObserveLogOffer(c, at, otlp.LogRecord{
			EventName: "teams.call", Time: eventAt, ObservedTime: at.Add(10 * time.Second),
			Attrs: map[string]any{"ingest_transport": transport},
		}); err != nil {
			t.Fatal(err)
		}
	}
	offer(time.Time{}, "")
	if ms := p.TenantMetrics(at); len(ms) != 0 {
		t.Fatalf("undated source record produced %v", ms)
	}
	offer(at.Add(-5*time.Second), "")    // Equality goes in the bucket ending at 5s.
	offer(at.Add(time.Second), "")       // Future source time floors to zero.
	offer(at.Add(-48*time.Hour), "blob") // Lag exists even if the log never reaches handoff.

	check := func(transport string, count uint64, sum, min, max float64, buckets []uint64) {
		t.Helper()
		ms := p.TenantMetrics(at.Add(30 * time.Second)) // Reporting is later than observation.
		m := findMetric(t, ms, "graph2otel.event.lag")
		if len(ms) != 1 || m.Unit != "s" || m.Kind != otlp.MetricHistogram || m.Temporality != otlp.TemporalityCumulative || len(m.Histograms) != 2 {
			t.Fatalf("lag-only report: %+v", ms)
		}
		attrs := map[string]any{"tenant_id": "tenant-a", "io.m7kni.exporter.collector.name": "teams.call_records", "ingest_transport": transport}
		for _, h := range m.Histograms {
			if !maps.Equal(h.Attrs, attrs) {
				continue
			}
			if !h.Start.Equal(processStart) || !h.Time.Equal(at.Add(30*time.Second)) || h.Count != count || h.Sum != sum || !h.HasMinMax || h.Min != min || h.Max != max ||
				!slices.Equal(h.Bounds, []float64{1, 5, 15, 30, 60, 300, 900, 3600, 21600, 86400}) || !slices.Equal(h.BucketCounts, buckets) {
				t.Fatalf("lag %q = %+v, want %d observations, sum %v, min %v, max %v, buckets %v", transport, h, count, sum, min, max, buckets)
			}
			return
		}
		t.Fatalf("missing lag for %v", attrs)
	}
	check("graph", 2, 5, 0, 5, []uint64{1, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	check("blob", 1, 172800, 172800, 172800, []uint64{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1})
	at = at.Add(time.Minute)
	offer(at.Add(-17*time.Second), "")
	check("graph", 3, 22, 0, 17, []uint64{1, 1, 0, 1, 0, 0, 0, 0, 0, 0, 0})
	check("blob", 1, 172800, 172800, 172800, []uint64{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1})
}

func findMetric(t *testing.T, ms []otlp.Metric, name string) otlp.Metric {
	t.Helper()
	for _, m := range ms {
		if m.Name == name {
			return m
		}
	}
	t.Fatalf("missing %s in %+v", name, ms)
	return otlp.Metric{}
}

func assertNumber(t *testing.T, ms []otlp.Metric, name, unit string, at, start time.Time, want float64, attrs map[string]any) {
	t.Helper()
	m := findMetric(t, ms, name)
	kind := otlp.MetricGauge
	if !start.IsZero() {
		kind = otlp.MetricSum
	}
	if m.Unit != unit || m.Kind != kind || m.Monotonic != !start.IsZero() || m.Temporality != otlp.TemporalityCumulative {
		t.Fatalf("%s descriptor = %+v", name, m)
	}
	for _, p := range m.Numbers {
		if maps.Equal(p.Attrs, attrs) {
			if p.Value != want || !p.Time.Equal(at) || !p.Start.Equal(start) {
				t.Fatalf("%s %v: got %+v, want value %v at %s from %s", name, attrs, p, want, at, start)
			}
			return
		}
	}
	t.Fatalf("%s missing point with %v in %+v", name, attrs, m.Numbers)
}
