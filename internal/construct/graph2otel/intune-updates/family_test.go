// SPDX-License-Identifier: AGPL-3.0-only

package intuneupdates

import (
	"context"
	"maps"
	"reflect"
	"slices"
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
	metrics    map[string]otlp.Metric
	logs       map[string][]otlp.LogRecord
	transports map[string]common.Transport
	intervals  map[string]common.Collector
}

func newCapture() *capture {
	return &capture{metrics: map[string]otlp.Metric{}, logs: map[string][]otlp.LogRecord{}, transports: map[string]common.Transport{}, intervals: map[string]common.Collector{}}
}

func (c *capture) Metric(m otlp.Metric) { c.metrics[m.Name] = m }
func (c *capture) Log(v common.Transport, l otlp.LogRecord) {
	c.logs[l.EventName] = append(c.logs[l.EventName], l)
	c.transports[l.EventName] = v
}
func (c *capture) CollectorInterval(v common.Collector) { c.intervals[v.Name] = v }

func TestBuildRemainsRegistrationOnly(t *testing.T) {
	f, err := (Config{Enabled: true}).Build()
	if err != nil {
		t.Fatal(err)
	}
	want := common.Collector{Name: "intune.autopilot", Transport: common.TransportGraph, Interval: 30 * time.Minute}
	if !slices.Equal(f.Collectors, []common.Collector{want}) || !slices.Equal(f.Signals, []core.SignalClass{core.OTLPMetrics}) {
		t.Errorf("ordinary Build changed the legacy registration: %v, %v", f.Collectors, f.Signals)
	}
	if f.AccountPolls != nil || f.AfterPolls != nil {
		t.Error("ordinary Build installed a passive poll callback")
	}
	c := emitAt(t, f, testWorld(t), time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC))
	if len(c.metrics) != 0 || len(c.logs) != 0 || !maps.Equal(c.intervals, map[string]common.Collector{want.Name: want}) {
		t.Error("ordinary Build must only emit the legacy expected interval")
	}
}

