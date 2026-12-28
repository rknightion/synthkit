// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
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

func TestTeamsFirstOverTimeInputs(t *testing.T) {
	c := pinnedCatalogue(t)
	const prefix = "count by (tenant_id) (first_over_time({service_name=\"graph2otel\"} | event_name=`teams.call` | tenant_id=~\"$tenant\" | call_id!=``"
	const sample = ` | label_format observation="1" | unwrap observation [$__auto]) by `
	const calls = prefix + " | keep tenant_id, call_id" + sample + "(tenant_id, call_id))"
	const versions = prefix + " | version!=`` | keep tenant_id, call_id, version" + sample + "(tenant_id, call_id, version))"

	row := map[string]string{"event_name": "teams.call", "tenant_id": fixtureTenant, "call_id": "example-call"}
	i := observation{records: map[string][]logRow{"teams.call": {
		{indexed: map[string]string{"service_name": "graph2otel"}, metadata: row},
	}}}
	check := func(expr string, want bool) {
		t.Helper()
		rs, err := queryRequirements("teams", dashboardQuery{"panel-probe/A", "Call totals", "loki", expr}, c)
		if err != nil || len(rs) != 1 {
			t.Fatalf("plan: %d requirements, %v", len(rs), err)
		}
		r := rs[0]
		r.context = &queryContext{literals: map[string]string{"tenant": fixtureTenant}}
		if got, err := i.witness(r); err != nil || got != want {
			t.Errorf("%s: witness=%v, error=%v, want %v", expr, got, err, want)
		}
	}
	check(calls, true)
	check(versions, false)
	row["version"] = "2"
	check(versions, true)
	check(strings.Replace(versions, "keep tenant_id, call_id, version", "keep tenant_id, call_id", 1), false)
	check(strings.Replace(calls, "by (tenant_id, call_id)", "by (call_id)", 1), false)
	check(strings.Replace(calls, `observation="1"`, `observation="invalid"`, 1), false)
}

func TestReportConcealmentNeedsBranchEvidence(t *testing.T) {
	c := pinnedCatalogue(t)
	var branches []requirement
	for _, r := range pinnedRequirements(t) {
		if strings.HasPrefix(r.id, "dashboard/teams/panel-112/") {
			branches = append(branches, r)
		}
	}
	if len(branches) != 4 {
		t.Fatalf("wanted the four pinned concealment inputs, got %d", len(branches))
	}
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	frames := []otlp.MetricResource{{
		Attrs: map[string]any{"service.name": "graph2otel"},
		Scope: otlp.Scope{Name: exporterScope},
		Metrics: []otlp.Metric{
			{Name: "m365.teams_usage.names_concealed", Kind: otlp.MetricGauge, Unit: "1",
				Numbers: []otlp.NumberPoint{{Time: now, Attrs: map[string]any{"tenant_id": fixtureTenant}}}},
			{Name: "graph2otel.collector.availability", Kind: otlp.MetricGauge, Unit: "{collector}",
				Numbers: []otlp.NumberPoint{{Time: now, Value: 1, Attrs: map[string]any{
					"tenant_id": fixtureTenant, "io.m7kni.exporter.collector.name": "m365.teams_usage", "collector.transport": "graph", "state": "healthy", "reason": "success",
				}}}},
		},
	}}
	for value, branch := range []string{"B", "A"} {
		frames[0].Metrics[0].Numbers[0].Value = float64(value)
		i, err := observed(c, fixtureTenant, frames, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range branches {
			want := strings.HasPrefix(r.id, "dashboard/teams/panel-112/"+branch+"/")
			if got, err := i.witness(r); got != want || err != nil {
				t.Errorf("native value %d, %s: coverage = %v, %v; want %v", value, r.id, got, err, want)
			}
		}
	}
}
