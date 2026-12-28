// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"maps"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func TestRunAIAllocation(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/runai-hgx.yaml")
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
	capture := &coretest.MetricCapture{}
	r := New(Sinks{Metrics: capture, Logs: &coretest.LogCapture{}}, reg, Options{SendShards: 1, SendCapacity: 20000, SendBatchMax: 1000})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	start := dcgmHeldTime(t, res.GPU)
	var id string
	for i, tc := range []struct {
		mode, target                 string
		quota, held, wait, available int
	}{
		{"", "", 8, 8, 120, 8},
		{"gpu_quota_exhaustion", "project:scheduler-a/research", 0, 0, 180, 8},
		{"gpu_quota_exhaustion", "project:scheduler-a/research", 0, 0, 240, 8},
		{"", "", 8, 8, 240, 8},
		{"gpu_preemption_storm", "gpuworkload:scheduler-a/training-a", 8, 0, 300, 8},
		{"", "", 8, 8, 300, 8},
		{"gpu_fallen_off_bus", "gpu:hgx-node-0000/0", 8, 0, 360, 7},
		{"", "", 8, 8, 360, 8},
	} {
		state := control.State{VolumeMultiplier: 1}
		if tc.mode != "" {
			state.Failures = map[string]control.FailureSetting{tc.mode: {Enabled: true, Intensity: 1, Scope: tc.target}}
		}
		r.ApplyControl(state)
		at := start.Add(time.Duration(i) * time.Minute)
		if err := r.RunOnce(context.Background(), at); err != nil {
			t.Fatal(err)
		}
		frame := map[string][]promrw.Series{}
		for _, s := range capture.All() {
			if !s.T.Equal(at) {
				continue
			}
			if strings.HasPrefix(s.Name, "runai_") && (s.Kind != promrw.KindGauge || s.Labels["clusterId"] != "compute-cluster" || s.Labels["blueprint"] != "") {
				t.Fatalf("invalid gauge %+v", s)
			}
			frame[s.Name] = append(frame[s.Name], s)
		}
		one := func(name string, value int) map[string]string {
			t.Helper()
			rows := frame["runai_"+name]
			if len(rows) != 1 || rows[0].Value != float64(value) {
				t.Fatalf("tick %d %s want %d got %v", i, name, value, rows)
			}
			return rows[0].Labels
		}
		queue := one("queue_info", 1)
		if !maps.Equal(queue, map[string]string{"clusterId": "compute-cluster", "cpu_quota": "128", "memory_quota": "1024Gi", "gpu_guaranteed_quota": strconv.Itoa(tc.quota), "department": "science", "queue_name": "research", "nodepool": "hgx-pool-a"}) {
			t.Fatalf("tick %d queue %v", i, queue)
		}
		if one("project_guaranteed_gpus", tc.quota)["project"] != "research" || one("allocated_gpu_count_per_project", tc.held)["project"] != "research" {
			t.Fatal("wrong project")
		}
		req := one("requested_gpus_per_workload", 8)
		if i == 0 {
			id = req["workload_id"]
		}
		wait := one("wait_time_seconds_per_workload", tc.wait)
		if id == "" || req["workload_id"] != id || req["workload_type"] != "training" || req["project"] != "research" || req["workload_name"] != "training-a" || wait["workload_id"] != id || wait["workload_name"] != "training-a" {
			t.Fatalf("wrong workload identity %v %v", req, wait)
		}
		devices := frame["DCGM_FI_DEV_GPU_UTIL"]
		flags := frame["runai_allocated_gpu_count_per_gpu"]
		utilization := frame["runai_gpu_utilization_per_pod_per_gpu"]
		if len(devices) != tc.available || len(flags) != 8 || len(utilization) != tc.held {
			t.Fatalf("tick %d got %d devices, %d flags, %d pod GPUs", i, len(devices), len(flags), len(utilization))
		}
		indices := map[int]bool{}
		for _, flag := range flags {
			index, err := strconv.Atoi(flag.Labels["gpu"])
			if err != nil || index < 0 || index >= 8 || indices[index] {
				t.Fatalf("tick %d duplicate or invalid GPU index %v", i, flag.Labels)
			}
			indices[index] = true
			if flag.Value != float64(tc.held/8) || flag.Labels["node"] != "hgx-node-0000" {
				t.Fatalf("tick %d ownership %+v", i, flag)
			}
		}
		if tc.held == 0 {
			if len(frame["runai_allocated_gpu_count_per_pod"]) != 0 {
				t.Fatalf("tick %d retained pod", i)
			}
			for _, s := range devices {
				if s.Labels["pod"] != "" || s.Value != 0 || (tc.available == 7 && s.Labels["gpu"] == "0") {
					t.Fatalf("tick %d wrong release %+v", i, s)
				}
			}
			continue
		}
		pod := one("allocated_gpu_count_per_pod", 8)
		if !strings.HasPrefix(pod["pod_name"], "scheduler-a-training-a-worker-a-") || pod["pod_namespace"] != "research" || pod["node"] != "hgx-node-0000" || pod["pod_uuid"] == "" {
			t.Fatalf("pod labels %v", pod)
		}
		if i == 0 {
			found := false
			for _, s := range frame["kube_pod_info"] {
				if s.Labels["pod"] == pod["pod_name"] && s.Labels["uid"] == pod["pod_uuid"] {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing KSM pod UID %v", pod)
			}
		}
		seen := map[string]bool{}
		for _, s := range devices {
			g := s.Labels["gpu"]
			if seen[g] || s.Value != 100 || s.Labels["hostname"] != pod["node"] || s.Labels["pod"] != pod["pod_name"] || s.Labels["namespace"] != pod["pod_namespace"] {
				t.Fatalf("tick %d unexpected DCGM %+v", i, s)
			}
			seen[g] = true
			want := maps.Clone(pod)
			want["gpu"] = g
			matched := false
			for _, u := range utilization {
				if maps.Equal(want, u.Labels) && u.Value == s.Value {
					matched = true
				}
			}
			if !matched {
				t.Fatalf("tick %d missing matching utilisation %v", i, want)
			}
		}
	}
}

func TestRunAIRejectsIncompleteQueues(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/runai-hgx.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := Catalog()
	res, err := blueprint.Load([]byte(strings.Replace(string(data), "department: science", "department: ''", 1)), reg)
	if err != nil {
		t.Fatal(err)
	}
	for _, ci := range res.Constructs {
		if ci.Kind == "runai" {
			cr, _ := reg.Construct(ci.Kind)
			if _, err := cr.Build(ci.Config, ci.Fixtures); err == nil || !strings.Contains(err.Error(), "requires department") {
				t.Fatalf("missing department: %v", err)
			}
			return
		}
	}
	t.Fatal("missing runai")
}
