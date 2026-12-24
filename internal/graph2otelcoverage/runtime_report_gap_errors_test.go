// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"io/fs"
	"math"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	reportErrorMetric = "io.m7kni.exporter.collector.errors"
	reportErrorID     = "catalogue/metric/" + reportErrorMetric
)

func checkReportGapErrors(t *testing.T, frames []otlp.MetricResource, collector string, start, at time.Time, healthy, firstGap bool, completions, incomplete int) {
	t.Helper()
	errs := reportCounters(t, frames, reportErrorMetric, "{error}", "error.type", collector, start, at, 3)
	if incomplete == 0 {
		if len(errs) != 0 {
			t.Fatalf("%s at %s: clean scans must not publish error counters: %v", collector, at, errs)
		}
	} else if len(errs) != 1 || errs["error"] != float64(incomplete) {
		t.Fatalf("%s at %s: cumulative local errors=%v, want %d ordinary errors", collector, at, errs, incomplete)
	}
	// Reconcile with separately captured poll outcomes, not with the presence
	// of a watermark or with a sink error. The jump itself is a partial scan.
	outcomes := reportCounters(t, frames, "graph2otel.collection.outcomes", "{run}", "result", collector, start, at, 4)
	for result := range outcomes {
		switch result {
		case "empty", "success", "partial", "failure":
		default:
			t.Fatalf("%s: unexpected poll result %q", collector, result)
		}
	}
	if outcomes["partial"]+outcomes["failure"] != float64(incomplete) ||
		outcomes["empty"]+outcomes["success"] != float64(completions-incomplete) ||
		firstGap && (outcomes["partial"] != 1 || outcomes["failure"] != 0) {
		t.Fatalf("%s at %s: inconsistent outcomes %v for %d completions and %d incomplete scans", collector, at, outcomes, completions, incomplete)
	}
	wantSuccess := 0.0
	if healthy {
		wantSuccess = 1
	}
	p, ok := findReportGauge(t, frames, "graph2otel.collection.success", collector, at, "1")
	if !ok || p.Value != wantSuccess {
		t.Fatalf("%s at %s: collection success=%g present=%t, want %g", collector, at, p.Value, ok, wantSuccess)
	}
	if firstGap {
		var degraded int
		for _, frame := range frames {
			for _, metric := range frame.Metrics {
				if metric.Name != "graph2otel.collector.availability" {
					continue
				}
				for _, p := range metric.Numbers {
					if p.Attrs["io.m7kni.exporter.collector.name"] != collector {
						continue
					}
					if metric.Kind != otlp.MetricGauge || metric.Unit != "{collector}" || p.Value != 1 || !p.Time.Equal(at) || !p.Start.IsZero() ||
						p.Attrs["tenant_id"] != fixtureTenant || p.Attrs["collector.transport"] != "graph" || p.Attrs["state"] != "degraded" || p.Attrs["reason"] != "accounting_mismatch" {
						t.Fatalf("%s: first gap did not report a local source accounting mismatch", collector)
					}
					degraded++
				}
			}
		}
		if degraded != 1 {
			t.Fatalf("%s: want one current degraded observation, got %d", collector, degraded)
		}
	}
	if at.Equal(start) || firstGap || healthy && incomplete > 0 {
		t.Logf("%s at %s: source success=%g, outcomes=%v, native cumulative errors=%v", collector, at, p.Value, outcomes, errs)
	}
}

func reportCounters(t *testing.T, frames []otlp.MetricResource, name, unit, dimension, collector string, start, at time.Time, attrs int) map[string]float64 {
	t.Helper()
	values := map[string]float64{}
	for _, frame := range frames {
		for _, metric := range frame.Metrics {
			if metric.Name != name {
				continue
			}
			for _, p := range metric.Numbers {
				if p.Attrs["io.m7kni.exporter.collector.name"] != collector {
					continue
				}
				key, _ := p.Attrs[dimension].(string)
				_, duplicate := values[key]
				if metric.Kind != otlp.MetricSum || !metric.Monotonic || metric.Temporality != otlp.TemporalityCumulative || metric.Unit != unit ||
					!p.Start.Equal(start) || !p.Time.Equal(at) || len(p.Attrs) != attrs || p.Attrs["tenant_id"] != fixtureTenant || key == "" || duplicate ||
					p.Value <= 0 || math.IsInf(p.Value, 0) || p.Value != math.Trunc(p.Value) || dimension == "result" && p.Attrs["ingest_transport"] != "graph" {
					t.Fatalf("%s/%s at %s: wrong cumulative sum, clock, unit or labels, or duplicate", collector, name, at)
				}
				values[key] = p.Value
			}
		}
	}
	return values
}

func checkReportGapErrorRemoval(t *testing.T, c catalogue, pending fs.FS, reqs []requirement, baseline inputWitness, frames []otlp.MetricResource) {
	t.Helper()
	t.Run("actual_report_gap_error_removal", func(t *testing.T) {
		without, err := observed(c, fixtureTenant, withoutMetric(frames, reportErrorMetric), nil)
		if err != nil {
			t.Fatal(err)
		}
		problems := checkPending(pending, reqs, reportGapCatalogueWitness(without, baseline))
		want := reportErrorID + ": uncovered and not pending in selfobs-collectors.json"
		if len(problems) != 1 || problems[0].Error() != want {
			t.Fatalf("want exactly %q, got %v", want, problems)
		}
		t.Log(problems[0])
	})
}
