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
)

func TestSNMPTopologyAndModules(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/snmp-exporter.yaml")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, []byte(`
incidents:
  - {kind: snmp_v3_auth_failure, target: leaf-01, at: "12:01", for: 1m}
`)...)
	reg := Catalog()
	resolved, err := blueprint.Load(data, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{resolved}); err != nil {
		t.Fatal(err)
	}
	other, err := blueprint.LoadNamespaced(data, "other", reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{resolved, other}); err == nil || !strings.Contains(err.Error(), "SNMP target") {
		t.Fatalf("expected SNMP target collision, got %v", err)
	}
	for _, replacement := range []string{"[unknown]", "[]", "[if_mib, if_mib]"} {
		if _, err := blueprint.Load([]byte(strings.Replace(string(data), "[if_mib]", replacement, 1)), reg); err == nil {
			t.Fatalf("accepted %s", replacement)
		}
	}
	cap := &coretest.MetricCapture{}
	r := New(Sinks{Metrics: cap, Logs: &coretest.LogCapture{}}, reg, Options{SendShards: 1, SendCapacity: 2000, SendBatchMax: 1000})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	if err := r.AddBlueprint(resolved); err != nil {
		t.Fatal(err)
	}
	r.ApplyControl(control.State{VolumeMultiplier: 1})
	at := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	if err := r.RunOnce(t.Context(), at); err != nil {
		t.Fatal(err)
	}
	info := cap.Find("network_topology_device_info")
	if len(info) != 1 || info[0].Labels["device_id"] != "leaf-01" || info[0].Labels["instance"] != "discovery:9100" {
		t.Fatalf("bad topology identity: %v", info)
	}
	// Each expected scrape row is consumed exactly once, including both modules
	// on a single target and the two distinct interfaces on the topology device.
	want := map[string][]map[string]string{}
	add := func(labels map[string]string, names ...string) {
		for _, name := range names {
			want[name] = append(want[name], labels)
		}
	}
	for id, modules := range map[string][]string{"leaf-01": {"if_mib"}, "pdu-01": {"infrapower_pdu"}, "pdu-02": {"if_mib", "infrapower_pdu"}} {
		add(map[string]string{"job": "snmp", "instance": id}, "up", "scrape_duration_seconds")
		for _, module := range modules {
			add(map[string]string{"job": "snmp", "instance": id, "module": module}, "snmp_scrape_duration_seconds", "snmp_scrape_walk_duration_seconds", "snmp_scrape_packets_sent", "snmp_scrape_packets_retried", "snmp_scrape_pdus_returned")
		}
	}
	for id, location := range map[string]string{"pdu-01": "rack-01", "pdu-02": "rack-02"} {
		add(map[string]string{"job": "snmp", "instance": id, "pduIndex": "1", "pduName": id, "pduLocation": location}, "pduMainLoadVoltage", "pduMainLoadAmp", "pduMainActivePower")
	}
	for _, port := range [][3]string{{"leaf-01", "1", "eth0"}, {"leaf-01", "2", "eth1"}, {"pdu-02", "1", "eth0"}} {
		add(map[string]string{"job": "snmp", "instance": port[0], "ifIndex": port[1], "ifName": port[2], "ifDescr": port[2], "ifAlias": "uplink-" + port[1]}, "ifOperStatus", "ifHCInOctets", "ifHCOutOctets", "ifInErrors", "ifOutErrors")
	}
	for _, s := range cap.All() {
		if s.Labels["job"] != "snmp" {
			continue
		}
		rows := want[s.Name]
		matched := false
		for i, l := range rows {
			if maps.Equal(l, s.Labels) {
				want[s.Name] = append(rows[:i], rows[i+1:]...)
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("unexpected or duplicate SNMP row %s %v", s.Name, s.Labels)
		}
		if s.Name == "pduMainActivePower" && (s.Value < 1400 || s.Value > 2000) {
			t.Errorf("expected watts, got %v", s.Value)
		}
	}
	for name, rows := range want {
		if len(rows) > 0 {
			t.Errorf("missing %s %v", name, rows)
		}
	}
	failedAt := at.Add(time.Minute)
	if err := r.RunOnce(t.Context(), failedAt); err != nil {
		t.Fatal(err)
	}
	up := map[string]float64{}
	for _, s := range cap.Find("up") {
		if s.T.Equal(failedAt) && s.Labels["job"] == "snmp" {
			up[s.Labels["instance"]] = s.Value
		}
	}
	if !maps.Equal(up, map[string]float64{"leaf-01": 0, "pdu-01": 1, "pdu-02": 1}) {
		t.Fatalf("scoped incident returned up=%v", up)
	}
}

// Explicit SNMP devices must neither claim a GPU pool nor exempt other
// integrations in the same blueprint from selecting their own pool.
func TestSNMPGPUAdmission(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/dcgm-hgx.yaml")
	if err != nil {
		t.Fatal(err)
	}
	combined := string(data) + `
  snmp_exporter:
    devices: [{id: leaf-01, modules: [if_mib]}]
`
	reg := Catalog()
	if _, err := blueprint.Load([]byte(combined), reg); err != nil {
		t.Fatal(err)
	}
	const pool = "    gpu_pools: [hgx-pool-a]\n"
	if _, err := blueprint.Load([]byte(strings.Replace(combined, pool, "", 1)), reg); err == nil || !strings.Contains(err.Error(), "requires at least one selector") {
		t.Fatalf("unselected dcgm: %v", err)
	}
	if _, err := blueprint.Load([]byte(combined+pool), reg); err == nil || !strings.Contains(err.Error(), "cannot consume GPU selectors") {
		t.Fatalf("mixed SNMP targets and GPU selectors: %v", err)
	}
}
