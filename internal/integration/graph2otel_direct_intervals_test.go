// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/graph2otel"
	entradirectory "github.com/rknightion/synthkit/internal/construct/graph2otel/entra-directory"
	m365audit "github.com/rknightion/synthkit/internal/construct/graph2otel/m365-audit"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestGraph2otelDirectEntraDirectoryIntervals(t *testing.T) {
	cfg := entradirectory.Config{Enabled: true}
	family, err := cfg.BuildWithApplications(nil)
	if err != nil {
		t.Fatal(err)
	}
	// Effective defaults in the pinned collector registry, in seconds.
	want := map[string]float64{
		"entra.deleted_items": 1800, "entra.devices": 900, "entra.directory_counts": 300,
		"entra.domains": 900, "entra.groups": 300, "entra.licensing": 900,
		"entra.mfa_registration": 3600, "entra.organization": 900, "entra.privileged_groups": 300,
		"entra.signin_activity": 3600, "entra.syncerrors": 21600, "entra.users": 900,
	}
	start := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	tick := directIntervalTicks(t, family, 25)
	t.Run("due-with-empty-recycle-bin", func(t *testing.T) {
		out := tick(t, start, want)
		if !out.hasMetric("entra.directory.objects.total") || out.hasMetric("entra.deleted_items.count") || slices.Contains(out.events, "entra.deleted_item") {
			t.Error("expected a directory snapshot with an empty recycle bin")
		}
	})
	t.Run("not-due", func(t *testing.T) {
		at := start.Add(time.Minute)
		out := tick(t, at, want)
		// The periodic reader still observes the directory census between
		// Graph polls. Nothing new has appeared in the recycle bin.
		if !out.hasMetric("entra.directory.objects.total") || out.hasMetric("entra.deleted_items.count") || len(out.events) != 0 {
			t.Errorf("expected standing census and no source events, got %d instruments and %d logs", len(out.metrics), len(out.events))
		}
		for _, m := range out.metrics {
			if m.Kind != otlp.MetricGauge || len(m.Numbers) == 0 {
				t.Errorf("unexpected non-poll instrument %s", m.Name)
			}
			for _, p := range m.Numbers {
				if !p.Time.Equal(at) {
					t.Errorf("stale observation for %s at %v", m.Name, p.Time)
				}
			}
		}
	})
	t.Run("ordinary-Build", func(t *testing.T) {
		projection, err := cfg.Build()
		if err != nil {
			t.Fatal(err)
		}
		out := directIntervalTicks(t, projection, 25)(t, start, want)
		if !out.hasMetric("entra.organization.info") || !slices.Contains(out.events, "entra.user_registration") {
			t.Error("ordinary Build omitted the directory snapshot")
		}
	})
	t.Run("disabled", func(t *testing.T) {
		disabled, err := (entradirectory.Config{}).BuildWithApplications(nil)
		if err != nil {
			t.Fatal(err)
		}
		checkIntervalOnly(t, disabled, start, 25, nil)
	})
}

func TestGraph2otelDirectM365AuditIntervals(t *testing.T) {
	start := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		transport common.Transport
		collector string
		seconds   float64
	}{
		{"default-query", "", "m365.unified_audit", 1800},
		{"activity", common.TransportO365Activity, "m365.activity", 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			build := func(t *testing.T) common.Family {
				t.Helper()
				family, err := m365audit.NewProjection(tc.transport)
				if err != nil {
					t.Fatal(err)
				}
				return family
			}
			want := map[string]float64{tc.collector: tc.seconds}
			tick := directIntervalTicks(t, build(t), 400)
			t.Run("due", func(t *testing.T) {
				out := tick(t, start, want)
				if !slices.Contains(out.events, "m365.audit") {
					t.Error("expected a business-hours audit batch")
				}
			})
			t.Run("not-due", func(t *testing.T) {
				out := tick(t, start.Add(time.Minute), want)
				if len(out.events) != 0 {
					t.Errorf("non-due tick emitted %d audit events", len(out.events))
				}
			})
			t.Run("empty-tenant", func(t *testing.T) {
				checkIntervalOnly(t, build(t), start, 0, want)
			})
		})
	}
	t.Run("ordinary-Build", func(t *testing.T) {
		family, err := (m365audit.Config{Enabled: true}).Build()
		if err != nil {
			t.Fatal(err)
		}
		out := directIntervalTicks(t, family, 400)(t, start, map[string]float64{"m365.unified_audit": 1800})
		if !slices.Contains(out.events, "m365.audit") {
			t.Fatal("enabled audit query did not emit business-hours events")
		}
	})
	t.Run("disabled", func(t *testing.T) {
		disabled, err := (m365audit.Config{}).Build()
		if err != nil {
			t.Fatal(err)
		}
		checkIntervalOnly(t, disabled, start, 400, nil)
	})
}

