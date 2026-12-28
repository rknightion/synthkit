// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	reportWatermarkMetric = "graph2otel.collector.watermark_timestamp"
	reportWatermarkID     = "catalogue/metric/" + reportWatermarkMetric
	reportFinishedMetric  = "graph2otel.collection.last_timestamp"
	reportDurationMetric  = "io.m7kni.exporter.collector.duration"
	reportDurationID      = "catalogue/metric/" + reportDurationMetric
)

func captureReportSourceGap(t *testing.T) []otlp.MetricResource {
	t.Helper()
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	jump := start.Add(2 * time.Hour)
	poll := reportWatermarkRunner(t, "teams_pstn")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var evidence []otlp.MetricResource
	var lastFinished time.Time
	var completions, incomplete int
	check := func(at, finished, wantWatermark time.Time) {
		t.Helper()
		frames := poll(ctx, at)
		if finished.After(lastFinished) {
			lastFinished = finished
			completions++
			if wantWatermark.IsZero() {
				incomplete++
			}
		}
		for _, collector := range []string{"teams.pstn_calls", "teams.direct_routing_calls"} {
			if p, ok := findReportGauge(t, frames, reportFinishedMetric, collector, at, "s"); !ok || p.Value != float64(finished.Unix()) {
				t.Fatalf("%s at %s: no completion at %s", collector, at, finished)
			}
			p, present := findReportGauge(t, frames, reportWatermarkMetric, collector, at, "s")
			if wantWatermark.IsZero() {
				if present {
					t.Fatalf("%s at %s: source-gap overlap must omit the watermark, got %g", collector, at, p.Value)
				}
			} else {
				if !present || p.Value != float64(wantWatermark.Unix()) || !wantWatermark.Before(p.Time) {
					t.Fatalf("%s at %s: watermark=%g present=%t, want %s", collector, at, p.Value, present, wantWatermark)
				}
				t.Logf("%s: captured watermark=%s at %s", collector, time.Unix(int64(p.Value), 0).UTC(), p.Time)
			}
			checkReportGapErrors(t, frames, collector, start, at, !wantWatermark.IsZero(), at.Equal(jump), completions, incomplete)
		}
		for _, frame := range frames {
			for _, m := range frame.Metrics {
				if ((m.Name == "graph2otel.collector.availability" || m.Name == reportWatermarkMetric || m.Name == reportErrorMetric) && len(m.Numbers) != 0) ||
					(m.Name == reportDurationMetric && len(m.Histograms) != 0) {
					frame.Metrics = []otlp.Metric{m}
					evidence = append(evidence, frame)
				}
			}
		}
	}
	check(start, start, start.Add(-15*time.Minute))
	ordinary := start.Add(6 * time.Minute)
	check(ordinary, ordinary, start.Add(-10*time.Minute))
	check(jump, jump, time.Time{})
	check(jump.Add(time.Minute), jump, time.Time{})

	// Preserve the existing runner proof's bounded catch-up and inclusive
	// overlap boundary. Completion advances while the watermark is absent.
	lastMissing := start.Add(time.Hour)
	for at := jump.Add(time.Hour); at.Before(lastMissing.Add(24*time.Hour + 15*time.Minute)); at = at.Add(time.Hour) {
		check(at, at, time.Time{})
	}
	lastOverlapping := lastMissing.Add(24*time.Hour + 20*time.Minute)
	for _, at := range []time.Time{lastOverlapping.Add(-5 * time.Minute), lastOverlapping} {
		check(at, at, time.Time{})
	}
	recovered := lastOverlapping.Add(5 * time.Minute)
	for _, at := range []time.Time{recovered, recovered.Add(5 * time.Minute)} {
		check(at, at, at.Add(-15*time.Minute))
	}
	t.Logf("PSTN and Direct Routing watermark: cold=%s; absent at gap and through %s; recovered=%s at export %s",
		start.Add(-15*time.Minute), lastOverlapping, recovered.Add(-15*time.Minute), recovered)

	// With the same source configured but only the call-record consumer,
	// no report collector may complete or publish a watermark or error.
	noReports := reportWatermarkRunner(t, "teams_calls")
	for _, at := range []time.Time{start, jump} {
		frames := noReports(ctx, at)
		if len(frames) == 0 {
			t.Fatalf("no registered capture for the no-report-consumer control at %s", at)
		}
		for _, collector := range []string{"teams.pstn_calls", "teams.direct_routing_calls"} {
			for _, metric := range []string{reportFinishedMetric, reportWatermarkMetric} {
				if _, present := findReportGauge(t, frames, metric, collector, at, "s"); present {
					t.Fatalf("%s at %s: %s emitted without a report consumer", collector, at, metric)
				}
			}
			if errs := reportCounters(t, frames, reportErrorMetric, "{error}", "error.type", collector, start, at, 3); len(errs) != 0 {
				t.Fatalf("%s at %s: errors emitted without a report consumer: %v", collector, at, errs)
			}
		}
	}
	return evidence
}

