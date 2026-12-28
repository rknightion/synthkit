// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"slices"
	"testing"
	"time"
)

// graph2otel@a9f64b76 internal/telemetry/provider.go explicitly selects
// exponential aggregation for these two distributions. Panels 116 and 117
// address the native histogram directly. No le label or bucket series exists.
func (i observation) nativeQuantile(r requirement, tenant string) bool {
	var series string
	switch r.id {
	case "dashboard/main/panel-116/A/metric/entra.graph_activity.request.duration":
		series = "entra_graph_activity_request_duration_milliseconds"
	case "dashboard/main/panel-117/A/metric/entra.graph_activity.response.size":
		series = "entra_graph_activity_response_size_bytes"
	default:
		return false
	}
	want := "histogram_quantile(0.95, sum by (request_method, tenant_id) (rate(" + series + "{tenant_id=~\"$tenant\"}[$__rate_interval])))"
	if obj(r.context.query["spec"])["expr"] != want || len(r.selectors) != 1 || r.selectors[0].op != series ||
		!slices.Equal(r.selectors[0].matchers, []matcher{{"tenant_id", "=~", "$tenant"}}) {
		return false
	}
	return slices.ContainsFunc(i.exponential[r.signal.name], func(row map[string]string) bool {
		return row["tenant_id"] == tenant && row["request_method"] != ""
	})
}

// A normal business hour in a larger office exercises the rare blocked
// connections without altering the arrival rate of the shared fixture.
func captureBlockedTraffic(t *testing.T, c catalogue) capture {
	t.Helper()
	start := time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)
	var times []time.Time
	for j := range 12 {
		times = append(times, start.Add(time.Duration(j)*5*time.Minute))
	}
	ms, ls := captureEntraFrames(t, []byte(`name: office-network
environments: [{name: prod}]
integrations:
  graph2otel:
    tenant: {id: `+directoryTenant+`, user_count: 2000}
    selfobs_collectors: {enabled: true}
    entra_signin: {enabled: true}
`), times...)
	for _, res := range ls {
		for _, row := range res.Records {
			if row.EventName != "entra.network_access_traffic" {
				continue
			}
			age := row.ObservedTime.Sub(row.Time)
			if row.Attrs["ingest_transport"] != "graph" || age < 15*time.Minute || age >= 20*time.Minute || row.ObservedTime.Sub(start)%(5*time.Minute) != 0 {
				t.Fatal("network event outside Graph source window")
			}
		}
	}
	got, err := observed(c, directoryTenant, ms, ls)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func blockedTrafficRequirement(r requirement) bool {
	return r.id == "dashboard/main/panel-123/A/log/entra.network_access_traffic" || r.id == "dashboard/main/panel-125/A/log/entra.network_access_traffic"
}