func TestPinnedPollInventory(t *testing.T) {
	f, err := (Config{}).BuildWithRoster(nil, nil)
	if err != nil || f.Emit != nil || len(f.Collectors) != 0 || len(f.Signals) != 0 {
		t.Fatal("disabled projection registered output")
	}
	w := testWorld(t)
	f = buildFullProjection(t, w)
	if !slices.Contains(f.Signals, core.OTLPLogs) || !slices.Contains(f.Signals, core.OTLPMetrics) {
		t.Error("family must declare both native OTLP lanes")
	}
	wantPolls := map[string]time.Duration{
		"intune.autopilot": 30 * time.Minute, "intune.updates": 30 * time.Minute, "intune.windows_updates": time.Hour,
		"intune.autopilot_events":     20 * time.Minute,
		"intune.autopilot_deployment": 6 * time.Hour, "intune.autopilot_deployment_apps": 6 * time.Hour,
		"intune.autopilot_deployment_scripts": 6 * time.Hour, "intune.feature_update_devices": 6 * time.Hour,
		"intune.feature_update_summary": 6 * time.Hour, "intune.quality_update_summary": 6 * time.Hour, "intune.driver_update_summary": 6 * time.Hour,
	}
	if len(f.Collectors) != len(wantPolls) {
		t.Errorf("registered %d collectors, want %d", len(f.Collectors), len(wantPolls))
	}
	names := map[string]bool{}
	for _, c := range f.Collectors {
		wantT := common.TransportGraph
		if c.Interval == 6*time.Hour {
			wantT = common.TransportReportExport
		}
		if names[c.Name] || wantPolls[c.Name] != c.Interval || c.Transport != wantT {
			t.Errorf("wrong collector metadata: %+v", c)
		}
		names[c.Name] = true
	}

	// The catalogue describes native instruments, not the receiver's Prometheus projections.
	want := map[string]string{
		"intune.autopilot.devices":                       "{device} enrollment_state group_tag",
		"intune.autopilot.profile.assignments":           "{assignment} profile_name",
		"intune.autopilot.profile.count":                 "{profile} device_type preprovisioning_allowed",
		"intune.autopilot.profile.esp_timeout_minutes":   "min profile_name",
		"intune.autopilot.profile.setting":               "1 profile_name setting",
		"intune.autopilot.stale_contact.count":           "{device} group_tag",
		"intune.autopilot.sync_age_seconds":              "s",
		"intune.autopilot.sync_status":                   "1 sync_status",
		"intune.autopilot_deployment.deployments":        "{device} deployment_status",
		"intune.autopilot_deployment_apps.installs":      "{app} policy_install_status",
		"intune.autopilot_deployment_scripts.executions": "{script} policy_install_status",
		"intune.driver_update_summary.devices":           "{device} policy_id policy_name update_deployment_state",
		"intune.feature_update_devices.alerts":           "{device} latest_alert_message policy_name",
		"intune.feature_update_devices.states":           "{device} aggregate_state policy_name",
		"intune.feature_update_devices.update_status":    "{device} device_update_status policy_name",
		"intune.feature_update_summary.devices":          "{device} feature_update_version policy_id policy_name update_deployment_state",
		"intune.quality_update_summary.devices":          "{device} expedite_release_date policy_id policy_name update_deployment_state",
		"intune.driver_update.pending_approval":          "{update} profile_name",
		"intune.driver_update.sync_staleness_seconds":    "s profile_name",
		"intune.feature_update_profile.eol_target":       "s feature_update_version profile_name",
		"intune.quality_update_config.count":             "{resource} resource_type",
		"intune.update_ring.pause_expiry_seconds":        "s ring_name update_type",
		"intune.update_ring.pause_state":                 "1 ring_name update_type",
		"intune.update_ring.rollback_active":             "1 ring_name update_type",
		"intune.update_ring.status":                      "{device} ring_name state",
		"intune.windows_updates.deployments":             "{deployment} catalog_entry_type deployment_effective_state deployment_requested_state",
		"intune.windows_updates.update_policies":         "{policy} update_category",
	}
	seen := map[string]bool{}
	logKeys := map[string]map[string]bool{}
	start := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	for day := range 32 {
		now := start.AddDate(0, 0, day)
		c := emitAt(t, f, w, now)
		if len(c.intervals) != len(wantPolls) {
			t.Fatalf("interval registry: got %d, want %d", len(c.intervals), len(wantPolls))
		}
		for name, logs := range c.logs {
			if logKeys[name] == nil {
				logKeys[name] = map[string]bool{}
			}
			for _, row := range logs {
				assertLogTypes(t, row)
				for key := range row.Attrs {
					logKeys[name][key] = true
				}
			}
		}
		for name, m := range c.metrics {
			dim := strings.Fields(want[name])
			if len(dim) == 0 {
				t.Fatalf("out-of-scope metric %s", name)
			}
			if m.Kind != otlp.MetricGauge || m.Unit != dim[0] || len(m.Numbers) == 0 {
				t.Fatalf("%s: wrong descriptor or empty point set", name)
			}
			for _, p := range m.Numbers {
				if !p.Time.Equal(now) || !p.Start.IsZero() || !slices.Equal(slices.Sorted(maps.Keys(p.Attrs)), dim[1:]) {
					t.Errorf("%s: wrong point time or keys: %+v", name, p)
				}
				for _, v := range p.Attrs {
					if s, ok := v.(string); !ok || s == "" {
						t.Errorf("%s: invalid dimension %v", name, v)
					}
				}
			}
			seen[name] = true
		}
	}
	for name, shape := range logShapes {
		if name == "intune.autopilot_event" {
			continue
		} // Covered by the source-window probe.
		if len(logKeys[name]) != len(strings.Fields(shape)) {
			t.Errorf("missing typed log witnesses for %s: saw %v", name, logKeys[name])
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("missing metric %s", name)
		}
	}
}