func findReportGauge(t *testing.T, frames []otlp.MetricResource, metric, collector string, at time.Time, unit string) (otlp.NumberPoint, bool) {
	t.Helper()
	var found otlp.NumberPoint
	var present bool
	for _, frame := range frames {
		for _, m := range frame.Metrics {
			if m.Name != metric {
				continue
			}
			for _, p := range m.Numbers {
				if p.Attrs["io.m7kni.exporter.collector.name"] != collector {
					continue
				}
				kind, err := metricKind(m)
				if present || err != nil || kind != "gauge" || m.Unit != unit || len(p.Attrs) != 2 || p.Attrs["tenant_id"] != fixtureTenant ||
					!p.Time.Equal(at) || !p.Start.IsZero() {
					t.Fatalf("%s/%s at %s: wrong point kind, unit, labels or clock, or duplicate", metric, collector, at)
				}
				found, present = p, true
			}
		}
	}
	return found, present
}

func reportWatermarkRunner(t *testing.T, consumer string) func(context.Context, time.Time) []otlp.MetricResource {
	t.Helper()
	// Same authored source and workload as the runner watermark test, with an
	// explicit synthetic tenant so the catalogue point's scope is testable.
	const decl = `name: graph-smoke
timezone: UTC
environments: [{name: prod}]
integrations:
  graph2otel:
    tenant:
      id: ` + fixtureTenant + `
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
	reg := runner.Catalog()
	bp, err := blueprint.Load([]byte(decl+"    "+consumer+": {enabled: true}\n"), reg)
	if err != nil {
		t.Fatal(err)
	}
	metrics := otlp.NewMetrics("", "", "", true)
	metrics.Capture = true
	run := runner.New(runner.Sinks{OTLPMetrics: metrics}, reg, runner.Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	var prior int
	return func(ctx context.Context, at time.Time) []otlp.MetricResource {
		t.Helper()
		if err := run.RunOnce(ctx, at); err != nil {
			t.Fatalf("run at %s: %v", at, err)
		}
		all := metrics.Captured()
		frames := all[prior:]
		prior = len(all)
		return frames
	}
}

// The catalogue-only removal controls change one native input and leave
// the separately checked dashboard selections intact.
func reportGapCatalogueWitness(i capture, fallback inputWitness) inputWitness {
	return func(r requirement) (bool, error) {
		if r.id == reportWatermarkID || r.id == reportErrorID || r.id == reportDurationID {
			return i.catalogue.catalogueWitness(r)
		}
		return fallback(r)
	}
}

func checkReportWatermarkRemoval(t *testing.T, c catalogue, pending fs.FS, reqs []requirement, baseline inputWitness, frames []otlp.MetricResource) {
	t.Helper()
	t.Run("actual_report_watermark_removal", func(t *testing.T) {
		without, err := observed(c, fixtureTenant, withoutMetric(frames, reportWatermarkMetric), nil)
		if err != nil {
			t.Fatal(err)
		}
		problems := checkPending(pending, reqs, reportGapCatalogueWitness(without, baseline))
		want := reportWatermarkID + ": uncovered and not pending in selfobs-collectors.json"
		if len(problems) != 1 || problems[0].Error() != want {
			t.Fatalf("want exactly %q, got %v", want, problems)
		}
		t.Log(problems[0])
	})
}

// The source-gap run captures its own availability, including the degraded
// state. Its selectors and picker must both work without the ordinary fixture.
func reportGapWitness(c catalogue, i capture, fallback inputWitness) inputWitness {
	native := reportGapCatalogueWitness(i, fallback)
	bound := i.withBindings(c, i.observation, fixtureTenant, i.witness)
	return func(r requirement) (bool, error) {
		switch r.id {
		case "dashboard/main/panel-454/A/metric/graph2otel.collector.availability",
			"dashboard/main/panel-474/A/metric/graph2otel.collector.availability",
			"dashboard/main/panel-484/A/metric/graph2otel.collector.watermark_timestamp",
			"dashboard/main/panel-485/A/metric/io.m7kni.exporter.collector.errors",
			"dashboard/teams/panel-130/A/metric/graph2otel.collector.watermark_timestamp":
			return bound(r)
		}
		return native(r)
	}
}
