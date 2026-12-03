// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"reflect"
	"strings"
	"testing"
)

func TestQueryPlanRetainsExecutionAndInterpolation(t *testing.T) {
	b := pinnedBoards[0]
	data := string(pinned(t, b.file, b.hash))
	c := pinnedCatalogue(t)
	plan := func(src string) map[string]*queryContext {
		d, err := readDashboard([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		rs, err := dashboardRequirements(b.id, d, c)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]*queryContext{}
		for _, r := range rs {
			out[r.id] = r.context
		}
		return out
	}
	original := plan(data)
	for _, mutant := range []string{strings.Replace(data, "\"range\": false,\n                        \"instant\": true,", "\"range\": true,\n                        \"instant\": false,", 1), strings.Replace(data, `"allValue": ".*"`, `"allValue": "a^"`, 1)} {
		if mutant == data {
			t.Fatal("mutation did not take")
		}
		if reflect.DeepEqual(original, plan(mutant)) {
			t.Error("changed Grafana execution or interpolation did not change the query plan")
		}
	}
}
