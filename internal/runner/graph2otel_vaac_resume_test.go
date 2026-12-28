// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"maps"
	"testing"
	"time"
)

// The first two VAAC polls end before the tenant starts (15-minute lag).
// The immediate demo legs are real OTLP offers but cannot be fetched rows
// of either window, even when the resume coincides with a scheduled poll.
func TestGraph2otelVAACResumeAccounting(t *testing.T) {
	for _, tc := range []struct {
		name       string
		minute     int
		emptyPolls float64
	}{{"between_polls", 2, 1}, {"on_poll", 5, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			reg := Catalog()
			bp := loadGraph2otelCase(t, reg, "vaac-resume", "", authoredVoiceTenant+authoredVoiceInventory+authoredVoiceProfile+`    teams_voiceapps: {enabled: true}
    selfobs_collectors: {enabled: true}
    selfobs_exporter: {enabled: true}
`)
			run, take := newGraph2otelWireCapture(t, reg)
			if err := run.AddBlueprint(bp); err != nil {
				t.Fatal(err)
			}
			start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
			for _, minute := range []int{0, 1, tc.minute} {
				if minute != 0 {
					row, err := run.SetGraph2otelArea(t.Context(), bp.Name, "teams-calls-voice", minute == tc.minute)
					if err != nil || !row.Pending {
						t.Fatalf("minute %d: toggle %+v (%v)", minute, row, err)
					}
				}
				if err := run.RunOnce(t.Context(), start.Add(time.Duration(minute)*time.Minute)); err != nil {
					t.Fatal(err)
				}
				if minute != tc.minute {
					take()
				}
			}
			frames := take()
			events := map[string]int{}
			for _, rows := range graph2otelWireLogs(t, frames) {
				for _, r := range rows {
					if graph2otelString(r.Attributes, "ingest_transport") == "vaac" {
						if r.TimeUnixNano <= uint64(start.Add(-10*time.Minute).UnixNano()) {
							t.Fatal("unexpected leg inside scheduled window")
						}
						events[r.GetEventName()]++
					}
				}
			}
			if !maps.Equal(events, map[string]int{"teams.auto_attendant_call": 1, "teams.call_queue_call": 1, "teams.call_queue_batch": 1}) {
				t.Fatalf("VAAC resume logs: %v", events)
			}
			products := map[string]int{}
			offers, polls, outcomes := map[string]float64{}, map[string]float64{}, map[string]float64{}
			var fetched float64
			var sourceSeen bool
			for _, m := range graph2otelWireMetrics(t, frames) {
				switch m.Name {
				case "teams.auto_attendant.calls", "teams.call_queue.wait_time", vaacAnswer, vaacAbandon:
					products[m.Name] += len(m.GetGauge().GetDataPoints()) + len(m.GetSum().GetDataPoints()) + len(m.GetHistogram().GetDataPoints())
				case "graph2otel.ingest.emitted_points", "graph2otel.ingest.source_records", "graph2otel.record.outcomes", "graph2otel.collection.outcomes":
					for _, p := range m.GetSum().GetDataPoints() {
						if graph2otelString(p.Attributes, "io.m7kni.exporter.collector.name") != "teams.voice_apps" {
							continue
						}
						switch m.Name {
						case "graph2otel.ingest.emitted_points":
							offers[graph2otelString(p.Attributes, "signal")] += p.GetAsDouble()
						case "graph2otel.ingest.source_records":
							sourceSeen = true
							fetched += p.GetAsDouble()
						case "graph2otel.record.outcomes":
							outcomes[graph2otelString(p.Attributes, "outcome")] += p.GetAsDouble()
						case "graph2otel.collection.outcomes":
							polls[graph2otelString(p.Attributes, "result")] += p.GetAsDouble()
						}
					}
				}
			}
			if !maps.Equal(products, map[string]int{"teams.auto_attendant.calls": 1, "teams.call_queue.wait_time": 1, vaacAnswer: 1, vaacAbandon: 1}) || !maps.Equal(offers, map[string]float64{"log": 3, "metric": 4}) {
				t.Errorf("VAAC resume metrics %v, handoffs %v, want four points and three logs", products, offers)
			}
			if !maps.Equal(polls, map[string]float64{"empty": tc.emptyPolls}) {
				t.Errorf("VAAC polls %v, want %g empty", polls, tc.emptyPolls)
			}
			if !sourceSeen || fetched != 0 || len(outcomes) != 0 {
				t.Errorf("VAAC source_records = %g, record.outcomes = %v, want zero rows and no outcomes", fetched, outcomes)
			}
		})
	}
}
