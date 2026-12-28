// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"context"
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func TestBCMNVLink(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/nvlink.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := runner.Catalog()
	input := string(data) + `
scenarios:
  - name: degraded
    effects:
      - {mode: gpu_nvlink_degraded, target: "domain:lab/east/default", intensity: 1}
      - {mode: gpu_nvswitch_tray_failure, target: "tray:lab/west/nvswitch/3", intensity: 1}
`
	res, err := blueprint.Load([]byte(input), reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
		t.Fatal(err)
	}
	if _, err := blueprint.Load([]byte(strings.Replace(input, "/nvswitch/3", "/compute/3", 1)), reg); err == nil || !strings.Contains(err.Error(), "no enabled compatible consumer") {
		t.Fatalf("expected switch failure on compute tray to be rejected, got %v", err)
	}

	capture := &coretest.MetricCapture{}
	r := runner.New(runner.Sinks{Metrics: capture}, reg, runner.Options{SendShards: 1})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	}()

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	check := func(faults map[string]control.FailureSetting, want map[string]float64) {
		t.Helper()
		now = now.Add(time.Minute)
		r.ApplyControl(control.State{VolumeMultiplier: 1, Failures: maps.Clone(faults)})
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		got := map[string]float64{}
		for _, s := range capture.All() {
			if !s.T.Equal(now) || !strings.HasPrefix(s.Name, "nmxm_") {
				continue
			}
			labels := map[string]string{"instance": "head-a:8081", "job": "external-bcmexporter", "base_type": "Partition", "name": "base"}
			key := s.Name
			if p := s.Labels["parameter"]; p != "" {
				labels["parameter"] = p
				key += "/" + p
			}
			if _, dup := got[key]; dup || !maps.Equal(labels, s.Labels) || s.Kind != promrw.KindGauge {
				t.Fatalf("duplicate or unexpected sample %+v", s)
			}
			got[key] = s.Value
		}
		if !maps.Equal(got, want) {
			t.Fatalf("faults %v got %v, want %v", faults, got, want)
		}
	}
	healthy := map[string]float64{
		"nmxm_chassis_count": 2, "nmxm_compute_nodes_count": 36, "nmxm_gpus_count": 144, "nmxm_switch_nodes_count": 18,
		"nmxm_domain_health_count/healthy": 2, "nmxm_domain_health_count/degraded": 0,
		"nmxm_domain_health_count/unknown": 0, "nmxm_domain_health_count/unhealthy": 0,
		"nmxm_compute_health_count/healthy": 36, "nmxm_compute_health_count/degraded": 0,
		"nmxm_compute_health_count/unknown": 0, "nmxm_compute_health_count/unhealthy": 0,
		"nmxm_gpu_health_count/healthy": 144, "nmxm_gpu_health_count/degraded": 0,
		"nmxm_gpu_health_count/degraded_bw": 0, "nmxm_gpu_health_count/unknown": 0, "nmxm_gpu_health_count/nonvlink": 0,
		"nmxm_switch_health_count/healthy": 36, "nmxm_switch_health_count/unhealthy": 0,
		"nmxm_switch_health_count/unknown": 0, "nmxm_switch_health_count/missing_nvlink": 0,
	}
	check(nil, healthy)
	down := maps.Clone(healthy)
	down["nmxm_compute_health_count/healthy"], down["nmxm_compute_health_count/unhealthy"] = 35, 1
	check(map[string]control.FailureSetting{"bcm_node_down": {Enabled: true, Scope: "node:compute-0000", Intensity: 1}}, down)
	degraded := maps.Clone(healthy)
	degraded["nmxm_domain_health_count/healthy"], degraded["nmxm_domain_health_count/degraded"] = 1, 1
	degraded["nmxm_gpu_health_count/healthy"], degraded["nmxm_gpu_health_count/degraded"] = 72, 72
	faults := map[string]control.FailureSetting{"gpu_nvlink_degraded": {Enabled: true, Scope: "domain:lab/east/default", Intensity: 1}}
	check(faults, degraded)
	tray := maps.Clone(degraded)
	tray["nmxm_gpu_health_count/degraded"], tray["nmxm_gpu_health_count/degraded_bw"] = 0, 72
	tray["nmxm_switch_health_count/healthy"], tray["nmxm_switch_health_count/unhealthy"] = 34, 2
	faults["gpu_nvswitch_tray_failure"] = control.FailureSetting{Enabled: true, Scope: "tray:lab/east/nvswitch/3", Intensity: 1}
	check(faults, tray)
	faults["gpu_nvswitch_tray_failure"] = control.FailureSetting{Enabled: true, Scope: "tray:lab/west/nvswitch/3", Intensity: 1}
	both := maps.Clone(tray)
	both["nmxm_domain_health_count/healthy"], both["nmxm_domain_health_count/degraded"] = 0, 2
	both["nmxm_gpu_health_count/healthy"], both["nmxm_gpu_health_count/degraded"] = 0, 72
	check(faults, both)
	delete(faults, "gpu_nvlink_degraded")
	check(faults, tray)
	check(map[string]control.FailureSetting{"bcm_certificate_expired": {Enabled: true, Scope: "rack:lab/east", Intensity: 1}}, nil)
	check(nil, healthy)
}
