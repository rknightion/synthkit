// SPDX-License-Identifier: AGPL-3.0-only

package inferenceserving_test

import (
	"os"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/inferenceserving"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/fixture"
	"go.yaml.in/yaml/v4"
)

func TestVLLMMinuteAccountingAndAdmission(t *testing.T) {
	data, err := os.ReadFile("../../../e2e/fixtures/vllm-hgx.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		GPU fixture.GPUTopologySpec `yaml:"gpu_compute"`
	}
	if err := yaml.Unmarshal(data, &d); err != nil {
		t.Fatal(err)
	}
	s := &d.GPU.Schedulers[0]
	s.Workloads = s.Workloads[:1]
	s.Workloads[0].Demand.RequestsPerSecondAtFullUtilization = 0.1 // 4.5 requests per held minute.
	cl := &fixture.Cluster{Name: "compute-cluster", Type: "baremetal", Seed: "sample"}
	top, err := fixture.BuildGPUTopology("sample", d.GPU, map[string]*fixture.Cluster{cl.Name: cl}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sel, err := fixture.SelectGPUTopology(top, []string{"hgx-pool-a"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fx := &fixture.Set{GPU: sel}
	cfg := &inferenceserving.Config{ServedModelName: "test-model"}
	c, err := inferenceserving.New(cfg, fx)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Unix(0, 0).UTC()
	for range 5 {
		if fixture.GPUAllocationPlan(top, at, nil).Workloads[0].Phase == "running" && fixture.GPUAllocationPlan(top, at.Add(time.Minute), nil).Workloads[0].Phase == "running" {
			break
		}
		at = at.Add(time.Minute)
	}
	for i, want := range []float64{4, 4, 9} {
		cap := &coretest.MetricCapture{}
		if err := c.Tick(t.Context(), at.Add(time.Duration(i)*30*time.Second), coretest.World(cap, nil, nil)); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"vllm:request_success_total", "vllm:time_to_first_token_seconds_count", "vllm:request_queue_time_seconds_count"} {
			if got := cap.Find(name); len(got) != 1 || got[0].Value != want {
				t.Fatalf("sample %d: got %v want %g for %s", i, got, want, name)
			}
		}
	}
	if _, err := inferenceserving.New(&inferenceserving.Config{}, fx); err == nil {
		t.Fatal("accepted unnamed model")
	}
	top.Nodes[0].Operating.Constraints.DriverVersion = "unsupported"
	if _, err := inferenceserving.New(cfg, fx); err == nil {
		t.Fatal("accepted unsupported driver")
	}
}
