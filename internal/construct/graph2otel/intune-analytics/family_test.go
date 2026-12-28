// SPDX-License-Identifier: AGPL-3.0-only

package intuneanalytics

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type capture struct {
	common.Emitter
	metrics map[string]otlp.Metric
	logs    map[string][]otlp.LogRecord
}

func (c *capture) Log(transport common.Transport, l otlp.LogRecord) {
	if transport != common.TransportGraph {
		panic("unexpected transport")
	}
	c.logs[l.EventName] = append(c.logs[l.EventName], l)
}
func (c *capture) Metric(m otlp.Metric)             { c.metrics[m.Name] = m }
func (*capture) CollectorInterval(common.Collector) {}

func testWorld(t *testing.T, count int) *common.World {
	t.Helper()
	w, err := common.NewWorld("analytics-proof", common.TenantConfig{UserCount: &count})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func runPoll(t *testing.T, f common.Family, w *common.World, now time.Time) *capture {
	t.Helper()
	out := &capture{metrics: map[string]otlp.Metric{}, logs: map[string][]otlp.LogRecord{}}
	if err := f.Emit(t.Context(), &common.Tick{World: w, Now: now, Emitter: out}); err != nil {
		t.Fatal(err)
	}
	return out
}

func sharedRoster(t *testing.T, w *common.World) []devicefacts.Device {
	t.Helper()
	roster, err := devicefacts.NewRoster(w, len(w.Users))
	if err != nil {
		t.Fatal(err)
	}
	return roster
}

func bindAnalytics(t *testing.T, w *common.World, roster []devicefacts.Device) common.Family {
	t.Helper()
	f, err := (Config{Enabled: true}).BuildWithRoster(w, roster)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestEndpointAnalyticsRejectsForeignRosterWithMatchingPlacement(t *testing.T) {
	local := testWorld(t, 160)
	foreign := matchingPlacementTenant(t, 160)
	localRows, foreignRows := sharedRoster(t, local), sharedRoster(t, foreign)
	for i, row := range localRows {
		other := foreignRows[i]
		if row.UserID != other.UserID || row.SiteID != other.SiteID || row.Name != other.Name || row.IntuneID == other.IntuneID {
			t.Fatal("test requires matching placement and distinct tenant device keys")
		}
	}
	// A single foreign key in an otherwise local roster must also fail closed.
	mixed := slices.Clone(localRows)
	mixed[0].IntuneID = foreignRows[0].IntuneID
	// The whole canonical row is the contract, not only the managed key.
	renamed, foreignDefender := slices.Clone(localRows), slices.Clone(localRows)
	renamed[0].Name = "renamed-device"
	foreignDefender[0].DefenderID = foreignRows[0].DefenderID
	for _, tc := range []struct {
		name string
		rows []devicefacts.Device
	}{{"foreign roster", foreignRows}, {"mixed roster", mixed}, {"renamed device", renamed}, {"foreign Defender ID", foreignDefender}} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := (Config{Enabled: true}).BuildWithRoster(local, tc.rows)
			if err == nil && f.Emit != nil {
				poll := runPoll(t, f, local, time.Date(2026, 1, 6, 12, 0, 0, 0, time.UTC))
				for _, row := range poll.logs["intune.device_endpoint_analytics"] {
					if slices.ContainsFunc(foreignRows, func(d devicefacts.Device) bool { return row.Attrs["id"] == string(d.IntuneID) }) {
						t.Fatal("projected a foreign managed-device ID under the local tenant")
					}
				}
			}
			if err == nil || f.Emit != nil || len(f.Collectors)+len(f.Signals) != 0 {
				t.Fatal("expected explicit rejection without a registered family")
			}
		})
	}
}