func TestSnapshotTwinsAndCadence(t *testing.T) {
	w := testWorld(t)
	f := buildFullProjection(t, w)
	start := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	first := emitAt(t, f, w, start)
	if len(first.logs["intune.feature_update_device"]) == 0 {
		t.Fatal("no feature update device snapshots")
	}
	for _, step := range []struct {
		elapsed                   time.Duration
		halfHour, hourly, reports bool
	}{
		{time.Minute, false, false, false}, {29 * time.Minute, false, false, false}, {30 * time.Minute, true, false, false},
		{time.Hour, true, true, false}, {6 * time.Hour, true, true, true},
	} {
		c := emitAt(t, f, w, start.Add(step.elapsed))
		for _, name := range []string{"intune.autopilot.devices", "intune.windows_updates.update_policies", "intune.feature_update_devices.states"} {
			want := first.metrics[name]
			want.Numbers = slices.Clone(want.Numbers)
			for i := range want.Numbers {
				want.Numbers[i].Time = start.Add(step.elapsed)
			}
			if len(want.Numbers) == 0 || !reflect.DeepEqual(c.metrics[name], want) {
				t.Errorf("%s lost its standing snapshot at %v", name, step.elapsed)
			}
		}
		var wantAge float64
		if step.halfHour {
			wantAge = step.elapsed.Seconds()
		}
		age := c.metrics["intune.driver_update.sync_staleness_seconds"].Numbers
		if len(age) != 1 || age[0].Value != wantAge ||
			(len(c.logs["intune.windows_update_policy"]) > 0) != step.hourly ||
			(len(c.logs["intune.feature_update_device"]) > 0) != step.reports {
			t.Errorf("incorrect poll cadence at %v", step.elapsed)
		}
		if step.reports && !reflect.DeepEqual(first.logs["intune.feature_update_device"], c.logs["intune.feature_update_device"]) {
			t.Error("unchanged feature device facts did not repeat on the next report")
		}
	}
	if again := emitAt(t, f, w, start.Add(6*time.Hour)); len(again.metrics)+len(again.logs) != 0 {
		t.Error("duplicate observation at the same instant")
	}
	wantUPN := map[string]bool{}
	for _, u := range w.Users {
		wantUPN[u.UPN] = true
	}
	devices := map[string]otlp.LogRecord{}
	rows := first.logs["intune.feature_update_device"]
	for _, l := range rows {
		assertSnapshot(t, first, l, common.TransportReportExport)
		a := l.Attrs
		id, ok := a["device_id"].(string)
		upn, _ := a["upn"].(string)
		if !ok || common.CanonicalTenantID(id) != id || devices[id].EventName != "" || !wantUPN[upn] {
			t.Fatalf("invalid device identity in snapshot")
		}
		devices[id] = l
		if a["latest_alert_message"] != "0" || (a["aggregate_state"] == "Success") != (l.Severity == otlp.SeverityInfo) {
			t.Errorf("unexpected feature update state or severity: %+v", l)
		}
	}
	for i, d := range roster(t, w, len(w.Users)) {
		_, reported := devices[string(d.IntuneID)]
		if reported != devicefacts.CohortAt(w.Seed, i).IsWindows() {
			t.Fatalf("feature update membership disagrees with the Windows census at ordinal %d", i)
		}
	}
	for _, m := range []string{"intune.autopilot.devices", "intune.update_ring.status", "intune.feature_update_summary.devices", "intune.quality_update_summary.devices", "intune.driver_update_summary.devices", "intune.feature_update_devices.states", "intune.feature_update_devices.update_status", "intune.feature_update_devices.alerts"} {
		if got := total(first.metrics[m]); got != float64(len(rows)) {
			t.Errorf("%s reports %v devices, want %d", m, got, len(rows))
		}
	}
	deployments := first.logs["intune.autopilot_deployment"]
	if len(deployments) == 0 || len(deployments) >= len(rows) {
		t.Fatal("preparation reports must be a recent subset of the device roster")
	}
	prepared := map[any]bool{}
	for _, l := range deployments {
		assertSnapshot(t, first, l, common.TransportReportExport)
		a := l.Attrs
		d := devices[a["device_id"].(string)]
		if d.Attrs["device_name"] != a["device_name"] || d.Attrs["upn"] != a["upn"] {
			t.Error("deployment did not join feature device")
		}
		if _, ok := a["deployment_duration_seconds"].(string); !ok {
			t.Error("report duration must be a raw string")
		}
		if (a["result_code"] == "0") != (l.Severity == otlp.SeverityInfo) {
			t.Error("deployment severity does not follow result code")
		}
		prepared[a["device_id"]] = true
	}
	for name, metric := range map[string]string{
		"intune.autopilot_deployment": "intune.autopilot_deployment.deployments", "intune.autopilot_deployment_apps": "intune.autopilot_deployment_apps.installs",
		"intune.autopilot_deployment_scripts": "intune.autopilot_deployment_scripts.executions",
	} {
		logs := first.logs[name]
		if total(first.metrics[metric]) != float64(len(logs)) || len(logs) == 0 {
			t.Errorf("%s has no coherent log/gauge twins", name)
		}
		for _, l := range logs {
			assertSnapshot(t, first, l, common.TransportReportExport)
			if !prepared[l.Attrs["device_id"]] {
				t.Errorf("%s did not join preparation", name)
			}
			if name == "intune.autopilot_deployment_apps" && l.Attrs["is_admin_selected"] != "True" {
				t.Error("app report flag must remain a raw string")
			}
		}
	}

	for _, l := range first.logs["intune.windows_update_policy"] {
		assertSnapshot(t, first, l, common.TransportGraph)
		a := l.Attrs
		// graph2otel's log path joins a []string with "," and SetBool stamps
		// "true"/"false" strings, so these are plain strings on the wire.
		category, _ := a["auto_enrollment_update_categories"].(string)
		if category == "driver" {
			if _, ok := a["content_filter_classifications"]; ok {
				t.Error("driver policy emitted a quality-only classification")
			}
			if _, ok := a["rule_last_evaluated_date_times"]; ok {
				t.Error("never-evaluated rule emitted a timestamp")
			}
			if a["rules_never_evaluated"] != int64(1) {
				t.Error("missing native count of unevaluated rules")
			}
		} else if a["is_hotpatch_enabled"] != "true" || a["offer_as_optional"] != "false" || a["content_filter_classifications"] != "security" {
			t.Error("quality policy booleans changed type or spelling")
		}
	}
	for _, l := range first.logs["intune.windows_update_deployment"] {
		assertSnapshot(t, first, l, common.TransportGraph)
		a := l.Attrs
		if a["catalog_entry_type"] == "qualityUpdateCatalogEntry" {
			if _, ok := a["catalog_entry_id"]; ok || a["days_until_forced_reboot"] != int64(0) {
				t.Error("quality deployment did not preserve omission and measured zero")
			}
		} else if a["deployment_state_matches_request"] != "false" || l.Severity != otlp.SeverityWarn || a["deployment_state_reasons"] != "safeguardHold" {
			t.Error("deployment state mismatch did not preserve string flag, joined reasons and WARN")
		}
	}
}

