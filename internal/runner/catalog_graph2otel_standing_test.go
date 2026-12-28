// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"
)

// graph2otel 752c2ae's periodic reader exports every minute, independently
// of the source polls. Six minutes puts the previous poll outside a default
// instant selector's lookback.
func TestGraph2otelStandingSnapshotGauges(t *testing.T) {
	const tenant = "eeeeeeee-eeee-8eee-aeee-eeeeeeeeeeee"
	reg := Catalog()
	bp := loadGraph2otelCase(t, reg, "standing-inventory", "", `    tenant: {id: `+tenant+`, user_count: 100}
    intune_devices: {enabled: true}
    intune_config: {enabled: true}
    intune_updates: {enabled: true}
    intune_analytics: {enabled: true}
    intune_platform: {enabled: true}
    entra_directory: {enabled: true}
    entra_risk: {enabled: true}
    entra_governance: {enabled: true}
    mdca: {enabled: true}
`)
	run, take := newGraph2otelWireCapture(t, reg)
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}

	// One workstation per person, including 80 Windows machines. The tenant
	// has one recent risk finding. Of four connectors only the Android store
	// has an inventory twin. These populations stay stable over this window.
	want := map[string]struct {
		event             string
		total             float64
		rows, pollMinutes int
	}{
		"intune.device_encryption.devices":            {"intune.device_encryption", 100, 100, 60},
		"intune.config_assignment_status.assignments": {"intune.config_assignment_status", 100, 100, 360},
		"intune.feature_update_devices.states":        {"intune.feature_update_device", 80, 80, 360},
		"intune.uxa.device_count":                     {"intune.device_endpoint_analytics", 80, 80, 60},
		"intune.connector.state":                      {"intune.connector", 4, 1, 15},
		"entra.domains.total":                         {"entra.domain", 2, 2, 15},
		"entra.risky_users.total":                     {"entra.risky_user", 1, 1, 15},
		"entra.role_definitions.definitions":          {"entra.role_definition", 5, 5, 60},
		"mdca.cloud_discovery.streams":                {"mdca.discovery_stream", 1, 1, 60},
	}
	initial := map[string]map[string]float64{}
	start := time.Date(2026, 12, 21, 6, 0, 0, 0, time.UTC)
	for _, minute := range []int{0, 6, 15, 21, 60, 360, 366} {
		at := start.Add(time.Duration(minute) * time.Minute)
		if err := run.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		frames := take()
		points := map[string]map[string]float64{}
		for _, m := range graph2otelWireMetrics(t, frames) {
			if _, selected := want[m.Name]; !selected {
				continue
			}
			if points[m.Name] == nil {
				points[m.Name] = map[string]float64{}
			}
			for _, p := range m.GetGauge().GetDataPoints() {
				if p.TimeUnixNano != uint64(at.UnixNano()) || p.StartTimeUnixNano != 0 || graph2otelString(p.Attributes, "tenant_id") != tenant {
					t.Errorf("T+%dm: wrong time or tenant for %s", minute, m.Name)
				}
				var labels []string
				for _, a := range p.Attributes {
					labels = append(labels, a.Key+"="+a.Value.String())
				}
				slices.Sort(labels)
				key := strings.Join(labels, ",")
				if _, duplicate := points[m.Name][key]; duplicate {
					t.Errorf("T+%dm: duplicate %s point for %s", minute, m.Name, key)
				}
				points[m.Name][key] = p.GetAsDouble()
			}
		}
		events := map[string]int{}
		for _, rows := range graph2otelWireLogs(t, frames) {
			for _, r := range rows {
				events[r.GetEventName()]++
			}
		}
		for name, w := range want {
			var total float64
			for _, value := range points[name] {
				total += value
			}
			if total != w.total {
				t.Errorf("T+%dm: %s gauge total = %g, want %g", minute, name, total, w.total)
			} else if minute == 0 {
				initial[name] = points[name]
			} else if !maps.Equal(points[name], initial[name]) {
				t.Errorf("T+%dm: %s labelled points changed", minute, name)
			}
			due := 0
			if minute%w.pollMinutes == 0 {
				due = w.rows
			}
			if got := events[w.event]; got != due {
				t.Errorf("T+%dm: %s records = %d, want %d", minute, w.event, got, due)
			}
		}
	}
}
