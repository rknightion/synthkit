// SPDX-License-Identifier: AGPL-3.0-only

package snmpexporter_test

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/snmpexporter"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func TestSNMPFailureAndRecovery(t *testing.T) {
	reg := snmpexporter.Registration()
	poller, err := reg.Build(&snmpexporter.Config{Devices: []snmpexporter.Device{
		{ID: "leaf", Modules: []string{"if_mib"}},
		{ID: "peer", Modules: []string{"if_mib"}},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	eng := shape.New("UTC", []string{"snmp_unreachable@12:01/1m@leaf", "snmp_v3_auth_failure@12:02/1m@leaf", "snmp_slow_walk@12:03/1m@leaf"})
	tick := func(minute int) map[string]float64 {
		t.Helper()
		cap := &coretest.MetricCapture{}
		w := coretest.World(cap, nil, nil)
		w.Shape = eng
		if err := poller.Tick(t.Context(), time.Date(2026, 1, 2, 12, minute, 0, 0, time.UTC), w); err != nil {
			t.Fatal(err)
		}
		values := map[string]float64{}
		var peer bool
		for _, s := range cap.All() {
			if s.Labels["instance"] == "peer" {
				if s.Name == "up" && s.Value == 1 {
					peer = true
				}
				continue
			}
			if s.Name == "ifHCInOctets" && s.Kind != promrw.KindCounter {
				t.Fatal("octets must be cumulative")
			}
			values[s.Name] = s.Value
		}
		if !peer {
			t.Fatal("healthy peer lost")
		}
		return values
	}
	first := tick(0)
	timeout, auth := tick(1), tick(2)
	for _, failed := range []map[string]float64{timeout, auth} {
		up, ok := failed["up"]
		if !ok || up != 0 || len(failed) != 2 || failed["scrape_duration_seconds"] <= 0 {
			t.Fatalf("failed scrape returned stale or missing samples: %v", failed)
		}
	}
	if timeout["scrape_duration_seconds"] <= auth["scrape_duration_seconds"] {
		t.Fatal("timeout should take longer than authentication rejection")
	}
	slow := tick(3)
	if first["ifHCInOctets"] <= 0 || slow["ifHCInOctets"] <= first["ifHCInOctets"]*2 || slow["up"] != 1 {
		t.Fatalf("counter continuity lost: %v -> %v", first, slow)
	}
	walk, total := slow["snmp_scrape_walk_duration_seconds"], slow["snmp_scrape_duration_seconds"]
	if !(walk > first["snmp_scrape_walk_duration_seconds"]*5 && total > walk && slow["scrape_duration_seconds"] > total) {
		t.Fatalf("invalid slow scrape: %v", slow)
	}
}
