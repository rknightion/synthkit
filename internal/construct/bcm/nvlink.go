// SPDX-License-Identifier: AGPL-3.0-only

package bcm

import (
	"maps"
	"time"

	"github.com/rknightion/synthkit/internal/sink/promrw"
)

// CMDaemon aggregates the NetQ KPIs across the BCM base partition. The
// fixture's NVLink partitions are fault scopes, never exporter labels.
func (e *exporter) nvlink(now time.Time, target map[string]string, active func(string, string) bool, downNodes map[string]int) []promrw.Series {
	var degraded, nodes, down, gpus, impaired, reduced, trays, switches, failed int
	for _, r := range e.racks {
		d, ok := e.domains[r.DomainKey]
		if !ok {
			continue
		}
		var failedTrays int
		nodes += len(r.ComputeTrayKeys)
		trays += len(r.SwitchTrayKeys)
		for _, key := range r.SwitchTrayKeys {
			if active("gpu_nvswitch_tray_failure", key) {
				failedTrays++
			}
		}
		down += downNodes[d.RackKey]
		gpus += len(d.GPUKeys)
		switches += len(d.SwitchKeys)
		// BCM 11 Mission Control §7.2.2 specifies two chips per tray.
		failed += 2 * failedTrays
		domainFault := active("gpu_nvlink_degraded", d.Key)
		affected := 0
		for _, p := range d.Partitions {
			if domainFault || active("gpu_nvlink_degraded", p.Key) {
				affected += len(p.GPUKeys)
			}
		}
		if failedTrays > 0 || affected > 0 {
			degraded++
		}
		// Count each GPU once. A tray outage reduces bandwidth across
		// the whole domain, including any already degraded partition.
		if failedTrays > 0 {
			reduced += len(d.GPUKeys)
		} else {
			impaired += affected
		}
	}

	var rows []promrw.Series
	add := func(name, parameter string, value int) {
		l := maps.Clone(target)
		l["base_type"], l["name"] = "Partition", "base"
		if parameter != "" {
			l["parameter"] = parameter
		}
		rows = append(rows, promrw.Series{Name: name, Labels: l, T: now, Value: float64(value)})
	}
	add("nmxm_chassis_count", "", len(e.domains))
	add("nmxm_compute_nodes_count", "", nodes)
	add("nmxm_gpus_count", "", gpus)
	add("nmxm_switch_nodes_count", "", trays)
	add("nmxm_domain_health_count", "healthy", len(e.domains)-degraded)
	add("nmxm_domain_health_count", "degraded", degraded)
	add("nmxm_domain_health_count", "unhealthy", 0)
	add("nmxm_domain_health_count", "unknown", 0)
	add("nmxm_compute_health_count", "healthy", nodes-down)
	add("nmxm_compute_health_count", "unhealthy", down)
	add("nmxm_compute_health_count", "degraded", 0)
	add("nmxm_compute_health_count", "unknown", 0)
	add("nmxm_gpu_health_count", "healthy", gpus-impaired-reduced)
	add("nmxm_gpu_health_count", "degraded", impaired)
	add("nmxm_gpu_health_count", "degraded_bw", reduced)
	add("nmxm_gpu_health_count", "nonvlink", 0)
	add("nmxm_gpu_health_count", "unknown", 0)
	add("nmxm_switch_health_count", "healthy", switches-failed)
	add("nmxm_switch_health_count", "unhealthy", failed)
	add("nmxm_switch_health_count", "missing_nvlink", 0)
	add("nmxm_switch_health_count", "unknown", 0)
	return rows
}
