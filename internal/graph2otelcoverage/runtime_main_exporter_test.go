// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"math"
	"strings"
	"testing"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// The healthy writer and successful report jobs still publish explicit
// zero counters. Blob diagnostics instead require actual derived records.
func checkMainExporter(t *testing.T, c catalogue, reqs []requirement, frames []otlp.MetricResource, in capture, baseline inputWitness, withCapture func(capture) inputWitness) {
	t.Helper()
	targets := map[string]string{
		"graph2otel.otlp.delivery.export_failures":      "464/C",
		"graph2otel.otlp.delivery.force_flush_failures": "465/A",
		"graph2otel.otlp.delivery.shutdown_failures":    "466/A",
		"graph2otel.otlp.logs.dropped_records":          "469/A",
		"graph2otel.report_job.throttle_exhausted":      "505/A",
		"graph2otel.blob.endpoint_paths":                "536/A",
		"graph2otel.blob.event_age":                     "537/A",
		"graph2otel.blob.metric_emitted":                "540/A",
		"graph2otel.blob.metric_gated":                  "540/B",
	}
	for _, frame := range frames {
		for _, m := range frame.Metrics {
			if targets[m.Name] == "" {
				continue
			}
			for _, p := range m.Numbers {
				if strings.HasPrefix(m.Name, "graph2otel.blob.") {
					if !(p.Value > 0) || math.IsInf(p.Value, 0) || p.Attrs["tenant_id"] != fixtureTenant || p.Attrs["io.m7kni.exporter.collector.name"] == nil {
						t.Fatalf("%s: invalid blob reading %g at %s", m.Name, p.Value, p.Time)
					}
				} else if p.Value != 0 {
					t.Fatalf("%s: healthy capture recorded %g at %s, want zero", m.Name, p.Value, p.Time)
				}
			}
		}
	}
	for name, panel := range targets {
		t.Run("exporter_removal/"+name, func(t *testing.T) {
			removed := withCapture(in.withoutInstrument(c, name))
			want := map[string]bool{"catalogue/metric/" + name: true, "dashboard/main/panel-" + panel + "/metric/" + name: true}
			for _, r := range reqs {
				if !want[r.id] {
					continue
				}
				if ok, err := baseline(r); !ok || err != nil {
					t.Fatalf("%s: missing native input: %v", r.id, err)
				}
				if ok, err := removed(r); ok || err != nil {
					t.Fatalf("%s: removed input still witnessed or invalid: %t, %v", r.id, ok, err)
				}
				delete(want, r.id)
			}
			if len(want) != 0 {
				t.Fatalf("missing pinned exporter requirements %v", want)
			}
		})
	}
}
