// SPDX-License-Identifier: AGPL-3.0-only

package bcm_test

import (
	"fmt"
	"maps"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/bcm"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/shape"
)

func TestBCMNVLinkSplitPool(t *testing.T) {
	// A partition can be smaller than a pool. Neither boundary changes
	// the number of physical GPUs in a complete rack.
	partitions := []fixture.NVLinkPartitionSpec{{Name: "small"}, {Name: "rest"}}
	var pools []fixture.GPUPoolSpec
	for i, name := range []string{"one", "two"} {
		pools = append(pools, fixture.GPUPoolSpec{
			Name: name, HostnamePrefix: name, Shape: "nvl72", GPUModel: "gb200_186gb", NodeCount: 9, GPUsPerNode: 4,
			NodeIPs:    &fixture.GPUAddressBlockSpec{CIDR: "10.21.0.0/24", StartOffset: 10 + i*10},
			BMC:        fixture.GPUBMCTemplateSpec{ManagementIPs: &fixture.GPUAddressBlockSpec{CIDR: "10.22.0.0/24", StartOffset: 10 + i*10}},
			Hardware:   fixture.GPUNodeHardwareSpec{CPUs: 144, MemoryGiB: 960, Arch: "arm64"},
			Operating:  fixture.GPUOperatingSpec{NodeBasePowerW: 250},
			Placements: []fixture.GPUPoolPlacementSpec{{RackKey: "rack:lab/east", NodeCount: 9, SlotStart: 9 * i}},
		})
		for n := range 9 {
			for slot := range 4 {
				p := &partitions[1]
				if i == 0 && n == 0 {
					p = &partitions[0]
				}
				p.GPUs = append(p.GPUs, fmt.Sprintf("gpu:%s-%04d/%d", name, n, slot))
			}
		}
	}
	top, err := fixture.BuildGPUTopology("test", fixture.GPUTopologySpec{
		Racks: []fixture.GPURackSpec{{Name: "east", Site: "lab", Shape: "nvl72", Cooling: "air", NVLink: &fixture.NVLinkSpec{Partitions: partitions}}},
		Pools: pools,
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	const target = "partition:lab/east/default/small"
	for _, full := range []bool{false, true} {
		sel := &fixture.GPUSelection{Topology: top, PoolNames: []string{"one"}}
		if full {
			sel.PoolNames = append(sel.PoolNames, "two")
		}
		if sel.CoversTarget("bcm", "gpu_nvlink_degraded", target) != full || sel.CoversTarget("bcm", "gpu_nvswitch_tray_failure", "tray:lab/east/nvswitch/2") != full {
			t.Fatalf("incorrect coverage for selection %v", sel.PoolNames)
		}
		testForwardWriters(t, sel, full)
		c, err := bcm.New(&bcm.Config{HeadNode: "head"}, &fixture.Set{GPU: sel})
		if err != nil {
			t.Fatal(err)
		}
		capture := &coretest.MetricCapture{}
		w := coretest.World(capture, nil, nil)
		w.Shape.Live = func(mode string) []shape.LiveFailure {
			if mode == "gpu_nvlink_degraded" {
				return []shape.LiveFailure{{Enabled: true, Intensity: 1, Scope: target}}
			}
			return nil
		}
		if err := c.Tick(t.Context(), time.Unix(0, 0), w); err != nil {
			t.Fatal(err)
		}
		got := map[string]float64{}
		for _, row := range capture.Find("nmxm_gpu_health_count") {
			got[row.Labels["parameter"]] = row.Value
		}
		var want map[string]float64
		if full {
			want = map[string]float64{"healthy": 68, "degraded": 4, "degraded_bw": 0, "unknown": 0, "nonvlink": 0}
		}
		if !maps.Equal(got, want) || len(capture.Find("devicestatus")) != 9*len(sel.PoolNames) {
			t.Fatalf("selection %v got health %v, want %v and node readings for each selected tray", sel.PoolNames, got, want)
		}
	}
}

func testForwardWriters(t *testing.T, sel *fixture.GPUSelection, full bool) {
	t.Helper()
	for _, enabled := range []bool{false, true} {
		cfg := &bcm.Config{HeadNode: "head"}
		if enabled {
			cfg.ForwardAlerts = true
		}
		c, err := bcm.New(cfg, &fixture.Set{GPU: sel})
		if err != nil {
			t.Fatal(err)
		}
		logs := &coretest.LogCapture{}
		w := coretest.World(nil, logs, nil)
		w.Shape.Live = func(mode string) []shape.LiveFailure {
			if mode == "gpu_nvlink_degraded" {
				return []shape.LiveFailure{{Enabled: true, Intensity: 1, Scope: "domain:lab/east/default"}}
			}
			if mode == "gpu_leak_detected" {
				return []shape.LiveFailure{{Enabled: true, Intensity: 1, Scope: "rack:lab/east"}}
			}
			return nil
		}
		if err := c.Tick(t.Context(), time.Unix(0, 0), w); err != nil {
			t.Fatal(err)
		}
		want := 0
		if enabled && full {
			want = 1
		}
		if len(logs.Streams) != want || (want == 1 && logs.Streams[0].Labels["job"] != "port_metrics_deviation") {
			t.Fatalf("air rack enabled=%v full=%v got %+v", enabled, full, logs.Streams)
		}
		metrics := &coretest.MetricCapture{}
		w.Metrics, w.Logs = metrics, nil
		if err := c.Tick(t.Context(), time.Unix(60, 0), w); err != nil {
			t.Fatal(err)
		}
		if len(metrics.Find("up")) != 1 {
			t.Fatal("missing logs writer suppressed scrape")
		}
	}
}
