// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"testing"
)

func TestScopedWitnessNeedsOnePointOrRecord(t *testing.T) {
	c := pinnedCatalogue(t)
	makeReq := func(lang, expr string) requirement {
		t.Helper()
		rs, err := queryRequirements("teams", dashboardQuery{"panel-probe/A", "Scope probe", lang, expr}, c)
		if err != nil || len(rs) != 1 {
			t.Fatalf("plan: %d requirements, %v", len(rs), err)
		}
		r := rs[0]
		r.context = &queryContext{}
		return r
	}
	m := makeReq("prometheus", `sum by (site) (teams_streams_total{media="audio", stream_health!="bad"})`)
	l := makeReq("loki", "max_over_time({service_name=\"graph2otel\"} | event_name=\"teams.call_stream\" | site=\"North\" | media=\"audio\" | keep site, duration_seconds | label_format elapsed=duration_seconds | unwrap elapsed [5m]) by (site)")
	points := map[string][]map[string]string{"teams_streams_total": {
		{"site": "North", "media": "audio", "stream_health": "bad"},
		{"site": "North", "media": "video", "stream_health": "good"},
		{"media": "audio", "stream_health": "good"}, // grouping dimension absent
	}}
	logs := map[string][]logRow{"teams.call_stream": {
		{indexed: map[string]string{"service_name": "graph2otel"}, metadata: map[string]string{"event_name": "teams.call_stream", "site": "North", "media": "video", "duration_seconds": "3"}},
		{indexed: map[string]string{"service_name": "graph2otel"}, metadata: map[string]string{"event_name": "teams.call_stream", "site": "South", "media": "audio", "duration_seconds": "3"}},
		{indexed: map[string]string{"service_name": "not-graph2otel"}, metadata: map[string]string{"service_name": "graph2otel", "event_name": "teams.call_stream", "site": "North", "media": "audio", "duration_seconds": "3"}},
		{indexed: map[string]string{"service_name": "graph2otel"}, metadata: map[string]string{"event_name": "teams.call_stream", "site": "North", "media": "audio", "duration_seconds": "not-a-number"}},
	}}
	i := observation{points: points, records: logs}
	check := func(r requirement, want bool) {
		t.Helper()
		if got, err := i.witness(r); err != nil || got != want {
			t.Errorf("%s: witness=%v, error=%v, want %v", r.id, got, err, want)
		}
	}
	check(m, false)
	check(l, false)
	points["teams_streams_total"][0]["stream_health"] = "good"
	logs["teams.call_stream"][0].metadata["media"] = "audio"
	check(m, true)
	check(l, true)
	for _, q := range []string{
		`{service_name="graph2otel"} | event_name="teams.call_stream" | keep site | media="audio"`,
		`{service_name="graph2otel"} | event_name="teams.call_stream" | drop media | media="audio"`,
		"{service_name=\"graph2otel\"} | event_name=\"teams.call_stream\" | label_format site=`{{.missing}}` | site=\"North\"",
	} {
		check(makeReq("loki", q), false)
	}
	check(makeReq("loki", `{service_name="graph2otel"} | event_name="teams.call_stream" | label_format dest=site | dest="North"`), true)

	macro := makeReq("prometheus", `teams_streams_total{site=~"$sites"}`)
	check(macro, false)
	all := object{"includeAll": true, "current": object{"value": "$__all"}, "allValue": ".*"}
	macro.context.variables = map[string]object{"sites": {"spec": all}}
	check(macro, true)
	all["allValue"] = "a^"
	check(macro, false)
	l.selectors[0].stages[0].op = "unsupported"
	if _, err := i.witness(l); err == nil {
		t.Fatal("unhandled stage was not refused")
	}
}
