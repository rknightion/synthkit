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
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func TestGPUOperatorBoundOperands(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/gpu-operator.yaml")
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
	// No other GPU consumer in this fixture can cover the scenario.
	without := strings.Replace(string(data), "addons: [gpu_operator]", "addons: []", 1)
	if _, err := blueprint.Load([]byte(without), reg); err == nil || !strings.Contains(err.Error(), "gpu_operand_unavailable") {
		t.Fatalf("scenario should need the selected GPU operator, got %v", err)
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
	var driver string
	for i, down := range []bool{false, true, false} {
		at := start.Add(time.Duration(i) * time.Minute)
		ctl := control.State{VolumeMultiplier: 1}
		if down {
			ctl.ActiveScenarios = []string{"gpu-operator-proof/driver-outage"}
		}
		r.ApplyControl(ctl)
		if err := r.RunOnce(context.Background(), at); err != nil {
			t.Fatal(err)
		}
		rows := func(name, key, value string) []promrw.Series {
			var result []promrw.Series
			for _, s := range capture.Find(name) {
				if s.T.Equal(at) && (key == "" || s.Labels[key] == value) {
					if s.Labels["cluster"] != "compute-cluster" || s.Labels["k8s_cluster_name"] != "compute-cluster" || s.Labels["blueprint"] != "" {
						t.Fatalf("wrong substrate labels %v", s.Labels)
					}
					result = append(result, s)
				}
			}
			return result
		}
		one := func(name, key, value string, want float64) map[string]string {
			t.Helper()
			got := rows(name, key, value)
			if len(got) != 1 || got[0].Value != want || got[0].Kind != promrw.KindGauge {
				t.Fatalf("tick %d, %s %s=%s want one gauge %g, got %v", i, name, key, value, want, got)
			}
			return got[0].Labels
		}
		ready := 1.0
		if down {
			ready = 0
		}
		one("gpu_operator_gpu_nodes_total", "", "", 1)
		one("gpu_operator_reconciliation_status", "", "", ready)
		for name, want := range map[string]float64{"kube_node_status_capacity": 8, "kube_node_status_allocatable": 8 * ready, "kube_pod_container_resource_requests": 4, "kube_pod_container_resource_limits": 4} {
			labels := one(name, "resource", "nvidia_com_gpu", want)
			if labels["unit"] != "integer" || labels["node"] != "hgx-node-0000" {
				t.Fatalf("bad resource labels %v", labels)
			}
			if strings.HasPrefix(name, "kube_pod_") {
				worker := one("kube_pod_info", "namespace", "research", 1)
				if labels["pod"] != worker["pod"] || labels["uid"] != worker["uid"] || labels["container"] != "trainer" {
					t.Fatalf("worker request mismatch %v vs %v", labels, worker)
				}
			}
		}
		pods := rows("kube_pod_info", "namespace", "gpu-operator")
		if len(pods) != 4 {
			t.Fatalf("want 4 operand pods, got %v", pods)
		}
		for _, ds := range []string{"nvidia-driver-daemonset", "nvidia-device-plugin-daemonset", "nvidia-dcgm-exporter", "gpu-feature-discovery"} {
			one("kube_daemonset_status_desired_number_scheduled", "daemonset", ds, 1)
			pod := one("kube_pod_info", "created_by_name", ds, 1)
			if pod["node"] != "hgx-node-0000" || pod["created_by_kind"] != "DaemonSet" {
				t.Fatalf("wrong placement %v", pod)
			}
			if ds == "nvidia-driver-daemonset" {
				if i > 0 && driver != pod["pod"] {
					t.Fatal("driver pod replaced during restart")
				}
				driver = pod["pod"]
				one("kube_daemonset_status_number_ready", "daemonset", ds, ready)
			}
		}
		if down {
			if labels := one("kube_pod_container_status_waiting_reason", "reason", "CrashLoopBackOff", 1); labels["pod"] != driver || labels["container"] != "nvidia-driver-ctr" {
				t.Fatalf("wrong crashed container %v", labels)
			}
		} else if len(rows("kube_pod_container_status_waiting_reason", "reason", "CrashLoopBackOff")) != 0 {
			t.Fatal("stale crash loop")
		}
	}
}

func TestGPUOperatorOptionalMetricsSink(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/gpu-operator.yaml")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	run := func(t *testing.T, sinks Sinks) {
		t.Helper()
		reg := Catalog()
		res, err := blueprint.Load(data, reg)
		if err != nil {
			t.Fatal(err)
		}
		r := New(sinks, reg, Options{})
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			r.DrainQueues(ctx)
		})
		if err := r.AddBlueprint(res); err != nil {
			t.Fatal(err)
		}
		// Isolate the Operator from the other collectors declared by the shared fixture.
		state := control.DefaultState()
		for _, decl := range res.Constructs {
			if decl.Kind != "gpu_operator" {
				state.DisabledKinds = append(state.DisabledKinds, decl.Kind)
			}
		}
		r.ApplyControl(state)
		if err := r.RunOnce(t.Context(), at); err != nil {
			t.Fatalf("run GPU Operator: %v", err)
		}
	}

	t.Run("metrics-and-logs", func(t *testing.T) {
		metrics := &coretest.MetricCapture{}
		run(t, Sinks{Metrics: metrics, Logs: &coretest.LogCapture{}})
		got := metrics.Find("gpu_operator_gpu_nodes_total")
		if len(got) != 1 || got[0].Kind != promrw.KindGauge || got[0].Value != 1 ||
			got[0].Labels["cluster"] != "compute-cluster" || !got[0].T.Equal(at) {
			t.Fatalf("GPU node count = %v, want one gauge for compute-cluster at %v with value 1", got, at)
		}
	})

	t.Run("logs-only", func(t *testing.T) {
		run(t, Sinks{Logs: &coretest.LogCapture{}})
	})
}
