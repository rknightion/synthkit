// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"maps"
	"strings"
	"testing"
	"time"
)

// An off-grid resume can offer fresh versions and phone reports without
// polling Graph. Compare the exporter counters with the native OTLP batches.
func TestGraph2otelVoiceResumeHandoffWithoutPoll(t *testing.T) {
	const (
		calls   = "teams.call_records"
		usage   = "teams.pstn_calls"
		routing = "teams.direct_routing_calls"
		tenant  = "bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb"
	)
	reg := Catalog()
	bp := loadGraph2otelCase(t, reg, "voice-resume", "", authoredVoiceTenant+`      trunks: [{name: Primary, site: North, fqdn: primary.example.org}]
    voice:
      numbers:
        - {site: North, slot: 1, route: calling_plan, subscriber: 1}
        - {site: North, slot: 2, route: direct_routing, subscriber: 2}
    teams_call_workload: {offered_inbound_per_busy_hour: 6, service_inbound_share: 0}
    teams_calls: {enabled: true}
    teams_call_metrics: {enabled: true}
    teams_pstn: {enabled: true}
    selfobs_collectors: {enabled: true}
    selfobs_exporter: {enabled: true}
`)
	r, take := newGraph2otelWireCapture(t, reg)
	if err := r.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	logSources := map[string]string{
		"teams.call": calls, "teams.call_stream": calls, "teams.call_participant": calls,
		"teams.pstn_call": usage, "teams.direct_routing_call": routing, "teams.direct_routing_poll": routing,
	}
	// All three initial polls are empty. The first actual offers are the
	// resume cohort at +2m. At +3m the reader sees only cached metrics.
	// The empty poll at +5m refreshes the client version snapshot alone.
	want := map[string]float64{}
	var fresh map[string]int
	for _, minute := range []int{0, 1, 2, 3, 5} {
		now := start.Add(time.Duration(minute) * time.Minute)
		if minute == 1 || minute == 2 {
			row, err := r.SetGraph2otelArea(t.Context(), bp.Name, "teams-calls-voice", minute == 2)
			if err != nil || !row.Pending {
				t.Fatalf("minute %d: toggle: %+v (%v)", minute, row, err)
			}
		}
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		frames := take()
		seen := map[string]int{}
		for _, rows := range graph2otelWireLogs(t, frames) {
			for _, row := range rows {
				event := row.GetEventName()
				if minute == 0 && event == "graph2otel.startup" {
					continue
				}
				source := logSources[event]
				if minute != 2 || source == "" || row.GetObservedTimeUnixNano() != uint64(now.UnixNano()) || graph2otelString(row.GetAttributes(), "tenant_id") != tenant {
					t.Fatalf("minute %d: unexpected voice log %s", minute, event)
				}
				seen[event]++
				want[source+"/log"]++
			}
		}
		points := map[string]int{}
		got, polls, records := map[string]float64{}, map[string]float64{}, map[string]float64{}
		var requests uint64
		for _, m := range graph2otelWireMetrics(t, frames) {
			if strings.HasPrefix(m.Name, "teams.") {
				source := calls
				switch {
				case strings.HasPrefix(m.Name, "teams.pstn."):
					source = usage
				case strings.HasPrefix(m.Name, "teams.direct_routing."):
					source = routing
				}
				// A histogram contributes one point per label set, independent of sample count.
				n := len(m.GetGauge().GetDataPoints()) + len(m.GetSum().GetDataPoints()) + len(m.GetHistogram().GetDataPoints())
				points[source] += n
				if minute == 2 || minute == 5 && m.Name == "teams.client_versions" {
					want[source+"/metric"] += float64(n)
				}
				continue
			}
			switch m.Name {
			case "graph2otel.http.client.request.duration":
				for _, h := range m.GetHistogram().GetDataPoints() {
					requests += h.Count
				}
			case "graph2otel.collection.outcomes", "graph2otel.ingest.source_records", "graph2otel.ingest.emitted_points", "graph2otel.record.outcomes":
				for _, p := range m.GetSum().GetDataPoints() {
					a := p.GetAttributes()
					source := graph2otelString(a, "io.m7kni.exporter.collector.name")
					if graph2otelString(a, "tenant_id") != tenant || graph2otelString(a, "ingest_transport") != "graph" || p.TimeUnixNano != uint64(now.UnixNano()) || p.StartTimeUnixNano != uint64(start.UnixNano()) {
						t.Fatalf("minute %d: wrong %s attribution or clock", minute, m.Name)
					}
					switch m.Name {
					case "graph2otel.collection.outcomes":
						polls[source] += p.GetAsDouble()
					case "graph2otel.ingest.source_records":
						records[source] += p.GetAsDouble()
					case "graph2otel.record.outcomes":
						t.Errorf("minute %d: empty source produced record outcomes", minute)
					case "graph2otel.ingest.emitted_points":
						if graph2otelString(a, "traffic_class") != "steady_state" {
							t.Errorf("minute %d: resume handoff attributed to backfill", minute)
						}
						got[source+"/"+graph2otelString(a, "signal")] += p.GetAsDouble()
					}
				}
			}
		}
		switch minute {
		case 0, 1:
			if len(points) != 0 {
				t.Fatalf("minute %d: expected no call metrics before resume", minute)
			}
		case 2:
			for event := range logSources {
				if seen[event] == 0 {
					t.Fatalf("resume missing %s", event)
				}
			}
			if points[calls] == 0 || points[usage] == 0 || points[routing] == 0 {
				t.Fatalf("resume missing voice metrics: %v", points)
			}
			fresh = points
			t.Logf("resume offers: events %v, metric points %v", seen, points)
		case 3:
			if !maps.Equal(points, fresh) {
				t.Fatalf("cached voice points = %v, want %v", points, fresh)
			}
		}
		if minute == 1 {
			continue
		}
		reads := float64(1 + minute/5)
		if requests != 3*uint64(reads) || !maps.Equal(polls, map[string]float64{calls: reads, usage: reads, routing: reads}) || !maps.Equal(records, map[string]float64{calls: 0, usage: 0, routing: 0}) {
			t.Errorf("minute %d: expected %g empty reads per collector: polls %v, rows %v, requests %d", minute, reads, polls, records, requests)
		}
		if !maps.Equal(got, want) {
			t.Errorf("minute %d: voice emitted_points = %v, want %v", minute, got, want)
		}
	}
}
