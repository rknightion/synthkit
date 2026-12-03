// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"fmt"
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const graph2otelDecl = `name: graph-smoke
environments:
  - name: prod
integrations:
  graph2otel:
`

func TestGraph2otelDefaultAndSelectedCollectors(t *testing.T) {
	selected, err := os.ReadFile("../../e2e/fixtures/graph2otel-foundation.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		yaml []byte
		want map[string]float64
	}{
		{"default", []byte(graph2otelDecl + "    {}\n"), nil},
		{"selected", selected, map[string]float64{"teams.call_records": 300, "teams.network_topology": 3600}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := Catalog()
			resolved, err := blueprint.Load(tc.yaml, reg)
			if err != nil {
				t.Fatal(err)
			}
			metrics := otlp.NewMetrics("", "", "", true)
			metrics.Capture = true
			logs := otlp.NewLogs("", "", "", true)
			logs.Capture = true
			r := New(Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				r.DrainQueues(ctx)
			})
			if err := r.AddBlueprint(resolved); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)
			if err := r.RunOnce(context.Background(), now); err != nil {
				t.Fatal(err)
			}
			if resources := logs.Captured(); len(resources) != 0 {
				t.Fatalf("registration stubs claimed log events: %v", resources)
			}
			got := map[string]float64{}
			var sawTotal bool
			for _, res := range metrics.Captured() {
				if !maps.Equal(res.Attrs, map[string]any{"service.name": "graph2otel"}) || res.Scope.Name != "github.com/rknightion/graph2otel" {
					t.Fatalf("unexpected resource or scope: %+v", res)
				}
				for _, m := range res.Metrics {
					if m.Name == "graph2otel.series.total" {
						if sawTotal || m.Kind != otlp.MetricGauge || m.Unit != "{series}" || len(m.Numbers) != 1 || len(m.Numbers[0].Attrs) != 0 || m.Numbers[0].Value != float64(len(tc.want)) {
							t.Fatalf("incorrect or tenant-scoped process total: %+v", m)
						}
						sawTotal = true
						continue
					}
					if m.Name != "graph2otel.collector.expected_interval" || m.Kind != otlp.MetricGauge || m.Unit != "s" {
						t.Fatalf("unexpected foundation metric: %+v", m)
					}
					for _, p := range m.Numbers {
						collector, _ := p.Attrs["collector"].(string)
						if _, duplicate := got[collector]; duplicate || !p.Time.Equal(now) || !maps.Equal(p.Attrs, map[string]any{"collector": collector, "tenant_id": "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"}) {
							t.Fatalf("duplicate or incorrectly stamped collector point: %+v", p)
						}
						got[collector] = p.Value
					}
				}
			}
			if !maps.Equal(got, tc.want) {
				t.Fatalf("collector intervals = %v, want %v", got, tc.want)
			}
			if sawTotal != (tc.want != nil) {
				t.Fatalf("process total emitted = %v, expected only for the selected fixture", sawTotal)
			}
		})
	}
}

func TestGraph2otelEffectiveTenantClaims(t *testing.T) {
	reg := Catalog()
	const given = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	cfg := "    teams_calls: {enabled: true}\n"
	generated := loadGraph2otelCase(t, reg, "first", "", cfg)
	captured := captureGraph2otelSet(t, reg, generated)
	var generatedID string
	for _, res := range captured {
		for _, metric := range res.Metrics {
			if metric.Name == "graph2otel.collector.expected_interval" && len(metric.Numbers) == 1 {
				generatedID, _ = metric.Numbers[0].Attrs["tenant_id"].(string)
			}
		}
	}
	if generatedID == "" || generatedID == given {
		t.Fatalf("expected a distinct generated tenant ID from the real runner, got %q", generatedID)
	}
	for _, tc := range []struct {
		name     string
		first    *blueprint.Resolved
		secondID string
		conflict bool
	}{
		{"explicit-explicit", loadGraph2otelCase(t, reg, "first", given, cfg), strings.ToUpper(given), true},
		{"generated-explicit", generated, strings.ToUpper(generatedID), true},
		{"distinct", generated, given, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := loadGraph2otelCase(t, reg, "second", tc.secondID, cfg)
			err := blueprint.ValidateSet([]*blueprint.Resolved{tc.first, other})
			if tc.conflict {
				if err == nil || !strings.Contains(err.Error(), `graph2otel tenant "`+strings.ToLower(tc.secondID)+`"`) {
					t.Fatalf("expected effective tenant collision, got %v", err)
				}
			} else if err != nil {
				t.Fatalf("distinct tenants failed set validation: %v", err)
			}
		})
	}
}

