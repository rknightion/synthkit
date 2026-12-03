// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"encoding/json"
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