func TestPauseExpirySnapshotReplacement(t *testing.T) {
	w := testWorld(t)
	f := buildFullProjection(t, w)
	end := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC).Truncate(28 * 24 * time.Hour).Add(48 * time.Hour)
	const expiry = "intune.update_ring.pause_expiry_seconds"
	for _, offset := range []time.Duration{-30 * time.Minute, -time.Minute, 0, time.Minute} {
		at := end.Add(offset)
		c := emitAt(t, f, w, at)
		m, present := c.metrics[expiry]
		if offset < 0 {
			if len(m.Numbers) != 1 || m.Numbers[0].Value != 1800 || !m.Numbers[0].Time.Equal(at) {
				t.Fatalf("pause expiry at %v must hold the last sampled 1800 seconds", offset)
			}
		} else if present {
			t.Fatalf("expired pause survived its replacement snapshot at %v", offset)
		}
	}
}

func TestAutopilotEventWindows(t *testing.T) {
	w := testWorld(t)
	build := func() common.Family { return buildFullProjection(t, w) }
	f := build()
	// Locate real scheduled preparations through the report path. The probe
	// changes collection time, never event volume, to find both result branches.
	seen := map[bool]bool{}
	keys := map[string]bool{}
	start := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	for month := range 12 {
		c := emitAt(t, f, w, start.AddDate(0, month, 0))
		for _, row := range c.logs["intune.autopilot_deployment"] {
			a := row.Attrs
			failed := a["result_code"] != "0"
			if seen[failed] {
				continue
			}
			at, err := time.Parse("2006-01-02 15:04:05.0000000", a["enrollment_time"].(string))
			if err != nil {
				t.Fatal(err)
			}
			poll := at.Truncate(20 * time.Minute)
			if !at.Equal(poll) {
				poll = poll.Add(20 * time.Minute)
			}
			probe := build()
			pre := emitAt(t, probe, w, poll.Add(-time.Second))
			for _, l := range pre.logs["intune.autopilot_event"] {
				if l.Attrs["device_id"] == a["device_id"] {
					t.Fatal("event leaked into the previous window")
				}
			}
			current := emitAt(t, probe, w, poll.Add(time.Second))
			for _, l := range current.logs["intune.autopilot_event"] {
				if l.Attrs["device_id"] != a["device_id"] {
					continue
				}
				assertLogTypes(t, l)
				for key := range l.Attrs {
					keys[key] = true
				}
				duration, ok := l.Attrs["deployment_duration_seconds"].(float64)
				_, hasAccount := l.Attrs["account_setup_duration_seconds"]
				_, hasDetails := l.Attrs["enrollment_failure_details"]
				id, _ := l.Attrs["id"].(string)
				if !l.Time.Equal(at) || current.transports[l.EventName] != common.TransportGraph || id == "" || common.CanonicalTenantID(id) != id || !ok || duration <= 0 ||
					l.Attrs["device_serial_number"] != a["serial_number"] || (l.Severity == otlp.SeverityError) != failed || hasAccount == failed || hasDetails != failed {
					t.Fatalf("event timing, device identity, types or result do not match source: %+v", l)
				}
				seen[failed] = true
			}
			if !seen[failed] {
				t.Fatal("due preparation did not emit its source event")
			}
			for _, delta := range []time.Duration{time.Minute, 20 * time.Minute} {
				later := emitAt(t, probe, w, poll.Add(delta))
				for _, l := range later.logs["intune.autopilot_event"] {
					if l.Attrs["device_id"] == a["device_id"] {
						t.Fatal("event repeated in this or the next window")
					}
				}
			}
		}
		if len(seen) == 2 {
			if len(keys) != len(strings.Fields(logShapes["intune.autopilot_event"])) {
				t.Errorf("missing typed event witnesses: saw %v", keys)
			}
			return
		}
	}
	t.Fatal("did not exercise successful and failed events")
}

