// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Exercise the shipped file. A one-shot inventory folds label values away,
// and RunOnce bypasses the interval gate, so neither proves points per minute.
func TestAIFactoryReferenceCadence(t *testing.T) {
	b, err := os.ReadFile("../../blueprints/ai-factory.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := Catalog()
	res, err := blueprint.Load(b, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
		t.Fatal(err)
	}
	if res.GPU == nil {
		t.Fatal("missing GPU estate")
	}
	gpus := 0
	hgx := map[string]bool{}
	for _, node := range res.GPU.Nodes {
		gpus += len(node.GPUs)
		if node.Node.Hostname == "hgx-node-0000" {
			for _, g := range node.GPUs {
				hgx[g.UUID] = true
			}
		}
	}
	if gpus != 88 || len(hgx) != 8 {
		t.Fatalf("got %d GPUs including %d HGX, want 88 and 8", gpus, len(hgx))
	}
	synctest.Test(t, func(t *testing.T) {
		prom := &coretest.MetricCapture{}
		native := otlp.NewMetrics("", "", "", true)
		native.Capture = true
		r := New(Sinks{Metrics: prom, OTLPMetrics: native, Logs: &coretest.LogCapture{}, Traces: &coretest.TraceCapture{}}, reg, Options{SendShards: 1, SendCapacity: 50000})
		if err := r.AddBlueprint(res); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		start := time.Now()
		go func() { done <- r.Run(ctx) }()
		time.Sleep(2*time.Minute + time.Millisecond)
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("runner exit %v", err)
		}

		// JSON sorts map keys and escapes delimiters inside label values.
		seen := map[string]time.Time{}
		points := [2]int{}
		record := func(at time.Time, name string, attrs ...any) {
			key, err := json.Marshal(attrs)
			if err != nil {
				t.Fatal(err)
			}
			id := name + string(key)
			if prev, ok := seen[id]; ok && at.Sub(prev) < time.Minute {
				t.Fatalf("series %s repeated at %v and %v", id, prev, at)
			}
			seen[id] = at
			minute := int((at.Sub(start) - time.Nanosecond) / time.Minute)
			if !at.After(start) || minute >= len(points) {
				t.Fatalf("unexpected %s timestamp %v", name, at)
			}
			points[minute]++
		}
		counts := map[string]int{}
		for _, s := range prom.All() {
			record(s.T, s.Name, s.Labels)
			counts[s.Name]++
			if s.Name == "DCGM_FI_DEV_POWER_USAGE" && (!hgx[s.Labels["UUID"]] || s.Labels["hostname"] != "hgx-node-0000") {
				t.Fatalf("unexpected DCGM device %v", s.Labels)
			}
			if s.Name == "kube_node_status_capacity" && s.Labels["resource"] == "nvidia_com_gpu" && s.Labels["node"] == "hgx-node-0000" && s.Value == 8 {
				counts["compute capacity"]++
			}
		}
		for name, want := range map[string]int{
			"compute capacity":             2,
			"gpu_operator_gpu_nodes_total": 2,
			"DCGM_FI_DEV_POWER_USAGE":      16,
			"redfish_up":                   2,
			"nmxm_gpus_count":              2,
			"pduMainActivePower":           4,
			"cduliquidflow":                2,
			"vast_cluster_online":          2,
			"runai_queue_info":             2,
			"slurm_nodes":                  2,
		} {
			if counts[name] != want {
				t.Errorf("%s emitted %d points, want %d", name, counts[name], want)
			}
		}
		promSeries := len(seen)
		switches := map[any]int{}
		for _, resource := range native.Captured() {
			switches[resource.Attrs["net.host.name"]]++
			for _, m := range resource.Metrics {
				if m.Kind != otlp.MetricGauge || len(m.Numbers) == 0 {
					t.Fatalf("unexpected native metric %s", m.Name)
				}
				for _, p := range m.Numbers {
					record(p.Time, m.Name, resource.Attrs, p.Attrs)
				}
			}
		}
		if len(switches) != 6 || len(seen) == promSeries {
			t.Fatalf("missing switch gauges %v", switches)
		}
		for sw, n := range switches {
			if n != 2 {
				t.Errorf("%v reported %d times", sw, n)
			}
		}
		t.Logf("points per minute %v, distinct series %d Prometheus + %d native OTLP, %.2f per GPU, maximum 1 DPM", points, promSeries, len(seen)-promSeries, float64(len(seen))/float64(gpus))
	})
}
