// SPDX-License-Identifier: AGPL-3.0-only

package selfobscollectors

import (
	"context"
	"fmt"
	"maps"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestCollectorHealthProjection(t *testing.T) {
	const tenant = "00000000-0000-4000-8000-000000000001"
	const window, snapshot = "teams.call_records", "teams.network_topology"
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := newProjection(tenant, start, []collectorSpec{
		{name: window, transport: "graph", interval: 5 * time.Minute},
		{name: snapshot, transport: "teams_admin", interval: time.Hour},
	})
	at := start
	observe := func(poll common.CompletedPoll) {
		t.Helper()
		poll.Collector = window
		if err := p.observePoll(at, poll, true); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(name, unit string, kind otlp.MetricKind, collector string, extra map[string]any, value float64) {
		t.Helper()
		for _, m := range p.metrics(at, nil) {
			if m.Name != name {
				continue
			}
			attrs := map[string]any{"tenant_id": tenant, "collector": collector}
			maps.Copy(attrs, extra)
			for _, point := range m.Numbers {
				if !maps.Equal(point.Attrs, attrs) {
					continue
				}
				wantStart := time.Time{}
				if kind == otlp.MetricSum {
					wantStart = start
				}
				if m.Unit != unit || m.Kind != kind || (kind == otlp.MetricSum && (!m.Monotonic || m.Temporality != otlp.TemporalityCumulative)) ||
					point.Value != value || point.Time != at || point.Start != wantStart {
					t.Fatalf("%s %v = %+v (%s, kind %d); want %v %s, kind %d, times %s/%s", name, attrs, point, m.Unit, m.Kind, value, unit, kind, wantStart, at)
				}
				return
			}
		}
		t.Fatalf("missing %s for %s %v", name, collector, extra)
	}
	absent := func(name, collector string) {
		t.Helper()
		for _, m := range p.metrics(at, nil) {
			for _, point := range m.Numbers {
				if m.Name == name && point.Attrs["collector"] == collector {
					t.Fatalf("unexpected %s for %s: %+v", name, collector, point)
				}
			}
		}
	}
	availability := func(collector, transport, state, reason string) {
		t.Helper()
		expect("graph2otel.collector.availability", "{collector}", otlp.MetricGauge, collector,
			map[string]any{"collector.transport": transport, "state": state, "reason": reason}, 1)
		for _, m := range p.metrics(at, nil) {
			if m.Name == "graph2otel.collector.availability" && len(m.Numbers) != 2 {
				t.Fatalf("availability must replace the old state, got %v", m.Numbers)
			}
		}
	}
	availability(window, "graph", "starting", "no_completed_run")
	availability(snapshot, "teams_admin", "starting", "no_completed_run")
	absent("graph2otel.scrape.last_timestamp", window)
	absent("graph2otel.collector.watermark_timestamp", window)

	finish := start.Add(2 * time.Second)
	at = start.Add(time.Minute)
	observe(common.CompletedPoll{Finished: finish, Duration: 2 * time.Second, Result: common.PollFailure, Cause: "timeout", Err: fmt.Errorf("request: %w", context.DeadlineExceeded)})
	availability(window, "graph", "failed", "timeout")
	expect("graph2otel.scrape.duration", "s", otlp.MetricGauge, window, nil, 2)
	expect("graph2otel.scrape.success", "1", otlp.MetricGauge, window, nil, 0)
	expect("graph2otel.scrape.staleness", "s", otlp.MetricGauge, window, nil, 2)
	expect("graph2otel.scrape.last_timestamp", "s", otlp.MetricGauge, window, nil, float64(finish.Unix()))
	expect("graph2otel.scrape.budget", "1", otlp.MetricGauge, window, nil, 2.0/300)
	expect("graph2otel.scrape.errors", "1", otlp.MetricSum, window, map[string]any{"error.type": "timeout"}, 1)
	expect("graph2otel.scrape.outcomes", "{run}", otlp.MetricSum, window, map[string]any{"ingest_transport": "graph", "result": "failure"}, 1)
	absent("graph2otel.scrape.duration", snapshot)

	at = start.Add(6 * time.Minute)
	cursor := start.Add(-time.Hour)
	observe(common.CompletedPoll{Finished: finish.Add(5 * time.Minute), Duration: time.Second, Result: common.PollEmpty, Watermark: &cursor})
	availability(window, "graph", "healthy_empty", "empty")
	expect("graph2otel.collector.watermark_timestamp", "s", otlp.MetricGauge, window, nil, float64(cursor.Unix()))
	absent("graph2otel.collector.watermark_timestamp", snapshot)
	expect("graph2otel.scrape.success", "1", otlp.MetricGauge, window, nil, 1)
	expect("graph2otel.scrape.staleness", "s", otlp.MetricGauge, window, nil, 0)
	expect("graph2otel.scrape.errors", "1", otlp.MetricSum, window, map[string]any{"error.type": "timeout"}, 1)
	expect("graph2otel.scrape.outcomes", "{run}", otlp.MetricSum, window, map[string]any{"ingest_transport": "graph", "result": "empty"}, 1)

	at = start.Add(11 * time.Minute)
	observe(common.CompletedPoll{Finished: finish.Add(10 * time.Minute), Duration: time.Second, Result: common.PollPartial, Cause: "mapping_error"})
	availability(window, "graph", "degraded", "mapping_error")
	expect("graph2otel.scrape.staleness", "s", otlp.MetricGauge, window, nil, 300)
	expect("graph2otel.collector.watermark_timestamp", "s", otlp.MetricGauge, window, nil, float64(cursor.Unix()))
	expect("graph2otel.scrape.errors", "1", otlp.MetricSum, window, map[string]any{"error.type": "error"}, 1)

	at = start.Add(16 * time.Minute)
	observe(common.CompletedPoll{Finished: finish.Add(15 * time.Minute), Duration: time.Second, Result: common.PollFailure, Cause: "permission_denied"})
	availability(window, "graph", "blocked", "permission_denied")
	expect("graph2otel.scrape.success", "1", otlp.MetricGauge, window, nil, 0)
	expect("graph2otel.scrape.staleness", "s", otlp.MetricGauge, window, nil, 0)
	expect("graph2otel.scrape.errors", "1", otlp.MetricSum, window, map[string]any{"error.type": "error"}, 2)
	expect("graph2otel.scrape.outcomes", "{run}", otlp.MetricSum, window, map[string]any{"ingest_transport": "graph", "result": "failure"}, 2)
}
