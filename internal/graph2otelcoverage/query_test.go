// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"fmt"
	"strings"
	"testing"
)

func TestQueryDoesNotLoseSelectorScope(t *testing.T) {
	prom := `sum by (site, tenant_id) (rate(teams_streams_total{tenant_id=~"$tenant",media="audio"}[$__rate_interval])) / on (site, tenant_id) group_left max by (site, tenant_id) (teams_calls_total{tenant_id=~"$tenant",call_type!="peer_to_peer"})`
	x, err := parseQuery("prometheus", prom)
	if err != nil {
		t.Fatal(err)
	}
	if x.op != "/" || fmt.Sprint(x.on) != "[site tenant_id]" || x.grouping != "group_left" || len(x.args) != 2 {
		t.Fatalf("lost binary match scope: %+v", x)
	}
	left := x.args[0].args[0].args[0]
	right := x.args[1].args[0]
	if left.op != "teams_streams_total" || right.op != "teams_calls_total" || fmt.Sprint(x.args[0].by) != "[site tenant_id]" || len(left.matchers) != 2 || len(right.matchers) != 2 {
		t.Fatalf("lost grouping or operand scope: %+v, %+v", left, right)
	}
	if left.matchers[1] != (matcher{"media", "=", "audio"}) || right.matchers[1] != (matcher{"call_type", "!=", "peer_to_peer"}) {
		t.Fatalf("matcher moved between operands: %v, %v", left.matchers, right.matchers)
	}
	log := "max_over_time({service_name=\"graph2otel\"} | event_name=`teams.call_stream` | caller_site=\"campus\" or callee_site=\"campus\" | keep tenant_id, duration_seconds | label_format elapsed=`{{.duration_seconds}}` | unwrap elapsed [$__range]) by (tenant_id)"
	x, err = parseQuery("loki", log)
	if err != nil {
		t.Fatal(err)
	}
	if x.op != "max_over_time" || fmt.Sprint(x.by) != "[tenant_id]" || len(x.args) != 1 {
		t.Fatalf("lost range grouping: %+v", x)
	}
	stream := x.args[0]
	if len(stream.matchers) != 1 || stream.matchers[0].key != "service_name" || len(stream.stages) != 5 {
		t.Fatalf("lost stream/pipeline boundary: %+v", stream)
	}
	stages := stream.stages
	if stages[0].filter == nil || stages[0].filter.match != (matcher{"event_name", "=", "teams.call_stream"}) || stages[1].filter == nil || stages[1].filter.op != "or" ||
		stages[2].op != "keep" || fmt.Sprint(stages[2].keys) != "[tenant_id duration_seconds]" ||
		stages[3].op != "label_format" || fmt.Sprint(stages[3].formats[0].sources) != "[duration_seconds]" || stages[3].formats[0].dest != "elapsed" ||
		stages[4].op != "unwrap" || fmt.Sprint(stages[4].keys) != "[elapsed]" {
		t.Fatalf("lost filter, keep, format or unwrap requirements: %+v", stages)
	}
}

func TestQueryRejectsUncoveredGrammar(t *testing.T) {
	for _, tc := range []struct{ lang, expr string }{
		{"other", `teams_streams_total`},
		{"prometheus", `sum by (site) (teams_streams_total) garbage`},
		{"prometheus", `sum by (site) (teams_streams_total,,)`},
		{"prometheus", `rate(teams_streams_total)`},
		{"prometheus", `teams_streams_total + (1 > 2)`},
		{"prometheus", `teams_streams_total + on (tenant_id) group_left (tenant_id) teams_calls_total`},
		{"loki", `count_over_time({service_name="graph2otel"} | event_name="teams.call" | unwrap x [1m])`},
		{"loki", `first_over_time({service_name="graph2otel"} | event_name="teams.call" [1m])`},
		{"prometheus", `first_over_time(teams_calls_total[1m])`},
		{"loki", `max_over_time({service_name="graph2otel"} | event_name="teams.call" [1m])`},
		{"prometheus", `teams_streams_total{site=~"["}`},
		{"prometheus", `teams_streams_total[${unknown}]`},
		{"prometheus", `label_join(teams_streams_total,"foo","|")`},
		{"prometheus", `{__name__=~"teams_.*"}`},
		{"loki", `{service_name="graph2otel"} | json | event_name="teams.call"`},
		{"loki", `{service_name="graph2otel"} | event_name="teams.call" or`},
		{"loki", `{service_name="graph2otel"} | event_name="teams.call" | keep`},
		{"loki", "{service_name=\"graph2otel\"} | label_format x=`{{.event_name`"},
		{"loki", "{service_name=\"graph2otel\"} | label_format x=`{{index . \"event_name\"}}`"},
	} {
		t.Run(tc.lang+"/"+tc.expr, func(t *testing.T) {
			if _, err := parseQuery(tc.lang, tc.expr); err == nil {
				t.Fatal("unsupported or malformed query was accepted")
			}
		})
	}
}

func TestEveryPinnedDashboardQueryParses(t *testing.T) {
	for _, tc := range pinnedBoards {
		t.Run(tc.id, func(t *testing.T) {
			d, err := readDashboard(pinned(t, tc.file, tc.hash))
			if err != nil {
				t.Fatal(err)
			}
			for _, group := range [][]dashboardQuery{d.targets, d.variables, d.annotations} {
				for _, q := range group {
					x, err := parseQuery(q.lang, q.expr)
					if err != nil {
						t.Errorf("%s (%s): %v", q.site, q.title, err)
						continue
					}
					if !hasSelector(x) {
						t.Errorf("%s (%s): expression has no input selector", q.site, q.title)
					}
				}
			}
		})
	}
}

func hasSelector(x *queryExpr) bool {
	if x == nil {
		return false
	}
	if x.selector {
		return true
	}
	for _, arg := range x.args {
		if hasSelector(arg) {
			return true
		}
	}
	return false
}

func TestDashboardRejectsUnvisitedDataQuery(t *testing.T) {
	b := pinnedBoards[0]
	data := pinned(t, b.file, b.hash)
	mutated := strings.Replace(string(data), `"apiVersion":`, `"extra": {"kind": "DataQuery", "group": "loki", "spec": {"expr": "unvisited"}}, "apiVersion":`, 1)
	if _, err := readDashboard([]byte(mutated)); err == nil || !strings.Contains(err.Error(), "unhandled query") {
		t.Fatalf("extra query was not refused: %v", err)
	}
}
