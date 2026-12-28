// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// References identify the pinned exporter or dashboard. A single
// source limitation can apply to several targets, but never a wildcard.
type explanation struct {
	Reason string   `json:"reason"`
	Source string   `json:"source"`
	IDs    []string `json:"ids"`
}

const teamsDashboardSource = "graph2otel@a9f64b76ca7e124edbde1d5953f50022d3fdd89d/dashboards/graph2otel-teams.json"

var exporterSource = regexp.MustCompile(`^graph2otel@752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/([a-z0-9_]+/)+[a-z0-9_]+\.go$`)

func explainRequirements(reqs []requirement, data []byte) error {
	var entries []explanation
	if err := json.Unmarshal(data, &entries); err != nil {
		return err
	}
	if entries == nil {
		return fmt.Errorf("expected an explanation list")
	}
	known := map[string]*requirement{}
	for j := range reqs {
		known[reqs[j].id] = &reqs[j]
	}
	for _, e := range entries {
		if strings.TrimSpace(e.Reason) == "" || (!exporterSource.MatchString(e.Source) && e.Source != teamsDashboardSource) || len(e.IDs) == 0 || !slices.IsSorted(e.IDs) {
			return fmt.Errorf("expected reason, pinned source and sorted requirement IDs: %+v", e)
		}
		for _, id := range e.IDs {
			r := known[id]
			if e.Source == teamsDashboardSource && !strings.HasPrefix(id, "dashboard/teams/") {
				return fmt.Errorf("Teams dashboard cannot explain %s", id)
			}
			if r == nil || r.explained {
				return fmt.Errorf("unknown or duplicate explained requirement %s", id)
			}
			r.explained = true
		}
	}
	return nil
}

func loadExplanations(t *testing.T, reqs []requirement) {
	t.Helper()
	data, err := os.ReadFile("testdata/explained.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := explainRequirements(reqs, data); err != nil {
		t.Fatal(err)
	}
}

func TestExplainedRequiresEvidenceAndCannotHideErrors(t *testing.T) {
	const source = "graph2otel@752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callrecords/logs.go"
	reqs := []requirement{{id: "catalogue/log/teams.call", signal: signalSpec{family: "teams-calls"}}}
	id := reqs[0].id
	for _, e := range []explanation{
		{" ", source, []string{id}}, {"absent", "", []string{id}}, {"absent", source, []string{"unknown"}}, {"absent", source, []string{id, id}},
	} {
		data, err := json.Marshal([]explanation{e})
		if err != nil {
			t.Fatal(err)
		}
		if explainRequirements(slices.Clone(reqs), data) == nil {
			t.Fatalf("accepted %+v", e)
		}
	}
	data, err := json.Marshal([]explanation{{"No shared reflexive address", source, []string{id}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := explainRequirements(reqs, data); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{}
	for f := range familyPackages {
		files[f+".json"] = &fstest.MapFile{Data: []byte("[]")}
	}
	for _, tc := range []struct {
		covered       bool
		err           error
		pending, want string
	}{
		{false, nil, "[]", ""}, {true, nil, "[]", "covered but still explained"}, {false, fmt.Errorf("bad shape"), "[]", "bad shape"}, {false, nil, `["catalogue/log/teams.call"]`, "pending and explained"},
	} {
		files["teams-calls.json"].Data = []byte(tc.pending)
		problems := checkPending(files, reqs, func(requirement) (bool, error) { return tc.covered, tc.err })
		if tc.want == "" && len(problems) != 0 || tc.want != "" && (len(problems) != 1 || !strings.Contains(problems[0].Error(), tc.want)) {
			t.Fatalf("want %q, got %v", tc.want, problems)
		}
	}
}
