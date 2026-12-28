// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"maps"
	"strconv"
	"strings"
	"testing"
	"time"
)

// graph2otel a9f64b76 internal/telemetry/volume.go counts collector offers.
// The cumulative reader can still return a series with no new observation.
type remainingVolume struct {
	metrics, logs, rows, success, empty float64
}

func remainingHandoffs(t *testing.T, frames map[string][][]byte, collector string) remainingVolume {
	t.Helper()
	var v remainingVolume
	for _, m := range graph2otelWireMetrics(t, frames) {
		for _, p := range m.GetSum().GetDataPoints() {
			if graph2otelString(p.Attributes, "io.m7kni.exporter.collector.name") != collector {
				continue
			}
			switch m.Name {
			case "graph2otel.ingest.emitted_points":
				switch graph2otelString(p.Attributes, "signal") {
				case "metric":
					v.metrics += p.GetAsDouble()
				case "log":
					v.logs += p.GetAsDouble()
				}
			case "graph2otel.ingest.source_records":
				v.rows += p.GetAsDouble()
			case "graph2otel.collection.outcomes":
				switch graph2otelString(p.Attributes, "result") {
				case "success":
					v.success += p.GetAsDouble()
				case "empty":
					v.empty += p.GetAsDouble()
				default:
					t.Fatalf("%s: unexpected poll result: %v", collector, p)
				}
			}
		}
	}
	return v
}

func remainingRunner(t *testing.T, family string) func(time.Time) map[string][][]byte {
	t.Helper()
	reg := Catalog()
	bp := loadGraph2otelCase(t, reg, "fresh-offers", "", `    tenant: {id: aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa, user_count: 4}
    `+family+`: {enabled: true}
    selfobs_collectors: {enabled: true}
    selfobs_exporter: {enabled: true}
`)
	r, take := newGraph2otelWireCapture(t, reg)
	if err := r.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	return func(at time.Time) map[string][][]byte {
		t.Helper()
		if err := r.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		return take()
	}
}

