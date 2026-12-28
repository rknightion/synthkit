// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func TestRatchetRejectsMissingResolvedAndMalformedRequirements(t *testing.T) {
	m := signalSpec{name: "teams.streams", kind: "sum", unit: "{stream}", family: "teams-call-metrics", keys: []string{"site", "tenant_id"}}
	r := requirement{id: "catalogue/metric/teams.streams", signal: m}
	input := fstest.MapFS{}
	for f := range familyPackages {
		input[f+".json"] = &fstest.MapFile{Data: []byte("[]\n")}
	}
	const path = "teams-call-metrics.json"
	obs := inventory{metrics: map[string][]metricSample{"teams.streams": {{unit: "{stream}", kind: "sum", keys: []string{"site", "tenant_id"}}}}}
	check := func(want string) {
		t.Helper()
		problems := checkPending(input, []requirement{r}, obs.catalogueWitness)
		if want == "" {
			if len(problems) != 0 {
				t.Fatalf("valid inventory rejected: %v", problems)
			}
		} else if len(problems) != 1 || !strings.Contains(problems[0].Error(), want) || !strings.Contains(problems[0].Error(), r.id) {
			t.Fatalf("got %v; want one %s failure naming %s", problems, want, r.id)
		}
	}
	check("")
	input[path].Data = []byte(`["catalogue/metric/teams.streams"]`)
	check("covered but still listed")
	input[path].Data = []byte(`[]`)
	obs.metrics[m.name][0].kind = "gauge"
	check("wrong unit or kind")
	obs.metrics[m.name][0].kind = "sum"
	obs.metrics[m.name][0].keys = []string{"tenant_id"}
	check("missing attribute site")
	delete(obs.metrics, m.name)
	check("uncovered and not pending")
	input[path].Data = []byte(`["catalogue/metric/teams.streams"]`)
	check("")
	for _, bad := range []string{`null`, `["catalogue/metric/teams.streams","catalogue/metric/teams.streams"]`, `["catalogue/metric/teams.streams"] {}`} {
		input[path].Data = []byte(bad)
		problems := checkPending(input, []requirement{r}, obs.catalogueWitness)
		if len(problems) != 1 || !strings.Contains(problems[0].Error(), path) {
			t.Fatalf("malformed pending accepted: %v", problems)
		}
	}
	input[path].Data = []byte(`["catalogue/metric/teams.streamsu"]`)
	problems := checkPending(input, []requirement{r}, obs.catalogueWitness)
	if len(problems) != 1 || !strings.Contains(problems[0].Error(), "unknown requirement") {
		t.Fatalf("unknown pending accepted: %v", problems)
	}
	input[path].Data = []byte(`[]`)
	input["teams-calls.json"].Data = []byte(`["catalogue/metric/teams.streams"]`)
	check("belongs to teams-call-metrics")
}

func TestCatalogueKeepsSourcedOptionalLogFactsPending(t *testing.T) {
	c := pinnedCatalogue(t)
	for _, tc := range []struct{ event, optional, required string }{
		{"m365.teams_device_usage", "deleted_date", "report_refresh_date"},
		{"m365.service_health_post", "description_original_length", "body_truncated"},
		{"teams.call", "shared_reflexive_ip", "call_id"},
		{"entra.risk_detection", "request_id", "user_id"},
		{"entra.agent_risk_detection", "risk_evidence", "agent_id"},
		{"entra.service_principal_risk_detection", "mitre_techniques", "service_principal_id"},
		{"entra.security_alert", "evidence_count", "incident_id"},
		{"entra.security_incident", "system_tags", "last_update_time"},
		{"teams.pstn_call", "license_capability", "call_type"},
	} {
		t.Run(tc.event, func(t *testing.T) {
			spec := c.logs[tc.event]
			r := requirement{id: "catalogue/log/" + tc.event, signal: spec}
			keys := func(drop string) []string {
				var kept []string
				for _, k := range spec.keys {
					if k != drop {
						kept = append(kept, k)
					}
				}
				return kept
			}
			row := []logSample{{domain: spec.domain, keys: keys(tc.optional)}}
			i := inventory{logs: map[string][]logSample{tc.event: row}}
			if yes, err := i.catalogueWitness(r); yes || err != nil {
				t.Fatalf("missing optional fact should remain uncovered, got %v, %v", yes, err)
			}
			row[0].keys = keys(tc.required)
			if yes, err := i.catalogueWitness(r); yes || err == nil || !strings.Contains(err.Error(), "missing attribute "+tc.required) {
				t.Fatalf("missing required fact should fail, got %v, %v", yes, err)
			}
			row[0].keys = spec.keys
			if yes, err := i.catalogueWitness(r); !yes || err != nil {
				t.Fatalf("all facts should cover catalogue, got %v, %v", yes, err)
			}
		})
	}
}

func TestRatchetCannotTreatUnevaluatedDashboardAsCovered(t *testing.T) {
	input := fstest.MapFS{}
	for f := range familyPackages {
		input[f+".json"] = &fstest.MapFile{Data: []byte("[]\n")}
	}
	r := requirement{id: "dashboard/teams/panel-2/A/metric/teams.streams", title: "Synthetic panel", signal: signalSpec{family: "teams-call-metrics", name: "teams.streams"}, expr: &queryExpr{op: "teams_streams_total", selector: true}}
	obs := inventory{metrics: map[string][]metricSample{"teams.streams": {{unit: "{stream}", kind: "sum"}}}}
	problems := checkPending(input, []requirement{r}, obs.catalogueWitness)
	if len(problems) != 1 || !strings.Contains(problems[0].Error(), "Synthetic panel") || !strings.Contains(problems[0].Error(), "cannot evaluate a dashboard") {
		t.Fatalf("unevaluated scope did not fail with panel context: %v", problems)
	}
}

func pinnedRequirements(t *testing.T) []requirement {
	t.Helper()
	c := pinnedCatalogue(t)
	out := catalogueRequirements(c)
	for _, b := range pinnedBoards {
		d, err := readDashboard(pinned(t, b.file, b.hash))
		if err != nil {
			t.Fatal(err)
		}
		r, err := dashboardRequirements(b.id, d, c)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r...)
	}
	return out
}

func decodePending(f fs.FS, name string) ([]string, error) {
	data, err := fs.ReadFile(f, name)
	if err != nil {
		return nil, err
	}
	var ids []string
	err = json.Unmarshal(data, &ids)
	return ids, err
}

// The shared ratchet still exercises the transitional state in its controls.
// The registered fixtures have graduated from that state. Even a valid ID
// whose witness has disappeared must never go back on a family list.
func requireEmptyPending(pending fs.FS) error {
	for family := range familyPackages {
		name := family + ".json"
		ids, err := decodePending(pending, name)
		if err != nil {
			return err
		}
		if ids == nil || len(ids) != 0 {
			return fmt.Errorf("%s: expected an empty pending array, got %s", name, ids)
		}
	}
	return nil
}

func checkPendingReintroduction(t *testing.T) {
	t.Helper()
	files := fstest.MapFS{}
	for family := range familyPackages {
		files[family+".json"] = &fstest.MapFile{Data: []byte("[]")}
	}
	const name = "selfobs-exporter.json"
	for _, id := range []string{"catalogue/metric/graph2otel.report_job.bytes", "dashboard/main/panel-504/A/metric/graph2otel.report_job.bytes"} {
		files[name].Data = []byte(`["` + id + `"]`)
		if err := requireEmptyPending(files); err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), id) {
			t.Fatalf("reintroduced %s: expected a family-specific rejection, got %v", id, err)
		}
	}
}