// From the pinned signal fixtures, with types checked against each mapper.
// Colons mark non-string fields; envelope stamping is owned by F3.
var logShapes = map[string]string{
	"intune.autopilot.sync":               "id last_manual_sync_trigger_date_time last_sync_date_time sync_status",
	"intune.autopilot_deployment":         "current_provisioning_phase deployment_duration_seconds deployment_status device_id device_name enrollment_time phase result_code serial_number upn",
	"intune.autopilot_deployment_apps":    "app_name app_type application_id device_id is_admin_selected policy_install_status",
	"intune.autopilot_deployment_scripts": "device_id display_name policy_id policy_install_status",
	"intune.autopilot_event":              "account_setup_duration_seconds:double account_setup_status deployment_duration_seconds:double deployment_state device_id device_serial_number device_setup_duration_seconds:double device_setup_status enrollment_failure_details enrollment_type id",
	"intune.feature_update_device":        "aggregate_state aggregate_state_localized device_id device_name device_update_status device_update_status_localized feature_update_version latest_alert_message latest_alert_message_localized policy_name upn",
	"intune.windows_update_deployment":    "audience_id catalog_entry_id catalog_entry_type created_date_time days_until_forced_reboot:int deployment_effective_state deployment_id deployment_requested_state deployment_state_matches_request deployment_state_reasons display_name is_expeditable is_expedited is_readiness_test last_modified_date_time update_cadence update_classification update_content_type update_release_date_time",
	"intune.windows_update_policy":        "audience_id auto_enrollment_update_categories compliance_change_rule_types content_filter_cadences content_filter_classifications content_filter_types created_date_time deployment_start_delays is_hotpatch_enabled offer_as_optional offer_while_recommended_by policy_id rule_last_evaluated_date_times rules_never_evaluated:int",
}

func assertLogTypes(t *testing.T, row otlp.LogRecord) {
	t.Helper()
	shape := logShapes[row.EventName]
	if shape == "" {
		t.Fatalf("out-of-scope log %s", row.EventName)
	}
	for key, value := range row.Attrs {
		var descriptor string
		switch v := value.(type) {
		case string:
			if v != "" {
				descriptor = key
			}
		case float64:
			descriptor = key + ":double"
		case int64:
			descriptor = key + ":int"
		case bool:
			descriptor = key + ":bool"
		case []string:
			if len(v) != 0 && !slices.Contains(v, "") {
				descriptor = key + ":array"
			}
		}
		if descriptor == "" || !strings.Contains(" "+shape+" ", " "+descriptor+" ") {
			t.Errorf("%s: unexpected key or type %s=%T", row.EventName, key, value)
		}
	}
}

func assertSnapshot(t *testing.T, c *capture, l otlp.LogRecord, transport common.Transport) {
	t.Helper()
	if !l.Time.IsZero() || c.transports[l.EventName] != transport || l.Body == "" {
		t.Errorf("invalid snapshot envelope: %+v", l)
	}
	for _, value := range l.Attrs {
		if s, ok := value.(string); ok && s == "" {
			t.Error("snapshot materialised an absent string")
		}
	}
}

func total(m otlp.Metric) float64 {
	var sum float64
	for _, p := range m.Numbers {
		sum += p.Value
	}
	return sum
}

func testWorld(t *testing.T) *common.World {
	t.Helper()
	w, err := common.NewWorld("fictional-update-fixture", common.TenantConfig{UserCount: new(320)})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func emitAt(t *testing.T, f common.Family, w *common.World, now time.Time) *capture {
	t.Helper()
	c := newCapture()
	if err := f.Emit(context.Background(), &common.Tick{World: w, Now: now, Emitter: c}); err != nil {
		t.Fatal(err)
	}
	return c
}
