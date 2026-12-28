// SPDX-License-Identifier: AGPL-3.0-only

package fixture

import (
	"os"
	"slices"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

// The reference includes both confirmed HGX links and an uncorrelated
// NVL72 domain. Compare every callback in order against single-target admission.
func TestAIFactoryFaultEvaluationOrder(t *testing.T) {
	data, err := os.ReadFile("../../blueprints/ai-factory.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var decl struct {
		GPUCompute GPUTopologySpec `yaml:"gpu_compute"`
	}
	if err := yaml.Unmarshal(data, &decl); err != nil {
		t.Fatal(err)
	}
	cluster := &Cluster{Name: "compute-user", Type: "baremetal", Seed: "ai-factory"}
	topology, err := BuildGPUTopology(cluster.Seed, decl.GPUCompute, map[string]*Cluster{cluster.Name: cluster}, nil)
	if err != nil {
		t.Fatal(err)
	}
	type call struct{ mode, key string }
	var want, got []call
	links := 0
	for _, c := range gpuContracts {
		for _, x := range topology.Targets {
			if gpuModeTarget(topology, c.Name, x) {
				want = append(want, call{c.Name, x.Key})
				if c.Name == "gpu_nvlink_error_burst" && x.Axis == AxisNVLinkPort {
					links++
				}
			}
		}
	}
	if links != 144 {
		t.Fatalf("confirmed ports = %d, want 8 GPUs × 18 links", links)
	}
	GPUFaults(topology, time.Unix(0, 0), func(_ time.Time, mode, key string) (bool, float64) {
		got = append(got, call{mode, key})
		return false, 0
	})
	if !slices.Equal(got, want) {
		t.Fatalf("fault callback sequence differs from single-target admission (%d calls, expected %d)", len(got), len(want))
	}
}
