// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"strings"
	"testing"
)

func TestPinnedDashboardRequirements(t *testing.T) {
	c := pinnedCatalogue(t)
	for _, b := range pinnedBoards {
		t.Run(b.id, func(t *testing.T) {
			d, err := readDashboard(pinned(t, b.file, b.hash))
			if err != nil {
				t.Fatal(err)
			}
			r, err := dashboardRequirements(b.id, d, c)
			if err != nil {
				t.Fatal(err)
			}
			byKind := map[string]int{}
			ids := map[string]bool{}
			for _, req := range r {
				if ids[req.id] || len(req.selectors) == 0 || req.expr == nil || req.title == "" || req.signal.family == "" {
					t.Fatalf("lost query context or duplicated requirement: %s", req.id)
				}
				ids[req.id] = true
				kind := strings.Split(req.id, "/")[len(strings.Split(req.id, "/"))-2]
				byKind[kind]++
			}
			m, l := 165, 72
			if b.id == "main" {
				m, l = 482, 369
			}
			if byKind["metric"] != m || byKind["log"] != l || len(r) != m+l {
				t.Fatalf("got %v scoped requirements, want %d metrics and %d logs", byKind, m, l)
			}
			key := "dashboard/teams/variable/tenant/metric/graph2otel.collector.availability"
			if b.id == "main" {
				key = "dashboard/main/annotation/0/log/graph2otel.startup"
			}
			if !ids[key] {
				t.Errorf("missing requirement %s", key)
			}
		})
	}
}

func TestDashboardRequirementsRefuseLostScope(t *testing.T) {
	c := pinnedCatalogue(t)
	for _, tc := range []struct{ lang, expr, reason string }{
		{"prometheus", `sum(teams_streams_total) + sum(nonexistent_total)`, "uncatalogued series"},
		{"loki", `{service_name="graph2otel"} | tenant_id="test"`, "unscoped log stream"},
		{"loki", `{service_name="graph2otel"} | event_name="teams.call" or tenant_id="test"`, "unscoped log stream"},
		{"loki", `{service_name="graph2otel"} | event_name=~` + "`^(teams\\.call|teams\\.absent)$`", "uncatalogued event"},
		{"loki", `{event_name="teams.call"} | event_name="teams.call"`, "unsupported stream label"},
		{"loki", `{service_name="graph2otel",graph2otel_event_domain="entra"} | event_name="teams.call"`, "conflicting stream domain"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			d := dashboard{targets: []dashboardQuery{{"panel-1/A", "Probe panel", tc.lang, tc.expr}}}
			out, err := dashboardRequirements("teams", d, c)
			if len(out) != 0 || err == nil || !strings.Contains(err.Error(), tc.reason) || !strings.Contains(err.Error(), "Probe panel") {
				t.Fatalf("returned %d requirements, %v; want a scope failure naming the panel", len(out), err)
			}
		})
	}
}

func pinnedCatalogue(t *testing.T) catalogue {
	t.Helper()
	c, err := readCatalogue(pinned(t, "signal-catalog.json", "21c545dd480cc15b1310b6d75e75758878c8d962c61ee6d2956b73645f3f30f9"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}
