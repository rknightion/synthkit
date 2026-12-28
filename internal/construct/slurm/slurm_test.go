// SPDX-License-Identifier: AGPL-3.0-only

package slurm_test

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/slurm"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/fixture"
)

func TestSlurmOnlyCountsSelectedScheduler(t *testing.T) {
	topology := &fixture.GPUTopology{Seed: "two-controllers"}
	for _, name := range []string{"first", "second"} {
		gpu := name + "-a"
		key := "gpuworkload:" + name + "/batch"
		topology.Nodes = append(topology.Nodes, &fixture.GPUNode{Pool: name, GPUs: []fixture.GPU{{Key: gpu}, {Key: name + "-b"}}})
		topology.Schedulers = append(topology.Schedulers, fixture.GPUSchedulerPlan{
			Name: name, Kind: "slurm", PoolNames: []string{name},
			Projects: []fixture.GPUProject{{Key: "project:" + name + "/test", Name: "test", GPUQuota: 1, Partition: name}},
			Workloads: []fixture.GPUWorkloadPlan{{
				Key: key, Scheduler: name, Project: "test", Cycle: 3 * time.Minute, PendingFor: time.Minute, RunningMin: time.Minute, RunningMax: time.Minute,
				Workers: []fixture.GPUWorkerPlacement{{GPUKeys: []string{gpu}}},
			}},
		})
	}
	selection, err := fixture.SelectGPUTopology(topology, nil, nil, nil, []string{"second"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := slurm.New(&slurm.Config{}, &fixture.Set{GPU: selection})
	if err != nil {
		t.Fatal(err)
	}
	metrics, logs := &coretest.MetricCapture{}, &coretest.LogCapture{}
	w := &core.World{Metrics: metrics, Logs: logs}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for n := range 6 {
		if err := c.Tick(t.Context(), start.Add(time.Duration(n)*30*time.Second), w); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"slurm_jobs", "slurm_nodes", "slurm_partition_jobs"} {
		samples := metrics.Find(name)
		if len(samples) != 6 {
			t.Fatalf("missing or duplicate %s: %+v", name, samples)
		}
		for _, s := range samples {
			if s.Value != 1 || s.Labels["instance"] != "second" || name == "slurm_partition_jobs" && s.Labels["partition"] != "second" {
				t.Fatalf("unexpected selection %+v", s)
			}
		}
	}
	var mixed float64
	for _, s := range metrics.Find("slurm_nodes_mixed") {
		mixed += s.Value
	}
	if mixed != 2 {
		t.Fatalf("want two observations of partial allocation, got %v", mixed)
	}
	if len(logs.Streams) != 1 || len(logs.Streams[0].Lines) != 1 || logs.Streams[0].Labels["instance"] != "second" {
		t.Fatalf("want one completion despite repeated observation: %+v", logs.Streams)
	}
}
