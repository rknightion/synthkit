// SPDX-License-Identifier: AGPL-3.0-only

package bcm_test

import (
	"maps"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/bcm"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/shape"
)

func TestFacilitySelection(t *testing.T) {
	var spec fixture.GPUTopologySpec
	for i, name := range []string{"east", "west"} {
		spec.Racks = append(spec.Racks, fixture.GPURackSpec{
			Name: name, Site: "lab", Shape: "pcie", Cooling: "liquid",
			Physics:         fixture.GPURackPhysicsSpec{FlowLPM: 20, SupplyTempC: 18, FluidDensityKgPerL: 1, FluidSpecificHeatJPerKgC: 4180, LiquidHeatFraction: 0.8},
			FacilityDevices: []fixture.GPUDeviceSpec{{Name: "loop-" + name, Kind: "cdu"}, {Name: "shelf-" + name, Kind: "power_shelf"}},
		})
		spec.Pools = append(spec.Pools, fixture.GPUPoolSpec{
			Name: name, HostnamePrefix: name, Shape: "pcie", GPUModel: "h100_pcie_80gb", NodeCount: 1, GPUsPerNode: 4,
			NodeIPs:    &fixture.GPUAddressBlockSpec{CIDR: "10.21.0.0/24", StartOffset: 10 + i},
			BMC:        fixture.GPUBMCTemplateSpec{ManagementIPs: &fixture.GPUAddressBlockSpec{CIDR: "10.22.0.0/24", StartOffset: 10 + i}},
			Hardware:   fixture.GPUNodeHardwareSpec{CPUs: 64, MemoryGiB: 512, Arch: "x86_64"},
			Operating:  fixture.GPUOperatingSpec{NodeBasePowerW: 300, CoolingFaultRiseC: 6},
			Placements: []fixture.GPUPoolPlacementSpec{{RackKey: "rack:lab/" + name, NodeCount: 1, SlotStart: 1, NodeHeightU: 4}},
		})
	}
	top, err := fixture.BuildGPUTopology("test", spec, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, pools := range [][]string{{"west"}, {"east", "west"}} {
		c, err := bcm.New(&bcm.Config{HeadNode: "head"}, &fixture.Set{GPU: &fixture.GPUSelection{Topology: top, PoolNames: pools}})
		if err != nil {
			t.Fatal(err)
		}
		now := time.Unix(0, 0)
		if err := c.Tick(t.Context(), now, coretest.World(nil, nil, nil)); err != nil {
			t.Fatal(err)
		}
		cap := &coretest.MetricCapture{}
		w := coretest.World(cap, nil, nil)
		w.Shape.Live = func(mode string) []shape.LiveFailure {
			if mode == "gpu_cooling_fault" || mode == "gpu_leak_detected" {
				return []shape.LiveFailure{{Enabled: true, Intensity: 1, Scope: "device:loop-east"}}
			}
			return nil
		}
		if err := c.Tick(t.Context(), now, w); err != nil {
			t.Fatal(err)
		}
		want := map[string]float64{"loop-west": 20, "shelf-west": 300, "west": 0}
		if len(pools) == 2 {
			want["loop-east"], want["shelf-east"], want["east"] = 10, 300, 1
		}
		got := map[string]float64{}
		for _, s := range cap.All() {
			switch s.Name {
			case "cduliquidflow", "rf_summary_metrics_power":
				got[s.Labels["hostname"]] = s.Value
			case "deviceswithleaks":
				got[s.Labels["name"]] = s.Value
			case "cdustatus":
				t.Fatalf("unconfirmed gauge %s", s.Name)
			}
		}
		if !maps.Equal(got, want) {
			t.Fatalf("selection %v: got %v, want %v", pools, got, want)
		}
	}
}
