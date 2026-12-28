// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"context"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func TestVLLMScheduledReplicas(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/vllm-hgx.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := runner.Catalog()
	res, err := blueprint.Load(data, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
		t.Fatal(err)
	}
	capture := &coretest.MetricCapture{}
	r := runner.New(runner.Sinks{Metrics: capture, Logs: &coretest.LogCapture{}}, reg, runner.Options{SendShards: 1, SendCapacity: 20000, SendBatchMax: 1000})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	// Skip the two pending/completed minutes in each replica's daily schedule.
	start := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	held := 0
	for i := range 30 {
		a := fixture.GPUAllocationPlan(res.GPU, start.Add(time.Duration(i)*time.Minute), nil)
		if len(a.Workloads) == 2 && a.Workloads[0].Phase == "running" && a.Workloads[1].Phase == "running" {
			held++
		} else {
			held = 0
		}
		if held == 5 {
			start = start.Add(time.Duration(i-4) * time.Minute)
			break
		}
	}
	if held != 5 {
		t.Fatal("no five consecutive minutes with both replicas allocated")
	}
	pods := res.GPU.Schedulers[0].Workloads
	a, b := pods[0].Workers[0].Pod.Pod, pods[1].Workers[0].Pod.Pod
	frame := func(minute int, st control.State) map[string]map[string]float64 {
		t.Helper()
		at := start.Add(time.Duration(minute) * time.Minute)
		st.VolumeMultiplier = 1
		r.ApplyControl(st)
		if err := r.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		out := map[string]map[string]float64{}
		for _, s := range capture.All() {
			if !s.T.Equal(at) {
				continue
			}
			pod := s.Labels["pod"]
			if strings.HasPrefix(s.Name, "vllm:") {
				if (pod != a && pod != b) || s.Labels["model_name"] != "sample-chat" || s.Labels["engine"] != "0" || s.Labels["namespace"] != "serving" || s.Labels["container"] != "vllm" || s.Labels["blueprint"] != "" || s.Labels["gpu"] != "" {
					t.Fatalf("wrong inference identity %v", s.Labels)
				}
				if s.Name == "vllm:request_success_total" && (s.Labels["finished_reason"] != "stop" || s.Kind != promrw.KindCounter) {
					t.Fatalf("wrong success counter: %+v", s)
				}
			} else if (s.Name != "DCGM_FI_DEV_GPU_UTIL" && s.Name != "DCGM_FI_DEV_FB_USED") || pod == "" {
				continue
			} else if s.Labels["namespace"] != "serving" || s.Labels["container"] != "vllm" || (pod == a && s.Labels["gpu"] != "0") || (pod == b && s.Labels["gpu"] != "1") {
				t.Fatalf("wrong DCGM allocation: %v", s.Labels)
			}
			if out[pod] == nil {
				out[pod] = map[string]float64{}
			}
			out[pod][s.Name+s.Labels["le"]] = s.Value
		}
		return out
	}
	const requests = "vllm:request_success_total"
	const cache = "vllm:kv_cache_usage_perc"
	const queue = "vllm:request_queue_time_seconds"
	const first = "vllm:time_to_first_token_seconds"
	const waiting = "vllm:num_requests_waiting"
	base := frame(0, control.State{})
	for _, pod := range []string{a, b} {
		m := base[pod]
		if m["DCGM_FI_DEV_GPU_UTIL"] != 75 || math.Abs(m["DCGM_FI_DEV_FB_USED"]-81081*0.75) > 0.01 || m[requests] != 180 || m["vllm:generation_tokens_total"] != 11520 || m[cache] <= 0 || m[cache] >= 1 || m[queue+"_bucket0.3"] != 180 || m[first+"_bucket0.1"] != 180 {
			t.Fatalf("unexpected baseline for %s: %v", pod, m)
		}
	}
	full := frame(1, control.State{ActiveScenarios: []string{"vllm-hgx-proof/cache-full"}})
	if full[a][cache] != 1 || full[a][waiting] <= 0 || full[b][cache] != base[b][cache] || full[b][waiting] != 0 {
		t.Fatalf("pressure isolation: %v", full)
	}
	for _, h := range []string{queue, first} {
		if full[a][h+"_count"] != 360 || full[a][h+"_bucket+Inf"] != 360 || full[a][h+"_sum"]-base[a][h+"_sum"] <= 180 || full[b][h+"_sum"] >= 36 {
			t.Fatalf("latency did not rise only on first replica: %v", full)
		}
	}
	lost := frame(2, control.State{ActiveScenarios: []string{"vllm-hgx-proof/replica-loss"}})
	if lost[a] != nil || lost[b][requests] != 540 {
		t.Fatalf("unexpected series during GPU loss: %v", lost)
	}
	back := frame(3, control.State{})
	if back[a][cache] != base[a][cache] || back[a][waiting] != 0 || back[a][requests] != 540 || back[a][queue+"_count"] != 540 || back[a][queue+"_bucket0.3"] != 360 || back[b][requests] != 720 {
		t.Fatalf("unexpected recovery: %v", back)
	}
	slow := frame(4, control.State{Failures: map[string]control.FailureSetting{"gpu_storage_latency": {Enabled: true, Intensity: 1, Scope: "storage:storage-a"}}})
	for _, pod := range []string{a, b} {
		if slow[pod]["DCGM_FI_DEV_GPU_UTIL"] != 37.5 || slow[pod][requests]-back[pod][requests] != 90 {
			t.Fatalf("DCGM and request throughput diverged: %v", slow)
		}
	}
}
