// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"strings"
	"testing"
)

func TestPinnedCatalogueAssignment(t *testing.T) {
	data := pinned(t, "signal-catalog.json", "21c545dd480cc15b1310b6d75e75758878c8d962c61ee6d2956b73645f3f30f9")
	c, err := readCatalogue(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.metrics) != 445 || len(c.logs) != 197 || len(c.prom) != 481 {
		t.Fatalf("got %d metrics, %d events, %d translated series", len(c.metrics), len(c.logs), len(c.prom))
	}
	for series, want := range map[string]string{
		"teams_streams_total":                                       "teams-call-metrics",
		"graph2otel_collector_availability":                         "selfobs-collectors",
		"entra_graph_activity_request_duration_milliseconds_bucket": "entra-signin",
		"graph2otel_ingest_source_records_total":                    "selfobs-exporter",
	} {
		if got := c.prom[series].family; got != want {
			t.Errorf("%s assigned to %q, want %q", series, got, want)
		}
	}
	for name, want := range map[string]string{
		"teams.call_stream":                   "teams-calls",
		"teams.call_queue_diagnostic":         "teams-voiceapps",
		"teams.network_subnet":                "teams-network",
		"m365.teams.phone_inventory_snapshot": "teams-phone",
		"m365.collaboration_activity_user":    "m365-health",
		"entra.graph_activity":                "entra-signin",
		"defender.device_process":             "defender-device-activity",
		"defender.device_logon":               "defender-device-state",
		"defender.alert_info":                 "defender-alerts",
	} {
		if got := c.logs[name].family; got != want {
			t.Errorf("%s assigned to %q, want %q", name, got, want)
		}
	}
	changed := strings.Replace(string(data), `"internal/collectors/teams/callrecords"`, `"internal/collectors/teams/unknown"`, 1)
	if _, err := readCatalogue([]byte(changed)); err == nil || !strings.Contains(err.Error(), "internal/collectors/teams/unknown") {
		t.Fatalf("unknown package did not fail assignment: %v", err)
	}
}
