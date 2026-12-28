// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"maps"
	"testing"
	"time"
)

// Each attendant transfers to its own queue. Derive the fresh label sets
// from this tick's legs and batch summaries, independently of the full
// cumulative counters and histograms still visible on the wire.
func TestGraph2otelVAACFreshHandoffs(t *testing.T) {
	reg := Catalog()
	bp := loadGraph2otelCase(t, reg, "vaac-handoffs", "", authoredVoiceTenant+`    voice:
      numbers:
        - {site: North, slot: 1, route: operator_connect, app: reception}
        - {site: North, slot: 2, route: calling_plan, app: support}
      attendants:
        - {key: reception, name: Reception, site: North, menu: [service]}
        - {key: support, name: Support, site: North, menu: [help]}
      queues:
        - {key: service, name: Service, site: North, agents: [{site: North, user: 1, opted_in: true}]}
        - {key: help, name: Help, site: North, agents: [{site: North, user: 2, opted_in: true}]}
    teams_voiceapps: {enabled: true}
    selfobs_collectors: {enabled: true}
    selfobs_exporter: {enabled: true}
`+authoredVoiceProfile)
	run, take := newGraph2otelWireCapture(t, reg)
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	type series struct{ app, outcome string } // Queue waits have no outcome dimension.
	totals := map[series]float64{}
	rates := map[vaacRateKey]float64{}
	var lastVolume, logs, rows float64
	var partialPoll, partialResume bool
	// Warm both queues. Resume between polls, then on a scheduled poll.
	for _, minute := range []int{0, 5, 10, 15, 20, 25, 30, 35, 40, 41, 42, 43, 44, 45, 46, 50, 55} {
		muted := minute == 41 || minute == 44
		resume := minute == 42 || minute == 45
		if muted || resume {
			row, err := run.SetGraph2otelArea(t.Context(), bp.Name, "teams-calls-voice", resume)
			if err != nil || !row.Pending {
				t.Fatalf("minute %d: toggle %+v (%v)", minute, row, err)
			}
		}
		now := start.Add(time.Duration(minute) * time.Minute)
		if err := run.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		frames := take()
		if muted {
			continue
		}
		due := minute%5 == 0
		if due {
			clear(rates)
		}
		priorRows := rows
		var immediate int
		fresh := map[series]bool{}
		batches := map[string]bool{}
		for _, batch := range graph2otelWireLogs(t, frames) {
			for _, r := range batch {
				a := vaacAttrs(r.Attributes)
				if a["ingest_transport"].GetStringValue() != "vaac" {
					continue
				}
				if !due && !resume || r.ObservedTimeUnixNano != uint64(now.UnixNano()) {
					t.Fatalf("minute %d: unexpected %s", minute, r.EventName)
				}
				logs++
				var k series
				switch r.EventName {
				case "teams.auto_attendant_call":
					outcome := "transferred"
					if a["result"].GetStringValue() == "service_terminated" {
						outcome = "terminated"
					}
					k = series{a["auto_attendant"].GetStringValue(), outcome}
				case "teams.call_queue_call":
					k.app = a["queue"].GetStringValue()
					if a["call_queue_duration_seconds"] == nil {
						t.Fatal("missing measured queue wait")
					}
				case "teams.call_queue_batch":
					queue := a["queue"].GetStringValue()
					if batches[queue] || a["known_result_legs"].GetIntValue() <= 0 {
						t.Fatalf("minute %d: invalid batch", minute)
					}
					batches[queue] = true
					rates[vaacRateKey{queue, vaacAnswer}] = a["answer_share"].GetDoubleValue()
					rates[vaacRateKey{queue, vaacAbandon}] = a["abandon_share"].GetDoubleValue()
					continue
				default:
					t.Fatalf("unexpected VAAC event %s", r.EventName)
				}
				if r.TimeUnixNano <= uint64(now.Add(-15*time.Minute).UnixNano()) {
					rows++
				} else if !resume {
					t.Fatalf("minute %d: unlagged ordinary leg", minute)
				} else {
					immediate++
				}
				totals[k]++
				fresh[k] = true
			}
		}
		if resume && (immediate != 2 || due && rows == priorRows || !due && len(rates) != 4) {
			t.Fatalf("minute %d: expected both resume legs with ordinary data, got %d new, %g scheduled, %d rates", minute, immediate, rows-priorRows, len(rates))
		}
		observed := map[series]float64{}
		observe := func(k series, n float64, at, from uint64) {
			t.Helper()
			if _, dup := observed[k]; dup || at != uint64(now.UnixNano()) || from != uint64(start.UnixNano()) {
				t.Fatalf("minute %d: duplicate or stale VAAC cumulative series", minute)
			}
			observed[k] = n
		}
		gotRates := map[vaacRateKey]float64{}
		var volume, offeredLogs, fetched, polls float64
		for _, m := range graph2otelWireMetrics(t, frames) {
			switch m.Name {
			case "teams.auto_attendant.calls":
				for _, p := range m.GetSum().GetDataPoints() {
					a := vaacAttrs(p.Attributes)
					observe(series{a["auto_attendant"].GetStringValue(), a["voice_outcome"].GetStringValue()}, p.GetAsDouble(), p.TimeUnixNano, p.StartTimeUnixNano)
				}
			case "teams.call_queue.wait_time":
				for _, p := range m.GetHistogram().GetDataPoints() {
					observe(series{app: graph2otelString(p.Attributes, "queue")}, float64(p.Count), p.TimeUnixNano, p.StartTimeUnixNano)
				}
			case vaacAnswer, vaacAbandon:
				for _, p := range m.GetGauge().GetDataPoints() {
					key := vaacRateKey{graph2otelString(p.Attributes, "queue"), m.Name}
					if _, dup := gotRates[key]; dup || p.TimeUnixNano != uint64(now.UnixNano()) {
						t.Fatalf("minute %d: duplicate or stale %s", minute, m.Name)
					}
					gotRates[key] = p.GetAsDouble()
				}
			case "graph2otel.ingest.emitted_points", "graph2otel.ingest.source_records", "graph2otel.collection.outcomes":
				for _, p := range m.GetSum().GetDataPoints() {
					a := vaacAttrs(p.Attributes)
					if a["io.m7kni.exporter.collector.name"].GetStringValue() != "teams.voice_apps" {
						continue
					}
					switch m.Name {
					case "graph2otel.ingest.emitted_points":
						switch a["signal"].GetStringValue() {
						case "log":
							offeredLogs += p.GetAsDouble()
						case "metric":
							volume += p.GetAsDouble()
						}
					case "graph2otel.ingest.source_records":
						fetched += p.GetAsDouble()
					case "graph2otel.collection.outcomes":
						polls += p.GetAsDouble()
					}
				}
			}
		}
		if polls != float64(1+minute/5) || fetched != rows || offeredLogs != logs {
			t.Fatalf("minute %d: polls %g, source rows %g want %g, logs %g want %g", minute, polls, fetched, rows, offeredLogs, logs)
		}
		if !maps.Equal(gotRates, rates) {
			t.Fatalf("minute %d: rates %v want %v", minute, gotRates, rates)
		}
		if due || resume {
			if !maps.Equal(observed, totals) {
				t.Fatalf("minute %d: cumulative series %v want %v", minute, observed, totals)
			}
		} else if len(observed) != 0 {
			t.Fatalf("minute %d: cached read replayed cumulative instruments", minute)
		}
		// One handoff per updated cumulative point and two fresh rates per batch.
		want := len(fresh) + 2*len(batches)
		if delta := volume - lastVolume; delta != float64(want) {
			t.Errorf("minute %d: VAAC metric handoffs = %g, want %d (updated series %d, fresh batches %d)", minute, delta, want, len(fresh), len(batches))
		}
		lastVolume = volume
		if len(batches) == 1 && len(observed) > len(fresh) {
			for k := range observed {
				if k.outcome == "" && !fresh[k] {
					t.Logf("minute %d: retained an untouched queue histogram with %d cumulative series and %d rates", minute, len(observed), len(gotRates))
					partialPoll = partialPoll || due && !resume
					partialResume = partialResume || resume && !due
				}
			}
		}
	}
	if !partialPoll || !partialResume {
		t.Fatalf("retained queue wait observed during partial poll=%t and resume=%t", partialPoll, partialResume)
	}
}
