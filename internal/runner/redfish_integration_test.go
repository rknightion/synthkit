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

func redfishFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../e2e/fixtures/redfish-hgx.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRedfishProfileAdmission(t *testing.T) {
	b := string(redfishFixture(t))
	reg := Catalog()
	for _, tc := range []struct{ from, to string }{
		{"profile: idrac", "profile: ilo"},
		{"server_model: PowerEdge XE9680", "server_model: ''"},
		{"gpu_pools: [hgx-pool-a]", "gpu_fabrics: [frontend-a]"},
		{"driver_version: 595.91.07", "driver_version: unknown"},
	} {
		if _, err := blueprint.Load([]byte(strings.Replace(b, tc.from, tc.to, 1)), reg); err == nil {
			t.Errorf("accepted unsupported declaration %q", tc.to)
		}
	}
}

func TestRedfishNodeFaultsAndPower(t *testing.T) {
	reg := Catalog()
	res, err := blueprint.Load(redfishFixture(t), reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
		t.Fatal(err)
	}
	node := res.GPU.Nodes[0]
	metrics, logs := &coretest.MetricCapture{}, &coretest.LogCapture{}
	r := New(Sinks{Metrics: metrics, Logs: logs}, reg, Options{SendShards: 1, SendCapacity: 20000, SendBatchMax: 1000})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	start := dcgmHeldTime(t, res.GPU)
	for i, tc := range []struct{ mode, component, event string }{
		{},
		{"redfish_psu_failure", "powersupply", "PSU0003"},
		{"redfish_psu_failure", "powersupply", ""},
		{"redfish_fan_failure", "fan", ""},
		{"redfish_drive_fault", "disk", "PDR1001"},
		{"redfish_unreachable", "", ""},
		{},
		{"redfish_drive_fault", "disk", "PDR1001"},
	} {
		at := start.Add(time.Duration(i) * time.Minute)
		st := control.State{VolumeMultiplier: 1}
		if tc.mode != "" {
			st.Failures = map[string]control.FailureSetting{tc.mode: {Enabled: true, Intensity: 1, Scope: node.Key}}
		}
		r.ApplyControl(st)
		if err := r.RunOnce(context.Background(), at); err != nil {
			t.Fatal(err)
		}
		var events []string
		for _, s := range logs.Streams {
			if s.Labels["source_type"] != "idrac" {
				continue
			}
			for _, line := range s.Lines {
				if !line.T.Equal(at) {
					continue
				}
				if s.Labels["device"] != node.BMC.Name || s.Labels["site"] != node.Site {
					t.Fatalf("unjoined syslog %v", s.Labels)
				}
				events = append(events, line.Body)
			}
		}
		if tc.event == "" && len(events) != 0 || tc.event != "" && (len(events) != 1 || !strings.HasPrefix(events[0], "Severity: Critical, Category: System Health, MessageID: "+tc.event+", Message: ")) {
			t.Fatalf("tick %d want event %q, got %v", i, tc.event, events)
		}
		var gpuWatts float64
		gpus := map[string]bool{}
		frame := map[string]promrw.Series{}
		for _, s := range metrics.All() {
			if !s.T.Equal(at) {
				continue
			}
			if s.Name == "DCGM_FI_DEV_POWER_USAGE" && s.Labels["hostname"] == node.Node.Hostname {
				gpuWatts += s.Value
				gpus[s.Labels["UUID"]] = true
			}
			if !strings.HasPrefix(s.Name, "redfish_") {
				continue
			}
			if s.Labels["host"] != node.BMC.Name || s.Kind != promrw.KindGauge {
				t.Fatalf("bad BMC sample %+v", s)
			}
			if s.Name == "redfish_up" || s.Name == "redfish_response_duration_seconds" {
				if len(s.Labels) != 1 {
					t.Fatalf("poll labels %v", s.Labels)
				}
			} else if s.Labels["server_serial"] != node.Serial || s.Labels["server_model"] != "PowerEdge XE9680" {
				t.Fatalf("wrong server %v", s.Labels)
			}
			key := s.Name + s.Labels["device_type"]
			if _, dup := frame[key]; dup {
				t.Fatalf("duplicate %s", key)
			}
			frame[key] = s
		}
		if tc.mode == "redfish_unreachable" {
			if len(frame) != 2 || frame["redfish_up"].Name == "" || frame["redfish_up"].Value != 0 || frame["redfish_response_duration_seconds"].Value <= 0 {
				t.Fatalf("failed poll leaked data or lacked failure evidence: %v", frame)
			}
			continue
		}
		power := frame["redfish_power"]
		if len(gpus) != 8 || !(gpuWatts > 0 && power.Value >= gpuWatts) || power.Labels["type"] != "PowerConsumedWatts" {
			t.Fatalf("tick %d chassis %g W for %d GPUs drawing %g W", i, power.Value, len(gpus), gpuWatts)
		}
		if frame["redfish_up"].Value != 1 || frame["redfish_temperature"].Value != 25 || frame["redfish_firmware"].Labels["version"] != "7.00.00.00" {
			t.Fatalf("missing poll, thermal or firmware data: %v", frame)
		}
		want := map[string]float64{"system": 0, "chassis": 0, "powersupply": 0, "fan": 0, "disk": 0}
		if tc.component != "" {
			want["system"], want[tc.component] = 1, 1
			if tc.component != "disk" {
				want["chassis"] = 1
			}
		}
		got := map[string]float64{}
		for _, s := range frame {
			if s.Name == "redfish_health" {
				got[s.Labels["device_type"]] = s.Value
			}
		}
		if !maps.Equal(got, want) {
			t.Fatalf("tick %d health %v, want %v", i, got, want)
		}
	}
}
