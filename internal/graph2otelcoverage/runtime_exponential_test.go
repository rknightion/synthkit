// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	exporter "github.com/rknightion/synthkit/internal/construct/graph2otel"
	entrasignin "github.com/rknightion/synthkit/internal/construct/graph2otel/entra-signin"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestCaptureEntraExponentialHistograms(t *testing.T) {
	// Use the real projection and exporter with the offline sink, without
	// activating this passive family through the runner registry.
	world, err := common.NewWorld("histogram-proof", common.TenantConfig{Domain: "histograms.example.org", UserCount: new(2000)})
	if err != nil {
		t.Fatal(err)
	}
	construct, err := exporter.BuildWithWorld(world, []common.Family{entrasignin.NewProjection()}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	sink := otlp.NewMetrics("", "", "", true)
	sink.Capture = true
	now := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	if err := construct.Tick(t.Context(), now, &core.World{Shape: &shape.Engine{}, OTLPMetrics: sink}); err != nil {
		t.Fatal(err)
	}
	frames := sink.Captured()
	cat, reqs := pinnedCatalogue(t), pinnedRequirements(t)
	got, err := observed(cat, world.TenantID, frames, nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ name, unit, panel string }{
		{"entra.graph_activity.request.duration", "ms", "116"},
		{"entra.graph_activity.response.size", "By", "117"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !slices.ContainsFunc(slices.Collect(maps.Values(got.shapes)), func(s captureShape) bool {
				return s.Signal == tc.name && s.Kind == "exponential_histogram" && s.Unit == tc.unit && s.Scope == exporterScope &&
					slices.Equal(s.AttributeKeys, []string{"request_method", "tenant_id"}) && s.First.Equal(now) && s.Last.Equal(now)
			}) {
				t.Error("missing native capture shape")
			}
			for name, spec := range cat.prom {
				if spec.name == tc.name && len(got.points[name]) != 0 {
					t.Errorf("native input fabricated translated series %s", name)
				}
			}

			var native, dashboard requirement
			for _, r := range reqs {
				switch r.id {
				case "catalogue/metric/" + tc.name:
					native = r
				case "dashboard/main/panel-" + tc.panel + "/A/metric/" + tc.name:
					dashboard = r
				}
			}
			if native.id == "" || dashboard.id == "" {
				t.Fatal("missing pinned requirements")
			}
			if yes, err := got.witness(native); !yes || err != nil {
				t.Fatalf("native catalogue witness: got %v, %v", yes, err)
			}
			if yes, err := got.witness(dashboard); yes || err != nil {
				t.Fatalf("unproved dashboard projection: got %v, %v", yes, err)
			}
			without, err := observed(cat, world.TenantID, withoutMetric(frames, tc.name), nil)
			if err != nil {
				t.Fatal(err)
			}
			if yes, err := without.witness(native); yes || err != nil {
				t.Fatalf("missing instrument: got %v, %v", yes, err)
			}
			// Exercise both ratchet directions on the actual metric, while keeping
			// the dashboard pending in both arms and leaving the pinned files alone.
			for _, check := range []struct {
				obs  capture
				ids  string
				want string
			}{
				{got, `"` + native.id + `","` + dashboard.id + `"`, "covered but still listed"},
				{without, `"` + dashboard.id + `"`, "uncovered and not pending"},
			} {
				pending := fstest.MapFS{}
				for family := range familyPackages {
					pending[family+".json"] = &fstest.MapFile{Data: []byte("[]")}
				}
				pending["entra-signin.json"].Data = []byte("[" + check.ids + "]")
				problems := checkPending(pending, []requirement{native, dashboard}, check.obs.witness)
				if len(problems) != 1 || !strings.HasPrefix(problems[0].Error(), native.id+": "+check.want) {
					t.Fatalf("want only %q for %s, got %v", check.want, native.id, problems)
				}
			}

			var one otlp.MetricResource
			for _, frame := range frames {
				for _, m := range frame.Metrics {
					if m.Name == tc.name && len(m.ExpHistograms) > 0 {
						one = frame
						one.Metrics = []otlp.Metric{m}
					}
				}
			}
			if len(one.Metrics) == 0 {
				t.Fatal("no emitted exponential points")
			}
			for _, control := range []struct {
				name, want string
				mutate     func(*otlp.Metric, *otlp.ExponentialHistogramPoint)
			}{
				{"mass loss", "bucket mass", func(_ *otlp.Metric, p *otlp.ExponentialHistogramPoint) {
					p.Positive.BucketCounts = nil
				}},
				{"overflow", "bucket mass", func(_ *otlp.Metric, p *otlp.ExponentialHistogramPoint) {
					p.Count, p.ZeroCount = 1, 0
					p.Positive.BucketCounts = []uint64{^uint64(0), 2}
				}},
				{"invalid scale", "scale", func(_ *otlp.Metric, p *otlp.ExponentialHistogramPoint) { p.Scale = 21 }},
				{"nonfinite sum", "statistics", func(_ *otlp.Metric, p *otlp.ExponentialHistogramPoint) { p.Sum = math.Inf(1) }},
				{"delta", "unsupported", func(m *otlp.Metric, _ *otlp.ExponentialHistogramPoint) { m.Temporality = otlp.TemporalityDelta }},
				{"explicit impostor", "wrong histogram kind", func(m *otlp.Metric, p *otlp.ExponentialHistogramPoint) {
					m.Kind = otlp.MetricHistogram
					m.Histograms = []otlp.HistogramPoint{{Time: p.Time, Attrs: p.Attrs, Count: 1, BucketCounts: []uint64{1}}}
					m.ExpHistograms = nil
				}},
				{"foreign tenant", "declared tenant", func(_ *otlp.Metric, p *otlp.ExponentialHistogramPoint) { p.Attrs["tenant_id"] = fixtureTenant }},
				{"unrecognised instrument", "unsupported", func(m *otlp.Metric, _ *otlp.ExponentialHistogramPoint) {
					m.Name = "graph2otel.http.client.request.duration"
				}},
			} {
				t.Run(control.name, func(t *testing.T) {
					frame := one
					frame.Metrics = slices.Clone(one.Metrics)
					m := &frame.Metrics[0]
					m.ExpHistograms = slices.Clone(m.ExpHistograms)
					p := &m.ExpHistograms[0]
					p.Attrs = maps.Clone(p.Attrs)
					control.mutate(m, p)
					if _, err := observed(cat, world.TenantID, []otlp.MetricResource{frame}, nil); err == nil || !strings.Contains(err.Error(), control.want) {
						t.Fatalf("want %q diagnostic, got %v", control.want, err)
					}
				})
			}
		})
	}
}
