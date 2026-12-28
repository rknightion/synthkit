// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

// graph2otel a9f64b76 pstncalls and directroutingcalls count one addition
// per updated label set. A cumulative reader also exports untouched series.
func TestGraph2otelPSTNFreshHandoffs(t *testing.T) {
	const (
		usage   = "teams.pstn_calls"
		routing = "teams.direct_routing_calls"
	)
	reg := Catalog()
	// Two usage routes and two trunks let a later poll update only a subset
	// of the series. Model a small phone desk at its busy hour.
	tenant := strings.Replace(authoredVoiceTenant, "phone_count: 3", "phone_count: 4", 1)
	bp := loadGraph2otelCase(t, reg, "voice-resume", "", tenant+`      trunks:
        - {name: Primary, site: North, fqdn: primary.example.org}
        - {name: Secondary, site: North, fqdn: secondary.example.org}
    voice:
      numbers:
        - {site: North, slot: 1, route: calling_plan, subscriber: 1}
        - {site: North, slot: 2, route: direct_routing, subscriber: 2}
        - {site: North, slot: 3, route: operator_connect, subscriber: 3}
    teams_call_workload: {offered_inbound_per_busy_hour: 36, service_inbound_share: 0}
    teams_pstn: {enabled: true}
    selfobs_collectors: {enabled: true}
    selfobs_exporter: {enabled: true}
`)
	r, take := newGraph2otelWireCapture(t, reg)
	if err := r.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	type series struct{ source, a, b, c string }
	previous := map[series]float64{}
	lastVolume, rows, totals := map[string]float64{}, map[string]float64{usage: 0, routing: 0}, map[string]float64{}
	partial := map[string]bool{}
	var seconds float64
	var ratios map[string]float64
	// Resume off-grid and again on a scheduled tick. At +5m the safety
	// lag excludes every ordinary call, but both reports have counters.
	for _, minute := range []int{0, 1, 2, 3, 5, 9, 10, 15, 20, 25, 30, 35, 40, 45} {
		muted := minute == 1 || minute == 9
		resume := minute == 2 || minute == 10
		if muted || resume {
			row, err := r.SetGraph2otelArea(t.Context(), bp.Name, "teams-calls-voice", resume)
			if err != nil || !row.Pending {
				t.Fatalf("minute %d: toggle %+v (%v)", minute, row, err)
			}
		}
		at := start.Add(time.Duration(minute) * time.Minute)
		if err := r.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		frames := take()
		if muted {
			continue
		}
		freshLogs := map[string]int{}
		if minute%5 == 0 || resume {
			ratios = map[string]float64{}
		}
		for _, batch := range graph2otelWireLogs(t, frames) {
			for _, row := range batch {
				var source string
				switch row.EventName {
				case "teams.pstn_call":
					source = usage
					seconds += pstnWireAttr(row.Attributes, "duration_seconds").GetDoubleValue()
				case "teams.direct_routing_call":
					source = routing
				case "teams.direct_routing_poll":
					trunk := graph2otelString(row.Attributes, "trunk_fqdn")
					n := pstnWireAttr(row.Attributes, "poll_attempts").GetIntValue()
					good := pstnWireAttr(row.Attributes, "effective_attempts").GetIntValue()
					if _, duplicate := ratios[trunk]; duplicate || n < 1 {
						t.Fatalf("minute %d: unexpected routing summary", minute)
					}
					ratios[trunk] = float64(good) / float64(n)
					continue
				default:
					continue
				}
				freshLogs[source]++
				totals[source]++
				if row.TimeUnixNano <= uint64(at.Add(-15*time.Minute).UnixNano()) {
					rows[source]++
				} else if !resume {
					t.Fatalf("minute %d: unexpected unlagged %s", minute, source)
				}
			}
		}
		current := map[series]float64{}
		volume, records, polls, counts := map[string]float64{}, map[string]float64{}, map[string]float64{}, map[string]float64{}
		gotRatios := map[string]float64{}
		var minutes float64
		for _, m := range graph2otelWireMetrics(t, frames) {
			if m.Name == "teams.direct_routing.network_effectiveness_ratio" {
				for _, p := range m.GetGauge().GetDataPoints() {
					trunk := graph2otelString(p.Attributes, "trunk_fqdn")
					if _, duplicate := gotRatios[trunk]; duplicate || p.TimeUnixNano != uint64(at.UnixNano()) {
						t.Fatalf("minute %d: duplicate or stale effectiveness", minute)
					}
					gotRatios[trunk] = p.GetAsDouble()
				}
			}
			var lastKey []string
			for _, p := range m.GetSum().GetDataPoints() {
				str := func(key string) string { return graph2otelString(p.Attributes, key) }
				source := str("io.m7kni.exporter.collector.name")
				var k series
				switch m.Name {
				case "graph2otel.ingest.emitted_points":
					if str("signal") == "metric" {
						volume[source] += p.GetAsDouble()
					}
					continue
				case "graph2otel.ingest.source_records":
					records[source] += p.GetAsDouble()
					continue
				case "graph2otel.collection.outcomes":
					polls[source] += p.GetAsDouble()
					continue
				case "teams.pstn.minutes":
					minutes = p.GetAsDouble()
					continue
				case "teams.pstn.calls":
					k = series{usage, str("call_type"), str("connectivity_type"), ""}
				case "teams.direct_routing.calls":
					k = series{routing, str("trunk_fqdn"), str("outcome"), str("sip_class")}
				default:
					continue
				}
				if _, dup := current[k]; dup || p.GetAsDouble() <= 0 || p.TimeUnixNano != uint64(at.UnixNano()) || p.StartTimeUnixNano != uint64(start.UnixNano()) {
					t.Fatalf("minute %d: duplicate or invalid %v", minute, k)
				}
				key := []string{k.a, k.b, k.c}
				if slices.Compare(lastKey, key) >= 0 {
					t.Fatalf("minute %d: %s changed wire order: %v before %v", minute, m.Name, lastKey, key)
				}
				lastKey = key
				current[k] = p.GetAsDouble()
				counts[k.source] += p.GetAsDouble()
			}
		}
		if !maps.Equal(records, rows) || !maps.Equal(counts, totals) || !maps.Equal(ratios, gotRatios) || math.Abs(minutes-seconds/60) > 1e-8 {
			t.Fatalf("minute %d: source rows %v want %v, calls %v want %v, ratios %v want %v, minutes %g want %g", minute, records, rows, counts, totals, gotRatios, ratios, minutes, seconds/60)
		}
		for k, n := range previous {
			if current[k] < n {
				t.Fatalf("minute %d: lost cumulative series %v", minute, k)
			}
		}
		for _, source := range []string{usage, routing} {
			if polls[source] != float64(1+minute/5) || resume && freshLogs[source] != 1 || minute == 5 && freshLogs[source] != 0 {
				t.Fatalf("minute %d: %s polls %g, new rows %d", minute, source, polls[source], freshLogs[source])
			}
			changed, standing := 0, 0
			for k, n := range current {
				if k.source != source {
					continue
				}
				standing++
				if n > previous[k] {
					changed++
				}
			}
			if changed > 0 && changed < standing {
				partial[source] = true
			}
			want := changed
			if source == usage && freshLogs[usage] > 0 {
				want++ // One duration total.
			}
			if source == routing && freshLogs[routing] > 0 {
				if len(ratios) == 0 {
					t.Fatalf("minute %d: missing routing summary", minute)
				}
				want += len(ratios)
			}
			if delta := volume[source] - lastVolume[source]; delta != float64(want) {
				t.Errorf("minute %d: %s metric handoffs = %g, want %d (%d of %d call series changed)", minute, source, delta, want, changed, standing)
			}
		}
		previous, lastVolume = current, volume
	}
	if !partial[usage] || !partial[routing] {
		t.Fatalf("missing partial updates: %v", partial)
	}
}
