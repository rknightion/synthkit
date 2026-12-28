// SPDX-License-Identifier: AGPL-3.0-only

package fixture

import "time"

// FacilityDevices returns rack equipment only where all nodes are selected.
// A partial rack cannot provide an isolated whole-rack power or heat reading.
func (s *GPUSelection) FacilityDevices() []GPUDevice {
	selected := map[string]bool{}
	for _, n := range s.Nodes() {
		selected[n.Key] = true
	}
	partial := map[string]bool{}
	for _, n := range s.Topology.Nodes {
		if !selected[n.Key] {
			partial[n.RackKey] = true
		}
	}
	var devices []GPUDevice
	for _, r := range s.Racks() {
		if partial[r.Key] {
			continue
		}
		for _, key := range r.FacilityDeviceKeys {
			if d, ok := gpuDevice(s.Topology, key); ok {
				devices = append(devices, d)
			}
		}
	}
	return devices
}

// RackReadings uses the same allocation and faults as the GPU exporters.
// Callers index readings only by their selected facility devices.
func (t *GPUTopology) RackReadings(now time.Time, eval GPUFailureEval) (map[string]GPURackOperatingPoint, error) {
	points, err := GPUOperatingPoints(t, GPUAllocationPlan(t, now, eval))
	if err != nil {
		return nil, err
	}
	out := make(map[string]GPURackOperatingPoint, len(points.Racks))
	for _, p := range points.Racks {
		out[p.RackKey] = p
	}
	return out, nil
}
