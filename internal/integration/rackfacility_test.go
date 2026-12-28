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
)

func TestRackFacility(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/rackfacility.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := runner.Catalog()
	input := string(data) + `
scenarios:
  - name: facility
    effects:
      - {mode: pdu_near_limit, target: "feed:meter-a", intensity: 1}
      - {mode: gpu_cooling_fault, target: "device:loop-a", intensity: 1}
      - {mode: gpu_leak_detected, target: "rack:site-a/hgx-a", intensity: 1}
`
	res, err := blueprint.Load([]byte(input), reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"if_mib", "unknown"} {
		if _, err := blueprint.Load([]byte(strings.Replace(input, "module: infrapower_pdu", "module: "+bad, 1)), reg); err == nil || !strings.Contains(err.Error(), "unsupported facility collection") {
			t.Fatalf("accepted incompatible PDU module %q or wrong error: %v", bad, err)
		}
	}
	cap := &coretest.MetricCapture{}
	r := runner.New(runner.Sinks{Metrics: cap, Logs: &coretest.LogCapture{}}, reg, runner.Options{SendShards: 1, SendCapacity: 20000, SendBatchMax: 1000})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	}()
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}

	// Find training start so the preceding idle minute tests the change in load.
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	for i := 0; ; i++ {
		if i == 720 {
			t.Fatal("no stable active training window")
		}
		if fixture.GPUAllocationPlan(res.GPU, at.Add(-time.Minute), nil).Allocations[0].State == "idle" && fixture.GPUAllocationPlan(res.GPU, at, nil).Allocations[0].State == "held" {
			break
		}
		at = at.Add(time.Minute)
	}
	for tick, fault := range []struct{ mode, scope string }{
		{}, {}, {"gpu_cooling_fault", "device:loop-a"}, {"gpu_leak_detected", "rack:site-a/hgx-a"}, {"pdu_near_limit", "feed:meter-a"}, {},
	} {
		minute := tick - 1
		now := at.Add(time.Duration(minute) * time.Minute)
		state := control.State{VolumeMultiplier: 1}
		if fault.mode != "" {
			state.Failures = map[string]control.FailureSetting{fault.mode: {Enabled: true, Scope: fault.scope, Intensity: 1}}
		}
		r.ApplyControl(state)
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		rows := cap.All()
		read := func(name, label, id string) float64 {
			t.Helper()
			var value float64
			count := 0
			for _, s := range rows {
				if s.Name == name && s.T.Equal(now) && s.Labels[label] == id {
					value = s.Value
					count++
				}
			}
			if count != 1 || math.IsNaN(value) || math.IsInf(value, 0) {
				t.Fatalf("minute %d: %s %s=%s has %d readings, value %v", minute, name, label, id, count, value)
			}
			return value
		}
		flow, supply, clock, leak := 24., 20., 1980., 0.
		if minute == 1 {
			flow, supply, clock = 12, 29, 1500
		}
		if minute == 2 {
			leak = 1
		}
		watts := 0.
		for _, g := range res.GPU.Nodes[0].GPUs {
			if got := read("DCGM_FI_DEV_SM_CLOCK", "UUID", g.UUID); got != clock {
				t.Fatalf("minute %d: clock %g, want %g", minute, got, clock)
			}
			watts += read("DCGM_FI_DEV_POWER_USAGE", "UUID", g.UUID)
		}
		// Eight GPUs plus host base, CPU, NICs, fixed rack load and the CDU.
		wantGPU, host, wantAmps := 5600., 500.+128*2+2*10, 15.3
		if minute < 0 {
			wantGPU, host, wantAmps = 672, 500, 3.4
		}
		total := watts + host + 200 + 100
		a, b := read("pduMainActivePower", "instance", "meter-a"), read("pduMainActivePower", "instance", "meter-b")
		shelf := read("rf_summary_metrics_power", "hostname", "shelf-a")
		if watts != wantGPU || shelf != total || math.Abs(a+b-total) > 0.01 {
			t.Fatalf("minute %d: GPUs %g, feeds %g + %g, shelf %g, want %g", minute, watts, a, b, shelf, total)
		}
		amps := read("pduMainLoadAmp", "instance", "meter-a")
		if minute == 3 && (amps != 30.4 || a <= b) || minute != 3 && (a != b || amps != wantAmps) {
			t.Fatalf("minute %d: feed A %g A, watts %g / %g", minute, amps, a, b)
		}
		f := read("cduliquidflow", "hostname", "loop-a")
		in := read("cduliquidsupplytemperature", "hostname", "loop-a")
		out := read("cduliquidreturntemperature", "hostname", "loop-a")
		if f != flow || in != supply || math.Abs((out-in)*4180*f/60-total*0.8) > 1e-6 {
			t.Fatalf("minute %d: inconsistent heat balance at %g L/min, %g to %g C", minute, f, in, out)
		}
		if read("deviceswithleaks", "name", "hgx-a") != leak || read("rf_leakdetector", "hostname", "hgx-node-0000") != leak {
			t.Fatalf("minute %d: incorrect leak state", minute)
		}
	}
}
