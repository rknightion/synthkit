// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestGraph2otelStockCompletedPolls(t *testing.T) {
	for _, name := range []string{"graph2otel-small-tenant", "graph2otel-midsize", "graph2otel-global-enterprise"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile("../../blueprints/" + name + ".yaml")
			if err != nil {
				t.Fatal(err)
			}
			reg := Catalog()
			bp, err := blueprint.Load(data, reg)
			if err != nil {
				t.Fatal(err)
			}
			metrics := otlp.NewMetrics("", "", "", true)
			metrics.Capture = true
			r := New(Sinks{OTLPMetrics: metrics}, reg, Options{SendShards: 1})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				r.DrainQueues(ctx)
			})
			if err := r.AddBlueprint(bp); err != nil {
				t.Fatal(err)
			}
			// Coalesce missed intervals. The one-minute refresh cannot
			// complete a poll. Daily Intune reports first recur at 24h.
			start := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
			end := start.Add(24 * time.Hour)
			for _, now := range []time.Time{start, start.Add(time.Minute), start.Add(6 * time.Hour), end} {
				if err := r.RunOnce(t.Context(), now); err != nil {
					t.Fatal(err)
				}
				checkStockPolls(t, metrics.Captured(), start, now)
			}
		})
	}
}

func checkStockPolls(t *testing.T, frames []otlp.MetricResource, start, end time.Time) {
	t.Helper()
	const collector = "io.m7kni.exporter.collector.name"
	registered := map[string]bool{}
	states := map[string]string{}
	outcomes := map[string]float64{}
	durations := map[string]uint64{}
	finished := map[string]float64{}
	for _, frame := range frames {
		for _, m := range frame.Metrics {
			if m.Name == "io.m7kni.exporter.collector.duration" {
				for _, h := range m.Histograms {
					if h.Time.Equal(end) {
						durations[h.Attrs[collector].(string)] += h.Count
					}
				}
			}
			for _, p := range m.Numbers {
				if !p.Time.Equal(end) {
					continue
				}
				name, _ := p.Attrs[collector].(string)
				switch m.Name {
				case "graph2otel.collector.expected_interval":
					registered[name] = true
				case "graph2otel.collector.availability":
					states[name], _ = p.Attrs["state"].(string)
				case "graph2otel.collection.outcomes":
					outcomes[name] += p.Value
				case "graph2otel.collection.last_timestamp":
					finished[name] = p.Value
				}
			}
		}
	}
	// The three stock declarations enable the same 177 source collectors.
	if len(registered) != 177 || registered[""] {
		t.Fatalf("unexpected stock collector roster: %v", registered)
	}
	for name := range registered {
		runs, last := 1, start
		switch name {
		case "intune.cloud_pki", "intune.hardware_inventory", "intune.gpo_analytics":
			// The 12h and 24h snapshots are still cached at the six-hour tick.
		default:
			if end.Sub(start) >= 6*time.Hour {
				runs++
				last = start.Add(6 * time.Hour)
			}
		}
		if end.Sub(start) >= 24*time.Hour {
			runs++
			last = end
		}
		if states[name] == "" || states[name] == "starting" || outcomes[name] != float64(runs) || durations[name] != uint64(runs) || finished[name] != float64(last.Unix()) {
			t.Errorf("%s: state=%q outcomes=%g duration samples=%d last timestamp=%.0f, want %d completed polls through %v", name, states[name], outcomes[name], durations[name], finished[name], runs, last)
		}
	}
}

func TestGraph2otelJointStockPolls(t *testing.T) {
	reg := Catalog()
	var set []*blueprint.Resolved
	for _, name := range []string{"graph2otel-small-tenant", "graph2otel-midsize", "graph2otel-global-enterprise"} {
		data, err := os.ReadFile("../../blueprints/" + name + ".yaml")
		if err != nil {
			t.Fatal(err)
		}
		bp, err := blueprint.Load(data, reg)
		if err != nil {
			t.Fatal(err)
		}
		set = append(set, bp)
	}
	if err := blueprint.ValidateSet(set); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)
	tenants := map[string]bool{}
	writers := 0
	for _, res := range captureGraph2otelSet(t, reg, set...) {
		var tenant string
		for _, m := range res.Metrics {
			if m.Name == "graph2otel.build_info" {
				writers++
			}
			if m.Name != "graph2otel.collector.availability" {
				continue
			}
			for _, p := range m.Numbers {
				id, _ := p.Attrs["tenant_id"].(string)
				if id == "" || (tenant != "" && id != tenant) {
					t.Fatalf("mixed tenant collector resource: %v", p)
				}
				tenant = id
			}
		}
		if tenant == "" || tenants[tenant] {
			t.Fatal("missing or duplicate stock tenant")
		}
		tenants[tenant] = true
		checkStockPolls(t, []otlp.MetricResource{res}, at, at)
	}
	if len(tenants) != 3 || writers != 1 {
		t.Fatalf("got %d tenants and %d process writers", len(tenants), writers)
	}
}
