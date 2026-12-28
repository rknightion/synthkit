// SPDX-License-Identifier: AGPL-3.0-only

package runner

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
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func TestBCMScrape(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/bcm.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := Catalog()
	scenario := "scenarios:\n  - name: leak\n    effects: [{mode: gpu_leak_detected, target: \"rack:lab/wet\", intensity: 1}]\n"
	input := string(data) + scenario
	resolved, err := blueprint.Load([]byte(input), reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{resolved}); err != nil {
		t.Fatal(err)
	}
	if _, err := blueprint.Load([]byte(strings.Replace(input, "rack:lab/wet\", intensity", "rack:lab/dry\", intensity", 1)), reg); err == nil || !strings.Contains(err.Error(), "no enabled compatible consumer") {
		t.Fatalf("expected incompatible air rack target, got %v", err)
	}
	capture := &coretest.MetricCapture{}
	r := New(Sinks{Metrics: capture}, reg, Options{SendShards: 1})
	if err := r.AddBlueprint(resolved); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	}()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	frame := func(mode, scope string) map[string]float64 {
		t.Helper()
		now = now.Add(time.Minute)
		st := control.State{VolumeMultiplier: 1}
		if mode != "" {
			st.Failures = map[string]control.FailureSetting{mode: {Enabled: true, Scope: scope, Intensity: 1}}
		}
		r.ApplyControl(st)
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		if len(capture.Find("memoryfree")) != 0 || len(capture.Find("memorytotal")) != 0 {
			t.Fatal("BCM memory gauge lacks a sourced wire unit")
		}
		got := map[string]float64{}
		for _, s := range capture.All() {
			if !s.T.Equal(now) {
				continue
			}
			id := s.Labels["hostname"]
			labels := map[string]string{"instance": "head-a:8081", "job": "external-bcmexporter"}
			switch s.Name {
			case "up":
			case "deviceswithleaks":
				labels["base_type"], labels["name"] = "Rack", "wet"
			default:
				labels["hostname"] = id
				if s.Name == "alertlevel" {
					labels["parameter"] = "count"
				}
				if s.Name == "rf_leakdetector" {
					labels["base_type"], labels["category"], labels["type"] = "Device", "default", "PhysicalNode"
					labels["parameter"] = "Chassis_0_LeakDetector_1_ColdPlate"
				}
			}
			key := s.Name + "/" + id
			if _, dup := got[key]; dup || !maps.Equal(labels, s.Labels) || s.Kind != promrw.KindGauge {
				t.Fatalf("duplicate or unexpected sample %+v", s)
			}
			got[key] = s.Value
		}
		return got
	}
	baseline := map[string]float64{
		"up/": 1, "deviceswithleaks/": 0,
		"rf_leakdetector/worker-0001": 0, "rf_leakdetector/worker-0002": 0,
	}
	for _, host := range []string{"worker-0000", "worker-0001", "worker-0002"} {
		baseline["devicestatus/"+host] = 0
		baseline["alertlevel/"+host] = 0
		baseline["loadone/"+host] = 0.04
		baseline["blockedprocesses/"+host] = 0
	}
	check := func(mode, scope string, want map[string]float64) {
		t.Helper()
		if got := frame(mode, scope); !maps.Equal(got, want) {
			t.Fatalf("mode %q got %v, want %v", mode, got, want)
		}
	}
	check("", "", baseline)
	down := maps.Clone(baseline)
	down["devicestatus/worker-0000"] = 1
	down["alertlevel/worker-0000"] = 1
	delete(down, "loadone/worker-0000")
	delete(down, "blockedprocesses/worker-0000")
	check("bcm_node_down", "node:worker-0000", down)
	check("gpu_node_drain", "rack:lab/dry", down)
	cooling := maps.Clone(baseline)
	cooling["alertlevel/worker-0001"] = 1
	cooling["alertlevel/worker-0002"] = 1
	check("gpu_cooling_fault", "rack:lab/wet", cooling)
	leak := maps.Clone(cooling)
	leak["deviceswithleaks/"] = 2
	leak["rf_leakdetector/worker-0001"] = 1
	leak["rf_leakdetector/worker-0002"] = 1
	check("gpu_leak_detected", "rack:lab/wet", leak)
	check("bcm_certificate_expired", "rack:lab/wet", map[string]float64{"up/": 0})
	check("", "", baseline)
}