func TestGraph2otelRemainingFreshHandoffs(t *testing.T) {
	// discoveryparse counts only terminal tasks, but refreshes all three
	// health gauges on every poll. epmelevationevents groups the current
	// rows by elevation type and result before offering one counter per group.
	for _, tc := range []struct {
		family, collector, counter, label string
		steps                             []time.Duration
	}{
		{"mdca", "mdca.discovery_parse", "mdca.discovery.parse.tasks", "is_success", []time.Duration{0, 10 * time.Minute, time.Hour}},
		{"intune_platform", "intune.epm_elevation_events", "intune.epm_elevation_events.count", "elevation_type", []time.Duration{0, 6 * time.Hour, 24 * time.Hour}},
	} {
		t.Run(tc.family, func(t *testing.T) {
			run := remainingRunner(t, tc.family)
			// The afternoon starts after the hourly parse verdict and the
			// morning maintenance window. Wednesday has two managed elevations.
			start := time.Date(2026, 12, 8, 12, 30, 0, 0, time.UTC)
			totals := map[string]float64{}
			var prior remainingVolume
			var age float64
			for i, elapsed := range tc.steps {
				at := start.Add(elapsed)
				frames := run(at)
				fresh := map[string]bool{}
				rows := 0
				for _, batch := range graph2otelWireLogs(t, frames) {
					for _, row := range batch {
						if row.EventName != tc.collector {
							continue
						}
						rows++
						key := graph2otelString(row.Attributes, tc.label)
						if tc.family == "mdca" {
							if graph2otelString(row.Attributes, "state") != "completed" {
								continue
							}
							key = strconv.FormatBool(pstnWireAttr(row.Attributes, "is_success").GetBoolValue())
						} else if graph2otelString(row.Attributes, "result") != "0" {
							t.Fatal("unexpected elevation result")
						}
						fresh[key] = true
						totals[key]++
					}
				}
				if i == 0 && len(fresh) == 0 || i == 1 && rows != 0 || i == 2 && len(fresh) != 1 {
					t.Fatalf("%s: expected populated, empty, then single-series poll, got %d rows and %v", elapsed, rows, fresh)
				}
				if tc.family == "intune_platform" && (len(totals) != 2 || i == 2 && rows != 2) {
					t.Fatalf("%s: need both cumulative types and two new events on the last poll: %v, %d", elapsed, totals, rows)
				}
				got := map[string]float64{}
				gauges := map[string]float64{}
				for _, m := range graph2otelWireMetrics(t, frames) {
					switch m.Name {
					case tc.counter:
						for _, p := range m.GetSum().GetDataPoints() {
							key := graph2otelString(p.Attributes, tc.label)
							if _, dup := got[key]; dup || p.TimeUnixNano != uint64(at.UnixNano()) {
								t.Fatalf("%s: duplicate or stale %s", elapsed, key)
							}
							got[key] = p.GetAsDouble()
						}
					case "mdca.discovery.parse.last_success.age", "mdca.discovery.parse.transactions", "mdca.discovery.parse.cloud_services":
						points := m.GetGauge().GetDataPoints()
						if len(points) != 1 || points[0].TimeUnixNano != uint64(at.UnixNano()) {
							t.Fatalf("%s: wrong parse gauge %s", elapsed, m.Name)
						}
						gauges[m.Name] = points[0].GetAsDouble()
					}
				}
				sourceRows := rows
				if tc.family == "intune_platform" && i == 0 {
					// The first 30-day report spans 22 weekdays with two events
					// per day. Only the last five workdays fit inside 165 hours.
					if !maps.Equal(totals, map[string]float64{"ManagedElevation": 6, "UnmanagedElevation": 4}) {
						t.Fatalf("unexpected recent elevation events: %v", totals)
					}
					sourceRows = 44
					totals = map[string]float64{"ManagedElevation": 34, "UnmanagedElevation": 10}
				}
				if !maps.Equal(got, totals) {
					t.Fatalf("%s: cumulative counts %v, want %v from the source window", elapsed, got, totals)
				}
				if tc.family == "mdca" {
					current := gauges["mdca.discovery.parse.last_success.age"]
					if len(gauges) != 3 || i == 1 && current != age+600 {
						t.Fatalf("%s: missing refreshed parse health: %v", elapsed, gauges)
					}
					age = current
				}
				v := remainingHandoffs(t, frames, tc.collector)
				if v.logs-prior.logs != float64(rows) || v.rows-prior.rows != float64(sourceRows) || v.success+v.empty != float64(i+1) || v.empty != float64(min(i, 1)) {
					t.Fatalf("%s: volume %+v after %+v, got %d log rows", elapsed, v, prior, rows)
				}
				if delta, want := v.metrics-prior.metrics, len(gauges)+len(fresh); delta != float64(want) {
					t.Errorf("%s: %s metric handoffs = %g, want %d (%d gauges and %d updated series)", elapsed, tc.collector, delta, want, len(gauges), len(fresh))
				}
				prior = v
			}
		})
	}
}

// The endpointanalytics collector only observes categories present in the
// new report. A weekly sample lets a rare restart leave the seven-day window.
func TestGraph2otelAnalyticsFreshHandoffs(t *testing.T) {
	run := remainingRunner(t, "intune_analytics")
	start := time.Date(2027, 3, 9, 12, 30, 0, 0, time.UTC)
	type key struct{ name, label string }
	last := map[key]uint64{}
	var prior remainingVolume
	for week := range 2 {
		at := start.AddDate(0, 0, 7*week)
		frames := run(at)
		var rows, gauges, changed, startupLogs, boots int
		for _, batch := range graph2otelWireLogs(t, frames) {
			for _, row := range batch {
				if row.EventName == "intune.device_startup" {
					startupLogs++
				}
				if strings.HasPrefix(row.EventName, "intune.") {
					rows++
				}
			}
		}
		current := map[key]uint64{}
		for _, m := range graph2otelWireMetrics(t, frames) {
			if !strings.HasPrefix(m.Name, "intune.uxa.") {
				continue
			}
			gauges += len(m.GetGauge().GetDataPoints())
			for _, p := range m.GetHistogram().GetDataPoints() {
				label := "health_state"
				switch m.Name {
				case "intune.uxa.boot_time_ms", "intune.uxa.login_time_ms":
					label = "restart_category"
				case "intune.uxa.device_score":
					label = "category"
				}
				k := key{m.Name, graph2otelString(p.Attributes, label)}
				if k.label == "" || current[k] != 0 || p.Count == 0 || p.Count < last[k] || p.TimeUnixNano != uint64(at.UnixNano()) {
					t.Fatalf("week %d: invalid histogram %v", week, k)
				}
				current[k] = p.Count
				if m.Name == "intune.uxa.boot_time_ms" {
					boots += int(p.Count - last[k])
				}
				if p.Count > last[k] {
					changed++
				}
			}
		}
		for k := range last {
			if current[k] == 0 {
				t.Fatalf("week %d: dropped cumulative histogram %v", week, k)
			}
		}
		v := remainingHandoffs(t, frames, "intune.endpoint_analytics")
		// The histogram covers every boot in the seven-day report, even
		// those too old to forward. Four rollups have no log twin.
		sourceRows := rows + 4 + boots - startupLogs
		if gauges == 0 || changed == 0 || rows == 0 || startupLogs == 0 || boots <= startupLogs || v.logs-prior.logs != float64(rows) || v.rows-prior.rows != float64(sourceRows) || v.success != float64(week+1) {
			t.Fatalf("week %d: incomplete report, %d gauges, %d changed histograms, %d logs, %+v after %+v", week, gauges, changed, rows, v, prior)
		}
		if delta := v.metrics - prior.metrics; delta != float64(gauges+changed) {
			t.Fatalf("week %d: analytics metric handoffs = %g, want %d gauges and %d of %d histograms", week, delta, gauges, changed, len(current))
		}
		if changed < len(current) {
			return
		}
		prior, last = v, current
	}
	t.Fatal("fixture did not exercise a dormant histogram label")
}