func matchingPlacementTenant(t *testing.T, count int) *common.World {
	t.Helper()
	w, err := common.NewWorld("analytics-proof", common.TenantConfig{ID: "00000000-0000-4000-8000-000000000015", UserCount: &count})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestEndpointAnalyticsSharedRosterJoin(t *testing.T) {
	w := testWorld(t, 160)
	roster := sharedRoster(t, w)
	now := time.Date(2026, 1, 6, 12, 0, 0, 0, time.UTC)
	base := runPoll(t, bindAnalytics(t, w, roster), w, now)
	processes := base.logs["intune.device_startup_process"]
	if len(processes) == 0 {
		t.Fatal("fixture has no measured startup processes")
	}
	original := processes[0].Attrs["device_id"].(string)
	i := slices.IndexFunc(roster, func(d devicefacts.Device) bool { return string(d.IntuneID) == original })
	if i < 0 {
		t.Fatal("fixture process does not point to a roster member")
	}
	other := matchingPlacementTenant(t, len(w.Users))
	changed := sharedRoster(t, other)
	ids := make(map[string]string, len(changed))
	for j, device := range roster {
		ids[string(device.IntuneID)] = string(changed[j].IntuneID)
	}
	actual := runPoll(t, bindAnalytics(t, other, changed), other, now)
	if !reflect.DeepEqual(base.metrics, actual.metrics) {
		t.Error("identity-only change altered the metric census, dimensions or values")
	}
	for _, pair := range []struct{ event, key string }{
		{"device_endpoint_analytics", "id"}, {"device_work_from_anywhere", "id"},
		{"device_startup_process", "device_id"}, {"device_startup", "device_id"},
		{"device_app_health", "device_id"}, {"device_battery_health", "device_id"}, {"device_resource_performance", "device_id"},
	} {
		t.Run(pair.event, func(t *testing.T) {
			oldRows, newRows := base.logs["intune."+pair.event], actual.logs["intune."+pair.event]
			if len(oldRows) != len(newRows) {
				t.Fatalf("changed census: got %d rows, want %d", len(newRows), len(oldRows))
			}
			matched := 0
			otherKey := "id"
			if pair.key == "id" {
				otherKey = "device_id"
			}
			for j, row := range oldRows {
				oldID, _ := row.Attrs[pair.key].(string)
				want, ok := ids[oldID]
				if !ok || want == oldID {
					t.Fatalf("row %d does not identify a device from its own tenant", j)
				}
				if oldID == original {
					matched++
				}
				if _, exists := newRows[j].Attrs[otherKey]; exists {
					t.Errorf("row %d included unsupported identity alias %s", j, otherKey)
				}
				row.Attrs = maps.Clone(row.Attrs)
				row.Attrs[pair.key] = want
				if !reflect.DeepEqual(row, newRows[j]) {
					t.Errorf("row %d did not preserve all non-identity evidence (or used the wrong ID)", j)
				}
			}
			if matched == 0 {
				t.Fatal("fixture provided no row for the selected measured device")
			}
		})
	}
	if !reflect.DeepEqual(base.logs["intune.app_health"], actual.logs["intune.app_health"]) {
		t.Error("tenant application reports changed or gained an endpoint identity")
	}
	// Input order is not census order. Reordering must not reseed profiles.
	slices.Reverse(changed)
	reordered := runPoll(t, bindAnalytics(t, other, changed), other, now)
	if !reflect.DeepEqual(actual, reordered) {
		t.Error("roster order changed the report")
	}

	unbound, err := (Config{Enabled: true}).Build()
	if err != nil {
		t.Fatal(err)
	}
	if p := runPoll(t, unbound, w, now); len(p.logs)+len(p.metrics) != 0 {
		t.Error("unbound family emitted product signals")
	}
	selected := runPoll(t, bindAnalytics(t, w, []devicefacts.Device{roster[i]}), w, now)
	scores := selected.logs["intune.device_endpoint_analytics"]
	want := slices.IndexFunc(base.logs["intune.device_endpoint_analytics"], func(l otlp.LogRecord) bool {
		return l.Attrs["id"] == original
	})
	if len(scores) != 1 || want < 0 || !reflect.DeepEqual(scores[0], base.logs["intune.device_endpoint_analytics"][want]) {
		t.Error("single-device selection fabricated other devices or changed the selected profile")
	}
	emptyFamily := bindAnalytics(t, w, nil)
	for _, at := range []time.Time{now, now.Add(time.Minute)} {
		empty := runPoll(t, emptyFamily, w, at)
		if len(empty.logs) != 0 || len(empty.metrics["intune.uxa.device_count"].Numbers) != 0 {
			t.Error("empty roster fabricated an endpoint population")
		}
		if len(empty.metrics["intune.uxa.baseline_score"].Numbers) != 1 || len(empty.metrics["intune.uxa.anomaly_count"].Numbers) != 4 {
			t.Error("empty roster lost its tenant baseline or anomaly gauges")
		}
	}
	foreign := &capture{logs: map[string][]otlp.LogRecord{}, metrics: map[string]otlp.Metric{}}
	if err := bindAnalytics(t, w, roster).Emit(t.Context(), &common.Tick{World: other, Now: now, Emitter: foreign}); err == nil || len(foreign.logs)+len(foreign.metrics) != 0 {
		t.Error("bound roster was not isolated from another tenant's tick")
	}
}

func TestEndpointAnalyticsSnapshotContract(t *testing.T) {
	off, err := (Config{}).Build()
	if err != nil || off.Emit != nil || len(off.Collectors)+len(off.Signals) != 0 {
		t.Fatalf("disabled family registered output: %+v, %v", off, err)
	}
	w := testWorld(t, 160)
	f := bindAnalytics(t, w, sharedRoster(t, w))
	if !slices.Equal(f.Collectors, []common.Collector{{Name: "intune.endpoint_analytics", Transport: common.TransportGraph, Interval: time.Hour}}) ||
		!slices.Contains(f.Signals, core.OTLPMetrics) {
		t.Fatalf("unexpected registration: %+v", f)
	}
	now := time.Date(2026, 1, 6, 12, 0, 0, 0, time.UTC)
	first := runPoll(t, f, w, now)
	// Names, units and keys are native OTLP, not the Prometheus catalogue aliases.
	metricKeys := map[string]string{
		"anomaly_count":                           "gauge {anomaly} anomaly_severity",
		"app_crash_count":                         "gauge {crash} app_name",
		"app_health.active_device_count":          "gauge {device} os_version",
		"app_health.device_count":                 "gauge {device} health_state",
		"app_health.mean_time_to_failure_minutes": "gauge min os_version",
		"app_health.os_version_score":             "gauge {score} health_state os_version",
		"baseline_score":                          "gauge {score} baseline_name is_built_in",
		"battery_health.device_count":             "gauge {device} health_state",
		"battery_health_score":                    "histogram {score} health_state",
		"boot_time_ms":                            "histogram ms restart_category",
		"device_count":                            "gauge {device} health_state",
		"device_score":                            "histogram {score} category",
		"login_time_ms":                           "histogram ms restart_category",
		"model_device_count":                      "gauge {device} health_state manufacturer model",
		"model_score":                             "gauge {score} category health_state manufacturer model",
		"resource_performance.device_count":       "gauge {device} health_state",
		"resource_performance_score":              "histogram {score} health_state",
		"work_from_anywhere.device_count":         "gauge {device} health_state upgrade_eligibility",
	}
	if len(first.metrics) != len(metricKeys) {
		t.Errorf("got metrics %v, want %d Endpoint Analytics instruments", slices.Sorted(maps.Keys(first.metrics)), len(metricKeys))
	}
	for name, contract := range metricKeys {
		m, ok := first.metrics["intune.uxa."+name]
		if !ok {
			t.Errorf("missing metric %q", name)
			continue
		}
		want := strings.Fields(contract)
		keys := func(attrs map[string]any) {
			t.Helper()
			if !slices.Equal(slices.Sorted(maps.Keys(attrs)), want[2:]) {
				t.Errorf("%s attributes: %v, want %v", name, attrs, want[2:])
			}
			for k, v := range attrs {
				if s, ok := v.(string); !ok || s == "" {
					t.Errorf("%s has invalid %s=%v", name, k, v)
				}
			}
		}
		if m.Unit != want[1] {
			t.Errorf("%s unit = %s, want %s", name, m.Unit, want[1])
		}
		if want[0] == "gauge" {
			if m.Kind != otlp.MetricGauge || len(m.Numbers) == 0 {
				t.Fatalf("%s not a populated gauge", name)
			}
			for _, p := range m.Numbers {
				keys(p.Attrs)
				if !p.Time.Equal(now) || !p.Start.IsZero() {
					t.Errorf("%s gauge times = %v / %v", name, p.Time, p.Start)
				}
			}
		} else {
			if m.Kind != otlp.MetricHistogram || m.Temporality != otlp.TemporalityCumulative || len(m.Histograms) == 0 {
				t.Fatalf("%s not a populated cumulative histogram", name)
			}
			for _, p := range m.Histograms {
				keys(p.Attrs)
				var count uint64
				for _, c := range p.BucketCounts {
					count += c
				}
				if !p.Time.Equal(now) || p.Start.IsZero() || count != p.Count || count == 0 || len(p.BucketCounts) != len(p.Bounds)+1 {
					t.Errorf("%s malformed histogram: %+v", name, p)
				}
			}
		}
	}
	wantLogs := strings.Fields("app_health device_app_health device_battery_health device_endpoint_analytics device_resource_performance device_startup device_startup_process device_work_from_anywhere")
	if len(first.logs) != len(wantLogs) || !slices.Contains(f.Signals, core.OTLPLogs) {
		t.Errorf("unexpected logs: %v", slices.Sorted(maps.Keys(first.logs)))
	}
	for _, event := range wantLogs {
		rows := first.logs["intune."+event]
		if len(rows) == 0 {
			t.Errorf("missing event %s", event)
		}
		for _, l := range rows {
			if event == "device_startup" && (l.Time.IsZero() || !l.Time.Before(now)) || event != "device_startup" && !l.Time.IsZero() {
				t.Errorf("%s has wrong source time: %v", event, l.Time)
			}
			for k, v := range l.Attrs {
				if s, ok := v.(string); !ok || s == "" || s == "-1" || s == "2147483647" {
					t.Errorf("%s has invalid %s=%v", event, k, v)
				}
			}
		}
	}
	at := now.Add(time.Hour - time.Second)
	middle := runPoll(t, f, w, at)
	if len(middle.logs) != 0 {
		t.Error("logs repeated before the next hourly poll")
	}
	for name, m := range first.metrics {
		if m.Kind != otlp.MetricGauge {
			if _, ok := middle.metrics[name]; ok {
				t.Errorf("%s repeated between source polls", name)
			}
			continue
		}
		m.Numbers = slices.Clone(m.Numbers)
		for i := range m.Numbers {
			m.Numbers[i].Time = at
		}
		if !reflect.DeepEqual(m, middle.metrics[name]) {
			t.Errorf("%s lost its standing value or current timestamp", name)
		}
	}
	if again := runPoll(t, f, w, at); len(again.metrics)+len(again.logs) != 0 {
		t.Error("duplicate observation at the same instant")
	}
	second := runPoll(t, f, w, now.Add(time.Hour))
	if len(second.metrics) != len(metricKeys) || !reflect.DeepEqual(first.logs, second.logs) {
		t.Error("same report was not fully repeated on the next poll")
	}
	for name, m := range first.metrics {
		next := second.metrics[name].Histograms
		if len(next) != len(m.Histograms) {
			t.Errorf("%s changed histogram series without a new source report", name)
			continue
		}
		for i, a := range m.Histograms {
			b := next[i]
			if b.Count != 2*a.Count || b.Sum != 2*a.Sum || !b.Start.Equal(a.Start) || !b.Time.Equal(now.Add(time.Hour)) {
				t.Errorf("%s did not accumulate the second snapshot", name)
			}
		}
	}
	third := runPoll(t, f, w, now.Add(24*time.Hour))
	if reflect.DeepEqual(second.logs["intune.device_startup"], third.logs["intune.device_startup"]) {
		t.Error("next report day did not refresh the rolling startup history")
	}
}

func TestEndpointAnalyticsCohortsReconcile(t *testing.T) {
	w := testWorld(t, 1800) // Above the pilot limit even after non-Windows users are excluded.
	roster := sharedRoster(t, w)
	f := bindAnalytics(t, w, roster)
	p := runPoll(t, f, w, time.Date(2026, 1, 6, 12, 0, 0, 0, time.UTC))
	devices := map[string]map[string]any{}
	for _, row := range p.logs["intune.device_endpoint_analytics"] {
		id, _ := row.Attrs["id"].(string)
		if id == "" || devices[id] != nil {
			t.Fatalf("missing or duplicate Endpoint Analytics device identity: %q", id)
		}
		devices[id] = row.Attrs
	}
	if len(devices) != 1024 {
		t.Fatalf("large estate returned %d devices, want 1024-device pilot", len(devices))
	}
	// The pilot takes the first 1,024 Windows devices in census order. A
	// same-sized sample that includes a Mac or skips an early laptop is wrong.
	selected := 0
	for i, d := range roster {
		want := selected < 1024 && devicefacts.CohortAt(w.Seed, i).IsWindows()
		if _, reported := devices[string(d.IntuneID)]; reported != want {
			t.Fatalf("unexpected pilot membership at census ordinal %d", i)
		}
		if want {
			selected++
		}
	}
	stateCounts := map[string]map[string]int{}
	for event, rows := range p.logs {
		stateCounts[event] = map[string]int{}
		for _, row := range rows {
			if event == "intune.app_health" {
				continue
			}
			idKey := "device_id"
			if event == "intune.device_endpoint_analytics" || event == "intune.device_work_from_anywhere" {
				idKey = "id"
			}
			id, _ := row.Attrs[idKey].(string)
			if devices[id] == nil {
				t.Fatalf("%s has no device twin to join, ID %q", event, id)
			}
			if name, ok := row.Attrs["device_name"]; ok && name != devices[id]["device_name"] {
				t.Errorf("%s device name does not join", event)
			}
			if state, ok := row.Attrs["health_state"].(string); ok {
				key := state
				if event == "intune.device_work_from_anywhere" {
					elig, _ := row.Attrs["upgrade_eligibility"].(string)
					key += "/" + elig
				}
				stateCounts[event][key]++
			}
		}
	}
	for instrument, event := range map[string]string{
		"device_count": "device_endpoint_analytics", "battery_health.device_count": "device_battery_health",
		"resource_performance.device_count": "device_resource_performance", "app_health.device_count": "device_app_health",
		"work_from_anywhere.device_count": "device_work_from_anywhere",
	} {
		actual := map[string]int{}
		for _, point := range p.metrics["intune.uxa."+instrument].Numbers {
			key := point.Attrs["health_state"].(string)
			if e, ok := point.Attrs["upgrade_eligibility"].(string); ok {
				key += "/" + e
			}
			if _, exists := actual[key]; exists {
				t.Errorf("%s duplicates gauge group %s", instrument, key)
			}
			actual[key] = int(point.Value)
		}
		if !maps.Equal(actual, stateCounts["intune."+event]) {
			t.Errorf("%s gauges = %v, log population = %v", instrument, actual, stateCounts["intune."+event])
		}
	}
	insufficientN := stateCounts["intune.device_endpoint_analytics"]["insufficient_data"]
	if insufficientN == 0 || insufficientN == len(devices) {
		t.Fatalf("fixture needs both measured and insufficient-data devices")
	}
	for _, a := range devices {
		score, reported := a["endpoint_analytics_score"]
		if a["health_state"] == "insufficient_data" && reported || a["health_state"] != "insufficient_data" && (!reported || score == "0") {
			t.Errorf("absent or measured score misrepresented: %v", a)
		}
	}
	for _, event := range []string{"device_app_health", "device_startup_process", "device_startup"} {
		for _, row := range p.logs["intune."+event] {
			if devices[row.Attrs["device_id"].(string)]["health_state"] == "insufficient_data" {
				t.Errorf("%s asserted an observation for an unassessed device", event)
			}
		}
	}
	for _, row := range p.logs["intune.device_work_from_anywhere"] {
		for key := range row.Attrs {
			if strings.HasSuffix(key, "_check_failed") {
				t.Errorf("simulated cohort has no failed readiness check; got %s", key)
			}
		}
		if row.Attrs["upgrade_eligibility"] == "unknown" {
			for _, key := range []string{"work_from_anywhere_score", "windows_score", "cloud_management_score", "cloud_identity_score", "cloud_provisioning_score"} {
				if _, exists := row.Attrs[key]; exists {
					t.Errorf("unassessed readiness emitted %s", key)
				}
			}
		}
	}
	if points := p.metrics["intune.uxa.app_health.active_device_count"].Numbers; len(points) != 1 || points[0].Value != float64(len(devices)-insufficientN) {
		t.Errorf("OS active device count double counted apps or included unassessed devices: %v", points)
	}
	num := func(a map[string]any, key string) int {
		t.Helper()
		s, _ := a[key].(string)
		v, err := strconv.Atoi(s)
		if err != nil {
			t.Fatalf("invalid numeric metadata %s=%#v", key, a[key])
		}
		return v
	}
	appCrashes := map[string]int{}
	appTotal, deviceTotal, noFailures := 0, 0, 0
	for _, l := range p.logs["intune.app_health"] {
		crashes := num(l.Attrs, "app_crash_count")
		appCrashes[strings.ToLower(l.Attrs["app_name"].(string))] = crashes
		appTotal += crashes
	}
	for _, l := range p.logs["intune.device_app_health"] {
		crashes, hangs := num(l.Attrs, "app_crash_count"), num(l.Attrs, "app_hang_count")
		deviceTotal += crashes
		_, hasMTTF := l.Attrs["mean_time_to_failure_minutes"]
		if crashes+hangs == 0 {
			noFailures++
			if hasMTTF || l.Severity != otlp.SeverityInfo {
				t.Errorf("healthy app twin has a failure time or WARN severity: %v", l)
			}
		} else if !hasMTTF || l.Severity != otlp.SeverityWarn {
			t.Errorf("failure twin is missing MTTF or WARN severity: %v", l)
		}
	}
	gaugeCrashes := map[string]int{}
	for _, g := range p.metrics["intune.uxa.app_crash_count"].Numbers {
		gaugeCrashes[g.Attrs["app_name"].(string)] = int(g.Value)
	}
	if appTotal == 0 || appTotal != deviceTotal || noFailures == 0 || !maps.Equal(gaugeCrashes, appCrashes) {
		t.Errorf("crash rollups disagree: apps=%v, gauges=%v, devices=%d, failure-free=%d", appCrashes, gaugeCrashes, deviceTotal, noFailures)
	}
	startup := p.logs["intune.device_startup"]
	if len(startup) != 2*(len(devices)-insufficientN) {
		t.Errorf("week contains %d startup observations for %d assessed laptops", len(startup), len(devices)-insufficientN)
	}
	for name, timeKey := range map[string]string{"boot_time_ms": "total_boot_time_ms", "login_time_ms": "total_login_time_ms"} {
		sums, counts := map[string]int{}, map[string]int{}
		for _, l := range startup {
			category := l.Attrs["restart_category"].(string)
			if _, ok := l.Attrs[timeKey]; ok {
				sums[category] += num(l.Attrs, timeKey)
				counts[category]++
			}
		}
		points := p.metrics["intune.uxa."+name].Histograms
		if len(points) != len(counts) {
			t.Errorf("%s histogram missing startup groups", name)
		}
		for _, point := range points {
			category := point.Attrs["restart_category"].(string)
			if point.Count != uint64(counts[category]) || point.Sum != float64(sums[category]) {
				t.Errorf("%s %s did not summarize the startup twins", name, category)
			}
		}
	}
}