func TestGraph2otelProcessWriterClaims(t *testing.T) {
	reg := Catalog()
	const firstID = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	const secondID = "bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb"
	const process = "    selfobs_exporter: {enabled: true}\n"
	const collector = "    teams_calls: {enabled: true}\n"
	first := loadGraph2otelCase(t, reg, "first", firstID, process+collector)
	second := loadGraph2otelCase(t, reg, "second", secondID, process)
	if err := blueprint.ValidateSet([]*blueprint.Resolved{first, second}); err == nil {
		var points []otlp.NumberPoint
		for _, res := range captureGraph2otelSet(t, reg, first, second) {
			for _, m := range res.Metrics {
				if m.Name == "graph2otel.series.total" {
					points = append(points, m.Numbers...)
				}
			}
		}
		t.Errorf("expected duplicate process writers to fail set validation; runner emitted process points %+v", points)
	} else if !strings.Contains(err.Error(), "graph2otel process writer") {
		t.Fatalf("expected process writer collision, got %v", err)
	}

	// The writer counts its own buffered series, not every tenant's export.
	// Two Teams-only tenants can coexist with it and with one another.
	second = loadGraph2otelCase(t, reg, "second", secondID, collector+"    selfobs_exporter: {enabled: false}\n")
	third := loadGraph2otelCase(t, reg, "third", "", collector)
	set := []*blueprint.Resolved{first, second, third}
	if err := blueprint.ValidateSet(set); err != nil {
		t.Fatalf("one process writer with distinct Teams tenants was rejected: %v", err)
	}
	processPoints := 0
	tenants := map[string]bool{}
	for _, res := range captureGraph2otelSet(t, reg, set...) {
		if !maps.Equal(res.Attrs, map[string]any{"service.name": "graph2otel"}) {
			t.Fatalf("unexpected process or tenant resource identity: %v", res.Attrs)
		}
		for _, m := range res.Metrics {
			switch m.Name {
			case "graph2otel.series.total":
				if len(m.Numbers) != 1 || m.Numbers[0].Value != 1 || len(m.Numbers[0].Attrs) != 0 {
					t.Fatalf("unexpected series.total points: %+v", m.Numbers)
				}
				processPoints++
			case "graph2otel.collector.expected_interval":
				for _, p := range m.Numbers {
					id, _ := p.Attrs["tenant_id"].(string)
					if id == "" || tenants[id] {
						t.Fatalf("absent or duplicate tenant on collector point: %+v", p)
					}
					tenants[id] = true
				}
			}
		}
	}
	if processPoints != 1 || len(tenants) != 3 || !tenants[firstID] || !tenants[secondID] {
		t.Fatalf("got %d process points and tenants %v, want one process point and three tenants", processPoints, tenants)
	}
}

func loadGraph2otelCase(t *testing.T, reg *core.Registry, name, id, cfg string) *blueprint.Resolved {
	t.Helper()
	decl := strings.Replace(graph2otelDecl, "name: graph-smoke", "name: "+name, 1)
	if id != "" {
		decl += fmt.Sprintf("    tenant: {id: %s}\n", id)
	}
	res, err := blueprint.Load([]byte(decl+cfg), reg)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func captureGraph2otelSet(t *testing.T, reg *core.Registry, set ...*blueprint.Resolved) []otlp.MetricResource {
	t.Helper()
	metrics := otlp.NewMetrics("", "", "", true)
	metrics.Capture = true
	r := New(Sinks{OTLPMetrics: metrics}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	for _, res := range set {
		if err := r.AddBlueprint(res); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.RunOnce(context.Background(), time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	return metrics.Captured()
}

func TestGraph2otelStrictLoading(t *testing.T) {
	reg := Catalog()
	if _, err := blueprint.Load([]byte(graph2otelDecl+"    teams_calls: {enabled: false}\n"), reg); err != nil {
		t.Fatalf("registered disabled family could not be loaded: %v", err)
	}
	for _, tc := range []struct{ config, field string }{
		{"    unknown_family: {enabled: true}\n", "unknown_family"},
		{"    teams_calls: {enabled: false, data_rate: 5}\n", "data_rate"},
		{"    tenant: {unknown_name: test}\n", "unknown_name"},
		{"    teams_calls: true\n", "cannot unmarshal !!bool"},
	} {
		_, err := blueprint.Load([]byte(graph2otelDecl+tc.config), reg)
		if err == nil || !strings.Contains(err.Error(), tc.field) {
			t.Errorf("invalid declaration for %s yielded %v", tc.field, err)
		}
	}
}