// A 30-day elevation report and a seven-day startup report reach this
// exporter on different schedules. A late row still contributes to source
// and lag accounting, but cannot make a valid batch fail at the receiver.
func TestGraph2otelEventHorizon(t *testing.T) {
	for _, tc := range []struct {
		family, event, collector, transport string
		oldAtStart, oldAtHour               int
	}{
		{"intune_platform", "intune.epm_elevation_events", "intune.epm_elevation_events", "report_export", 32, 32},
		{"intune_analytics", "intune.device_startup", "intune.endpoint_analytics", "graph", 2, 4},
	} {
		t.Run(tc.family, func(t *testing.T) {
			run := remainingRunner(t, tc.family)
			start := time.Date(2026, 12, 28, 15, 2, 11, 0, time.UTC)
			var wire, old, lag int
			for _, elapsed := range []time.Duration{0, time.Minute, time.Hour} {
				at := start.Add(elapsed)
				frames := run(at)
				for _, batch := range graph2otelWireLogs(t, frames) {
					for _, row := range batch {
						if row.EventName != tc.event {
							continue
						}
						source := time.Unix(0, int64(row.TimeUnixNano))
						if source.Before(at.Add(-165*time.Hour)) || !source.Before(at) || row.ObservedTimeUnixNano != uint64(at.UnixNano()) {
							t.Fatalf("%s at %s: source %v, observed %d", row.EventName, elapsed, source, row.ObservedTimeUnixNano)
						}
						wire++
					}
				}
				old, lag = 0, 0
				for _, m := range graph2otelWireMetrics(t, frames) {
					switch m.Name {
					case "graph2otel.event.over_horizon":
						for _, p := range m.GetSum().GetDataPoints() {
							if graph2otelString(p.Attributes, entraCollectorKey) != tc.collector {
								continue
							}
							if m.Unit != "{record}" || !m.GetSum().IsMonotonic || graph2otelString(p.Attributes, "ingest_transport") != tc.transport ||
								graph2otelString(p.Attributes, "tenant_id") == "" || len(p.Attributes) != 3 || p.TimeUnixNano != uint64(at.UnixNano()) ||
								p.StartTimeUnixNano != uint64(start.UnixNano()) {
								t.Fatalf("invalid over-horizon counter: %v", p)
							}
							old += int(p.GetAsDouble())
						}
					case "graph2otel.event.lag":
						for _, p := range m.GetHistogram().GetDataPoints() {
							if graph2otelString(p.Attributes, entraCollectorKey) == tc.collector {
								lag += int(p.Count)
							}
						}
					}
				}
				t.Logf("%s: %d delivered, %d over horizon, %d lag observations", elapsed, wire, old, lag)
				if old == 0 || wire == 0 || lag != wire+old {
					t.Fatalf("source event reconciliation failed for %s", tc.event)
				}
				want := tc.oldAtStart
				if elapsed == time.Hour {
					want = tc.oldAtHour
				}
				if old != want {
					t.Fatalf("%s: over horizon %d, want %d", elapsed, old, want)
				}
			}
		})
	}
}
