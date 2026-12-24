// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Exercise the stock registry with both phone reports but no Graph call-record
// consumer. The authored sources serve both routes, independently of delivery.
func TestGraph2otelReportWatermarkAcrossSourceGap(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	tick := graph2otelReportWatermarkRunner(t, true)
	cold := tick(t.Context(), start)
	ordinary := tick(t.Context(), start.Add(6*time.Minute))
	jump := start.Add(2 * time.Hour)
	gap := tick(t.Context(), jump)
	between := tick(t.Context(), jump.Add(time.Minute))
	for _, collector := range []string{"teams.pstn_calls", "teams.direct_routing_calls"} {
		cold.want(t, collector, start, start.Add(-15*time.Minute), "empty", 1)
		ordinary.want(t, collector, start.Add(6*time.Minute), start.Add(-10*time.Minute), "empty", 2)
		gap.want(t, collector, jump, time.Time{}, "partial", 1)
		between.want(t, collector, jump, time.Time{}, "partial", 1)
	}

	// Catch up exactly an hour at a time. These scans continue to deliver
	// available rows but cannot certify the missing source minutes.
	lastMissing := start.Add(time.Hour)
	for at := jump.Add(time.Hour); at.Before(lastMissing.Add(24*time.Hour + 15*time.Minute)); at = at.Add(time.Hour) {
		tick(t.Context(), at).wantNoReportWatermark(t, at)
	}
	lastOverlappingPoll := lastMissing.Add(24*time.Hour + 20*time.Minute)
	before := lastOverlappingPoll.Add(-5 * time.Minute)
	tick(t.Context(), before).wantNoReportWatermark(t, before)
	// The previous scan ended 15 minutes before its grid time. Its 24-hour
	// overlap still includes the last missing timestamp at exact equality.
	tick(t.Context(), lastOverlappingPoll).wantNoReportWatermark(t, lastOverlappingPoll)
	recovered := lastOverlappingPoll.Add(5 * time.Minute)
	for _, at := range []time.Time{recovered, recovered.Add(5 * time.Minute)} {
		got := tick(t.Context(), at)
		for _, collector := range []string{"teams.pstn_calls", "teams.direct_routing_calls"} {
			got.want(t, collector, at, at.Add(-15*time.Minute), "", 0)
			if healthy := got[reportMetricKey{collector, "graph2otel.collection.outcomes", "success"}] + got[reportMetricKey{collector, "graph2otel.collection.outcomes", "empty"}]; healthy != 3+at.Sub(recovered).Minutes()/5 {
				t.Errorf("%s at %s: healthy poll count %v includes incomplete scans or misses recovery", collector, at, healthy)
			}
		}
	}
}

func TestGraph2otelReportWatermarkWithCancelledTick(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	tick := graph2otelReportWatermarkRunner(t, true)
	tick(t.Context(), start)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := tick(ctx, start.Add(5*time.Minute)); len(got) != 0 {
		t.Fatalf("cancelled tick emitted report health: %v", got)
	}
	at := start.Add(6 * time.Minute)
	got := tick(t.Context(), at)
	for _, collector := range []string{"teams.pstn_calls", "teams.direct_routing_calls"} {
		// A cancellation before input is attempted leaves the minutes for the
		// next bounded catch-up. They are not a gap.
		got.want(t, collector, at, start.Add(-10*time.Minute), "empty", 2)
	}
}

func TestGraph2otelReportWatermarkWithoutReportConsumer(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	tick := graph2otelReportWatermarkRunner(t, false)
	for _, at := range []time.Time{start, start.Add(2 * time.Hour)} {
		if got := tick(t.Context(), at); len(got) != 0 {
			t.Fatalf("without report consumers, at %s observed report health: %v", at, got)
		}
	}
}

type reportMetricKey struct{ collector, name, result string }
type reportMetrics map[reportMetricKey]float64

func (got reportMetrics) want(t *testing.T, collector string, finished, cursor time.Time, result string, count float64) {
	t.Helper()
	if finish := got[reportMetricKey{collector, "graph2otel.collection.last_timestamp", ""}]; finish != float64(finished.Unix()) {
		t.Errorf("%s: last poll finished at %v, want %s", collector, finish, finished)
	}
	if watermark, present := got[reportMetricKey{collector, "graph2otel.collector.watermark_timestamp", ""}]; present != !cursor.IsZero() || present && watermark != float64(cursor.Unix()) {
		t.Errorf("%s at %s: watermark = %v (present %t), want %s (zero means absent)", collector, finished, watermark, present, cursor)
	}
	if result != "" {
		if n := got[reportMetricKey{collector, "graph2otel.collection.outcomes", result}]; n != count {
			t.Errorf("%s at %s: %s count = %v, want %v", collector, finished, result, n, count)
		}
	}
}

func (got reportMetrics) wantNoReportWatermark(t *testing.T, finished time.Time) {
	t.Helper()
	for _, collector := range []string{"teams.pstn_calls", "teams.direct_routing_calls"} {
		got.want(t, collector, finished, time.Time{}, "", 0)
	}
}

func graph2otelReportWatermarkRunner(t *testing.T, reportConsumer bool) func(context.Context, time.Time) reportMetrics {
	t.Helper()
	const voice = `    tenant:
      domain: example.org
      user_count: 4
      sites:
        - {name: office, country: GB, time_zone: UTC, phone_count: 3}
      trunks:
        - {name: primary, site: office, fqdn: edge.example.org}
    voice:
      numbers:
        - {site: office, slot: 1, route: operator_connect, subscriber: 1}
        - {site: office, slot: 2, route: direct_routing, subscriber: 2}
    teams_call_workload: {offered_inbound_per_busy_hour: 60}
    selfobs_collectors: {enabled: true}
`
	family := "    teams_calls: {enabled: true}\n"
	if reportConsumer {
		family = "    teams_pstn: {enabled: true}\n"
	}
	reg := Catalog()
	resolved, err := blueprint.Load([]byte("timezone: UTC\n"+graph2otelDecl+voice+family), reg)
	if err != nil {
		t.Fatal(err)
	}
	metrics := otlp.NewMetrics("", "", "", true)
	metrics.Capture = true
	r := New(Sinks{OTLPMetrics: metrics}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	if err := r.AddBlueprint(resolved); err != nil {
		t.Fatal(err)
	}
	var seen int
	return func(ctx context.Context, now time.Time) reportMetrics {
		t.Helper()
		if err := r.RunOnce(ctx, now); !errors.Is(err, ctx.Err()) {
			t.Fatalf("run at %s: %v, want %v", now, err, ctx.Err())
		}
		captured := metrics.Captured()
		got := reportMetrics{}
		for _, resource := range captured[seen:] {
			for _, metric := range resource.Metrics {
				for _, point := range metric.Numbers {
					collector, _ := point.Attrs["io.m7kni.exporter.collector.name"].(string)
					if collector != "teams.pstn_calls" && collector != "teams.direct_routing_calls" {
						continue
					}
					if !point.Time.Equal(now) {
						t.Fatalf("%s: report metric time %s, want %s", collector, point.Time, now)
					}
					result, _ := point.Attrs["result"].(string)
					got[reportMetricKey{collector, metric.Name, result}] = point.Value
				}
			}
		}
		seen = len(captured)
		return got
	}
}
