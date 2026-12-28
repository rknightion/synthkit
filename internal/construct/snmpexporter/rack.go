// SPDX-License-Identifier: AGPL-3.0-only

package snmpexporter

import (
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/fixture"
)

func rackMeters(s *fixture.GPUSelection) ([]Device, error) {
	var meters []Device
	first := map[string]int{}
	for _, d := range s.FacilityDevices() {
		c := d.Collection
		if c == nil {
			continue
		}
		if d.Kind != "pdu" || c.Protocol != "snmp" || c.Module != "infrapower_pdu" || c.ModbusUnit != nil {
			return nil, fmt.Errorf("snmp_exporter: unsupported facility collection on %q", d.Key)
		}
		m := Device{ID: d.Name, Location: d.RackKey, Modules: []string{c.Module}, rack: d.RackKey}
		if i, ok := first[d.RackKey]; ok {
			if meters[i].peer != "" {
				return nil, fmt.Errorf("snmp_exporter: at most two metered feeds per rack")
			}
			m.peer, meters[i].peer = meters[i].ID, m.ID
		} else {
			first[d.RackKey] = len(meters)
		}
		meters = append(meters, m)
	}
	if len(meters) == 0 {
		return nil, fmt.Errorf("snmp_exporter: select a complete rack with an infrapower_pdu collection")
	}
	return meters, nil
}

// Load transfer preserves total watts even if the other feed cannot be polled.
// Both feeds under the same incident retain an even split.
func (t *target) feedPower(now time.Time, eval fixture.GPUFailureEval, total float64) float64 {
	if t.peer == "" {
		return total
	}
	level := func(id string) float64 {
		if eval != nil {
			if on, i := eval(now, nearLimit, "feed:"+id); on {
				return min(1, max(0, i))
			}
		}
		return 0
	}
	half := total / 2
	// Target 95% of a synthetic 32 A feed, bounded by available load.
	shift := max(0, min(total, 230*0.95*32*0.95)-half)
	return half + shift*(level(t.ID)-level(t.peer))
}