func checkIntervalOnly(t *testing.T, family common.Family, at time.Time, users int, want map[string]float64) {
	t.Helper()
	out := directIntervalTicks(t, family, users)(t, at, want)
	wantInstruments := 0
	if len(want) != 0 {
		wantInstruments = 1
	}
	if len(out.events) != 0 || len(out.metrics) != wantInstruments {
		t.Errorf("got %d instruments and %d logs, want %d instruments and no logs", len(out.metrics), len(out.events), wantInstruments)
	}
}

// Use the real tenant exporter and only the writers the composed family declares.
// The collectors' metadata alone cannot make the instrument reach the writer.
func directIntervalTicks(t *testing.T, family common.Family, users int) func(*testing.T, time.Time, map[string]float64) *directIntervalOutput {
	t.Helper()
	world, err := common.NewWorld("direct-interval-proof", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	exporter, err := graph2otel.BuildWithWorld(world, []common.Family{family}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	eng := shape.New("UTC", nil)
	return func(t *testing.T, at time.Time, want map[string]float64) *directIntervalOutput {
		t.Helper()
		out := &directIntervalOutput{}
		lanes := &core.World{Shape: eng}
		if slices.Contains(exporter.Signals(), core.OTLPMetrics) {
			lanes.OTLPMetrics = out
		}
		if slices.Contains(exporter.Signals(), core.OTLPLogs) {
			lanes.OTLPLogs = directIntervalLogs{out}
		}
		if err := exporter.Tick(t.Context(), at, lanes); err != nil {
			t.Fatal(err)
		}
		out.checkIntervals(t, world.TenantID, at, want)
		return out
	}
}

type directIntervalOutput struct {
	metrics []otlp.Metric
	events  []string
}

func (out *directIntervalOutput) Write(_ context.Context, resources []otlp.MetricResource) error {
	for _, r := range resources {
		out.metrics = append(out.metrics, r.Metrics...)
	}
	return nil
}

func (out *directIntervalOutput) hasMetric(name string) bool {
	return slices.ContainsFunc(out.metrics, func(m otlp.Metric) bool { return m.Name == name })
}

type directIntervalLogs struct{ out *directIntervalOutput }

func (out directIntervalLogs) Write(_ context.Context, resources []otlp.LogResource) error {
	for _, r := range resources {
		for _, log := range r.Records {
			out.out.events = append(out.out.events, log.EventName)
		}
	}
	return nil
}

func (out *directIntervalOutput) checkIntervals(t *testing.T, tenant string, at time.Time, want map[string]float64) {
	t.Helper()
	const name = "graph2otel.collector.expected_interval"
	instruments := 0
	got := make(map[string]float64)
	for _, m := range out.metrics {
		if m.Name != name {
			if strings.HasPrefix(m.Name, "graph2otel.collection.") || strings.HasPrefix(m.Name, "io.m7kni.exporter.collector.") || m.Name == "graph2otel.collector.watermark_timestamp" || m.Name == "graph2otel.collector.availability" {
				t.Errorf("direct interval composition claimed collector health: %s", m.Name)
			}
			continue
		}
		instruments++
		if m.Kind != otlp.MetricGauge || m.Unit != "s" {
			t.Errorf("%s has kind %v and unit %q, want gauge in seconds", name, m.Kind, m.Unit)
		}
		for _, point := range m.Numbers {
			collector, ok := point.Attrs["io.m7kni.exporter.collector.name"].(string)
			if _, duplicate := got[collector]; duplicate {
				t.Errorf("duplicate interval point for %s", collector)
			}
			if !ok || len(point.Attrs) != 2 || point.Attrs["tenant_id"] != tenant || !point.Time.Equal(at) {
				t.Errorf("invalid interval attributes or time: %+v", point)
			}
			got[collector] = point.Value
		}
	}
	if instruments > 1 || (len(want) == 0 && instruments != 0) || !maps.Equal(got, want) {
		t.Errorf("%s: got %v from %d instruments, want %v", name, got, instruments, want)
	}
}
