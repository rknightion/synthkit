// SPDX-License-Identifier: AGPL-3.0-only

package spectrumx

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestPortObservationScope(t *testing.T) {
	// An isolated port fault must not reach a sibling via the switch or fabric.
	const target = "port:train/leaf/swp1"
	f := fixture.GPUFabric{Key: "fabric:train", Name: "train", Role: "backend", Site: "lab"}
	sw := fixture.GPUDevice{Key: "switch:train/leaf", Name: "leaf", Kind: "leaf", Vendor: "NVIDIA", OSVersion: "Cumulus Linux 5.16"}
	for _, name := range []string{"swp1", "swp2"} {
		sw.Ports = append(sw.Ports, fixture.GPUDevicePortSpec{Name: name, SpeedGbps: 100})
		f.Ports = append(f.Ports, fixture.GPUFabricPort{Key: "port:train/leaf/" + name, Name: name, DeviceKey: sw.Key, SpeedGbps: 100})
	}
	f.Devices = []fixture.GPUDevice{sw}
	sel := &fixture.GPUSelection{Topology: &fixture.GPUTopology{Fabrics: []fixture.GPUFabric{f}}, FabricNames: []string{"train"}}
	c, err := New(&Config{Path: "direct"}, &fixture.Set{GPU: sel})
	if err != nil {
		t.Fatal(err)
	}
	engine := shape.New("UTC", nil)
	engine.Live = func(mode string) []shape.LiveFailure {
		if mode == "gpu_backend_congestion" {
			return []shape.LiveFailure{{Scope: target, Enabled: true, Intensity: 0.5}}
		}
		return nil
	}
	sink := otlp.NewMetrics("", "", "", true)
	sink.Capture = true
	w := &core.World{Shape: engine, OTLPMetrics: sink}
	for _, sec := range []int64{0, 10} {
		if err := c.Tick(t.Context(), time.Unix(sec, 0), w); err != nil {
			t.Fatal(err)
		}
	}
	resources := sink.Captured()
	if len(resources) != 2 {
		t.Fatalf("resources=%d, want two samples of one switch", len(resources))
	}
	seen := map[string]float64{}
	for _, m := range resources[1].Metrics {
		if m.Name != "nvswitch_interface_tc_tx_ecn_marked_tc" {
			continue
		}
		for _, p := range m.Numbers {
			if p.Attrs["tc"] != "3" || len(p.Attrs) != 2 {
				t.Fatalf("traffic class attributes %v", p.Attrs)
			}
			name, ok := p.Attrs["interface"].(string)
			if !ok {
				t.Fatalf("missing interface in %v", p.Attrs)
			}
			seen[name] = p.Value
		}
	}
	if len(seen) != 2 || seen["swp1"] != 500 || seen["swp2"] != 0 {
		t.Fatalf("port observations %v", seen)
	}
}
