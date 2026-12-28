// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core/coretest"
)

func TestVASTStorage(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/vast.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := Catalog()
	res, err := blueprint.Load(data, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
		t.Fatal(err)
	}
	for _, change := range [][2]string{
		{"4.4", "4.5"},
		{"/tenant-01/view-01", "/data/private"},
		{"kind: cnode", "kind: storage_endpoint"},
		{"[storage-a, storage-b]", "[storage-b]"},
		{"gpu_storage_clusters:", "gpu_fabrics: [frontend-a]\n    gpu_storage_clusters:"},
	} {
		candidate := strings.Replace(string(data), change[0], change[1], 1)
		if _, err := blueprint.Load([]byte(candidate), reg); err == nil {
			t.Errorf("admitted unsupported storage configuration %q", change[1])
		}
	}
	capture := &coretest.MetricCapture{}
	r := New(Sinks{Metrics: capture}, reg, Options{SendShards: 1, SendCapacity: 1000, SendBatchMax: 500})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	// Observe each fault alone so a copy-pasted mode or an unscoped effect fails.
	modes := []string{"", "vast_dnode_failure", "gpu_storage_latency", "vast_capacity_near_full", "vast_quota_limit", ""}
	sums := map[string]float64{}
	for i, mode := range modes {
		at := time.Unix(int64(i)*60, 0)
		settings := control.State{VolumeMultiplier: 1}
		if mode != "" {
			settings.Failures = map[string]control.FailureSetting{mode: {Enabled: true, Intensity: 1, Scope: "storage:storage-a"}}
		}
		r.ApplyControl(settings)
		if err := r.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		for _, cluster := range []string{"storage-a", "storage-b"} {
			value := func(name, selector string) float64 {
				t.Helper()
				for _, s := range capture.Find("vast_" + name) {
					if s.T.Equal(at) && s.Labels["cluster"] == cluster && (selector == "" || s.Labels["hostname"] == selector || s.Labels["proto_name"] == selector) {
						if _, ok := s.Labels["blueprint"]; ok {
							t.Fatalf("substrate leaked selector: %v", s)
						}
						return s.Value
					}
				}
				t.Fatalf("missing %s for %s %s at tick %d", name, cluster, selector, i)
				return 0
			}
			failed, fill, usage, ok, latency := 0.0, .60, .50, 1.0, 200.0
			node := "dnode-c"
			if cluster == "storage-a" {
				node = "dnode-a"
				switch mode {
				case "vast_dnode_failure":
					failed = 1
				case "vast_capacity_near_full":
					fill = .98
				case "vast_quota_limit":
					usage = 1
					ok = 0
				case "gpu_storage_latency":
					latency = 2000
				}
				if value("dnode_active", "dnode-b") != 1 {
					t.Fatal("second DNode lost")
				}
			}
			if value("dnode_failed", node) != failed || value("dnode_active", node) != 1-failed || value("dnode_inactive", node) != 0 {
				t.Fatalf("DNode state for %s during %q", cluster, mode)
			}
			if value("cluster_physical_space_in_use", "")/value("cluster_physical_space", "") != fill || value("cluster_logical_space_in_use", "")/value("cluster_logical_space", "") != fill {
				t.Fatalf("unexpected capacity for %s during %q", cluster, mode)
			}
			if value("quota_ok", "") != ok || value("quota_used_capacity", "") != usage*value("quota_hard_limit", "") || value("view_logical_capacity", "") != value("quota_used_capacity", "") {
				t.Fatalf("unexpected quota for %s during %q", cluster, mode)
			}
			sums[cluster] += latency * 48000
			if value("cluster_metrics_ProtoMetrics_read_latency_sum", "NFSCommon") != sums[cluster] || value("cluster_metrics_ProtoMetrics_read_latency_count", "NFSCommon") != float64(i+1)*48000 || value("view_metrics_ViewMetrics_read_md_latency_sum", "") != sums[cluster]/20 {
				t.Fatalf("unexpected latency for %s during %q", cluster, mode)
			}
		}
	}
}
