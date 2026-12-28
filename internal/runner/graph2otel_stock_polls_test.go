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
			// Six hours spans the longest stock report interval. The jump
			// can cause a Teams source gap, which is still a completed run.
			start := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
			end := start.Add(6 * time.Hour)
			for _, now := range []time.Time{start, end} {
				if err := r.RunOnce(t.Context(), now); err != nil {
					t.Fatal(err)
				}
			}
			checkStockPolls(t, metrics.Captured(), end)
		})
	}
}

func checkStockPolls(t *testing.T, frames []otlp.MetricResource, end time.Time) {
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
	// Each stock declaration enables 17 Teams and M365 collectors,
	// ten Entra streams and fourteen Exchange snapshots.
	if len(registered) != 41 || registered[""] {
		t.Fatalf("unexpected stock collector roster: %v", registered)
	}
	for name := range registered {
		if states[name] == "" || states[name] == "starting" || outcomes[name] != 2 || durations[name] != 2 || finished[name] != float64(end.Unix()) {
			t.Errorf("%s: state=%q outcomes=%g duration samples=%d last timestamp=%.0f, want two completed polls through %v", name, states[name], outcomes[name], durations[name], finished[name], end)
		}
	}
}
