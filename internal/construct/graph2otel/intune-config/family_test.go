// SPDX-License-Identifier: AGPL-3.0-only

package intuneconfig

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type snapshot struct {
	metrics    map[string]otlp.Metric
	logs       map[string][]otlp.LogRecord
	intervals  map[string]common.Collector
	transports map[string]common.Transport
}

func (s snapshot) Metric(m otlp.Metric) {
	if _, exists := s.metrics[m.Name]; exists {
		panic("duplicate instrument: " + m.Name)
	}
	s.metrics[m.Name] = m
}
func (s snapshot) Log(transport common.Transport, l otlp.LogRecord) {
	s.logs[l.EventName] = append(s.logs[l.EventName], l)
	s.transports[l.EventName] = transport
}
func (s snapshot) CollectorInterval(c common.Collector) { s.intervals[c.Name] = c }
func (snapshot) StartupLog(otlp.LogRecord)              { panic("unexpected startup log") }
func (snapshot) ProcessMetric(otlp.Metric)              { panic("unexpected process metric") }
func (snapshot) SeriesTotal()                           { panic("unexpected series total") }

func TestIntuneConfigSnapshots(t *testing.T) {
	const graph, report = common.TransportGraph, common.TransportReportExport
	wantCollectors := map[string]common.Collector{}
	for _, group := range []struct {
		interval  time.Duration
		transport common.Transport
		names     string
	}{
		{30 * time.Minute, graph, "app_protection config_profiles mobile_apps scripts settings_catalog"},
		{time.Hour, graph, "remediation_run_states"},
		{6 * time.Hour, report, "app_install_status config_assignment_status config_profile_device_status config_setting_status"},
		{24 * time.Hour, graph, "gpo_analytics"},
	} {
		for _, suffix := range strings.Fields(group.names) {
			name := "intune." + suffix
			wantCollectors[name] = common.Collector{Name: name, Transport: group.transport, Interval: group.interval}
		}
	}
	// Untranslated names, units and dimensions from the pinned collectors' signal fixtures.
	wants := []struct {
		name, unit, keys string
		interval         time.Duration
	}{
		{"app_protection.flagged_registrations", "{registration}", "flagged_reason platform", 30 * time.Minute},
		{"app_protection.policy.count", "{policy}", "assigned platform", 30 * time.Minute},
		{"wip.policy.count", "{policy}", "assigned", 30 * time.Minute},
		{"config_profile.count", "{profile}", "odata_type", 30 * time.Minute},
		{"config_profile.status", "{profile}", "profile_name state", 30 * time.Minute},
		{"config_profile.version", "1", "profile_name", 30 * time.Minute},
		{"mobile_app_config.status", "{device}", "policy_name status", 30 * time.Minute},
		{"mobile_apps.count", "{app}", "app_type publishing_state", 30 * time.Minute},
		{"remediation.overview.remediated_device_count", "{device}", "", 30 * time.Minute},
		{"remediation.overview.script_count", "{script}", "", 30 * time.Minute},
		{"remediation.remediated_cumulative_devices", "{device}", "script_name", 30 * time.Minute},
		{"remediation.summary", "{device}", "phase script_name state", 30 * time.Minute},
		{"script.run_summary", "{run}", "os run_state script_name target", 30 * time.Minute},
		{"intent.count", "{intent}", "migrating", 30 * time.Minute},
		{"intent.devices", "{device}", "compliance_status intent_name", 30 * time.Minute},
		{"security_baseline.devices", "{device}", "baseline_name state", 30 * time.Minute},
		{"settings_catalog.policy.count", "{policy}", "platform technology template_family", 30 * time.Minute},
		{"remediation_run_states.devices", "{device}", "detection_state remediation_name remediation_state", time.Hour},
		{"app_install_status.installations", "{installation}", "install_state platform", 6 * time.Hour},
		{"config_assignment_status.assignments", "{assignment}", "policy_platform report_status", 6 * time.Hour},
		{"config_profile_device_status.devices", "{device}", "report_status", 6 * time.Hour},
		{"config_setting_status.devices", "{device}", "setting_device_status", 6 * time.Hour},
		{"gpo.config.count", "{config}", "ingestion_type", 24 * time.Hour},
		{"gpo.migration_readiness", "{report}", "readiness report_name", 24 * time.Hour},
		{"gpo.supported_settings_percent", "%", "report_name", 24 * time.Hour},
	}
	disabled, err := (Config{}).BuildWithRoster(nil, nil)
	if err != nil || !reflect.DeepEqual(disabled, common.Family{}) {
		t.Fatal("disabled family is not empty")
	}
	w, err := common.NewWorld("intune-config-contract", common.TenantConfig{UserCount: new(400)})
	if err != nil {
		t.Fatal(err)
	}
	roster, err := devicefacts.NewRoster(w, len(w.Users))
	if err != nil {
		t.Fatal(err)
	}
	f, err := (Config{Enabled: true}).BuildWithRoster(w, roster)
	if err != nil {
		t.Fatal(err)
	}
	gotCollectors := map[string]common.Collector{}
	for _, c := range f.Collectors {
		gotCollectors[c.Name] = c
	}
	if len(f.Collectors) != len(wantCollectors) || !reflect.DeepEqual(gotCollectors, wantCollectors) {
		t.Errorf("collector registration = %v; want %v", f.Collectors, wantCollectors)
	}
	users := map[string]bool{}
	for _, u := range w.Users {
		users[u.ID] = true
		users[u.UPN] = true
	}
	base := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	previous := map[string]otlp.Metric{}
	poll := func(offset time.Duration) snapshot {
		t.Helper()
		now := base.Add(offset)
		s := snapshot{map[string]otlp.Metric{}, map[string][]otlp.LogRecord{}, map[string]common.Collector{}, map[string]common.Transport{}}
		if err := f.Emit(context.Background(), &common.Tick{World: w, Now: now, Emitter: s}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(s.intervals, wantCollectors) {
			t.Errorf("missing expected intervals at %v: %v", offset, s.intervals)
		}
		wantCount := 0
		for _, want := range wants {
			m, present := s.metrics["intune."+want.name]
			if offset%want.interval != 0 {
				cached := previous[m.Name]
				cached.Numbers = slices.Clone(cached.Numbers)
				for i := range cached.Numbers {
					cached.Numbers[i].Time = now
				}
				if !reflect.DeepEqual(cached, m) {
					t.Errorf("%s changed between source polls at %v", want.name, offset)
				}
			}
			previous[m.Name] = m
			wantCount++
			if !present || m.Unit != want.unit || m.Kind != otlp.MetricGauge || len(m.Numbers) == 0 {
				t.Errorf("missing or wrong native gauge %s at %v", want.name, offset)
				continue
			}
			keys := strings.Fields(want.keys)
			for _, p := range m.Numbers {
				if !p.Time.Equal(now) || !p.Start.IsZero() || len(p.Attrs) != len(keys) {
					t.Errorf("wrong point on %s: %+v", want.name, p)
				}
				for _, k := range keys {
					v := p.Attrs[k]
					if k == "assigned" || k == "migrating" {
						if _, ok := v.(bool); !ok {
							t.Errorf("%s %s not a boolean: %v", want.name, k, v)
						}
						continue
					}
					if value, ok := v.(string); !ok || value == "" {
						t.Errorf("%s %s missing or not a string: %v", want.name, k, v)
					}
				}
			}
		}
		if len(s.metrics) != wantCount {
			t.Errorf("metric count at %v: %d; want %d", offset, len(s.metrics), wantCount)
		}
		wantEvents := 0
		for name, period := range map[string]time.Duration{"app_registration": 30 * time.Minute, "remediation_run_states": time.Hour, "app_install_status": 6 * time.Hour, "config_assignment_status": 6 * time.Hour, "config_profile_device_status": 6 * time.Hour, "config_setting_status": 6 * time.Hour} {
			if offset%period != 0 {
				continue
			}
			wantEvents++
			name = "intune." + name
			transport := graph
			if period == 6*time.Hour {
				transport = report
			}
			if len(s.logs[name]) == 0 || s.transports[name] != transport {
				t.Errorf("missing snapshot twin or wrong transport for %s at %v", name, offset)
			}
			for _, row := range s.logs[name] {
				if !row.Time.IsZero() || row.Body == "" {
					t.Errorf("wrong snapshot time/body: %+v", row)
				}
				for k, v := range row.Attrs {
					str, ok := v.(string)
					if !ok || str == "" {
						t.Errorf("%s contains a non-string or empty %s: %v", name, k, v)
					}
					if (k == "upn" || k == "user_id") && !users[str] {
						t.Errorf("%s does not join tenant users: %s", name, k)
					}
				}
			}
		}
		if len(s.logs) != wantEvents {
			t.Errorf("event names at %v: %d; want %d", offset, len(s.logs), wantEvents)
		}
		return s
	}
	first := poll(0)
	if t.Failed() {
		return
	}
	poll(time.Minute)
	if repeat := collectJoinSnapshot(t, f, w, base.Add(time.Minute)); len(repeat.metrics)+len(repeat.logs) != 0 {
		t.Fatal("duplicate observation at the same tick")
	}
	half := poll(30 * time.Minute)
	hour := poll(time.Hour)
	six := poll(6 * time.Hour)
	poll(24 * time.Hour)
	for name, logs := range map[string][]otlp.LogRecord{
		"intune.app_registration":         half.logs["intune.app_registration"],
		"intune.config_assignment_status": six.logs["intune.config_assignment_status"],
		"intune.app_install_status":       six.logs["intune.app_install_status"],
	} {
		if !reflect.DeepEqual(first.logs[name], logs) {
			t.Errorf("unchanged %s snapshot did not repeat", name)
		}
	}
	if len(first.logs["intune.remediation_run_states"]) != len(hour.logs["intune.remediation_run_states"]) {
		t.Error("remediation run-state population changed at next poll")
	}
	assertSnapshotCoherence(t, first)
	assertEligiblePopulations(t, first, roster)
	assertLogContract(t, first)
}

func assertLogContract(t *testing.T, s snapshot) {
	t.Helper()
	// Per-mapper keys before the shared envelope stamps tenant_id and transport.
	for name, want := range map[string]struct{ required, optional string }{
		"app_install_status":           {"app_id app_name platform platform_code publisher installed_device_count failed_device_count not_applicable_device_count not_installed_device_count pending_install_device_count", ""},
		"app_registration":             {"user_id device_tag platform app_identifier flagged_reasons", ""},
		"config_assignment_status":     {"device_id device_name policy_id policy_name report_status assignment_status_code policy_platform policy_type", "upn"},
		"config_profile_device_status": {"device_id device_name policy_id policy_name report_status unified_policy_type", "policy_status upn"},
		"config_setting_status":        {"policy_id setting_id setting_name compliant_device_count error_device_count conflict_device_count", ""},
		"remediation_run_states":       {"remediation_id remediation_name publisher device_id device_name os os_version ownership detection_state remediation_state", "detection_output detection_script_error remediation_script_error last_state_update last_sync_date_time"},
	} {
		severitySeen := map[otlp.Severity]bool{}
		for _, row := range s.logs["intune."+name] {
			allowed := map[string]bool{}
			for _, k := range strings.Fields(want.required) {
				allowed[k] = true
				if _, ok := row.Attrs[k]; !ok {
					t.Errorf("%s missing %s", name, k)
				}
			}
			for _, k := range strings.Fields(want.optional) {
				allowed[k] = true
			}
			for k := range row.Attrs {
				if !allowed[k] {
					t.Errorf("%s has unexpected %s", name, k)
				}
			}
			severitySeen[row.Severity] = true
			wantWarn := false
			a := row.Attrs
			switch name {
			case "app_registration":
				wantWarn = a["flagged_reasons"] == "rooted_device"
			case "app_install_status":
				wantWarn = a["failed_device_count"] != "0"
				if platform := map[any]string{"2": "ios", "5": "windows"}[a["platform_code"]]; a["platform"] != platform {
					t.Errorf("invalid platform code pair %v", a)
				}
			case "config_assignment_status", "config_profile_device_status":
				code := map[any]string{"Pending": "0", "NotApplicable": "1", "Succeeded": "2", "Error": "5", "Conflict": "6", "Noncompliant": "4"}[a["report_status"]]
				if name == "config_profile_device_status" {
					want := map[any]any{"Conflict": "5", "Succeeded": "2"}[a["report_status"]]
					if a["policy_status"] != want {
						t.Errorf("unexpected profile report code: %v", a)
					}
				} else if code == "" || a["assignment_status_code"] != code {
					t.Errorf("invalid assignment report state/code pair %v", a)
				}
				wantWarn = code == "4" || code == "5" || code == "6"
			case "config_setting_status":
				wantWarn = a["error_device_count"] != "0" || a["conflict_device_count"] != "0"
			case "remediation_run_states":
				wantWarn = a["detection_state"] == "fail" || a["detection_state"] == "scriptError" || a["remediation_script_error"] != nil || a["detection_script_error"] != nil
				if a["detection_state"] == "pending" {
					for _, k := range strings.Fields(want.optional) {
						if _, ok := a[k]; ok {
							t.Errorf("pending run unexpectedly measured %s", k)
						}
					}
				} else {
					for _, k := range []string{"last_sync_date_time", "last_state_update"} {
						v, _ := a[k].(string)
						if _, err := time.Parse(time.RFC3339, v); err != nil {
							t.Errorf("%s not a source timestamp: %v", k, a[k])
						}
					}
				}
			}
			if wantWarn && row.Severity != otlp.SeverityWarn || !wantWarn && row.Severity != otlp.SeverityInfo {
				t.Errorf("%s severity %s fails source predicate: %v", name, row.Severity.Text(), a)
			}
		}
		if !severitySeen[otlp.SeverityWarn] {
			t.Errorf("fixture did not exercise warning on %s", name)
		}
	}
}

func TestAppProtectionDoesNotLogOrdinaryRegistration(t *testing.T) {
	world, err := common.NewWorld("intune-small-registration", common.TenantConfig{UserCount: new(10)})
	if err != nil {
		t.Fatal(err)
	}
	family, err := (Config{Enabled: true}).BuildWithRoster(world, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, now := range []time.Time{
		time.Date(2026, 12, 3, 12, 2, 0, 0, time.UTC),
		time.Date(2026, 12, 3, 12, 33, 0, 0, time.UTC),
	} {
		s := snapshot{map[string]otlp.Metric{}, map[string][]otlp.LogRecord{}, map[string]common.Collector{}, map[string]common.Transport{}}
		if err := family.Emit(context.Background(), &common.Tick{World: world, Now: now, Emitter: s}); err != nil {
			t.Fatal(err)
		}
		if len(s.logs["intune.app_registration"]) != 0 {
			t.Fatal("ordinary registration unexpectedly emitted a log twin")
		}
		points := s.metrics["intune.app_protection.flagged_registrations"].Numbers
		if len(points) != 1 || points[0].Value <= 0 || points[0].Attrs["flagged_reason"] != "none" {
			t.Fatalf("ordinary registrations not retained in the recurring none gauge: %v", points)
		}
	}
}

func assertSnapshotCoherence(t *testing.T, s snapshot) {
	t.Helper()
	total := func(name string) float64 {
		var sum float64
		for _, p := range s.metrics[name].Numbers {
			sum += p.Value
		}
		return sum
	}
	for name, metric := range map[string]string{
		"intune.config_assignment_status":     "intune.config_assignment_status.assignments",
		"intune.config_profile_device_status": "intune.config_profile_device_status.devices",
		"intune.remediation_run_states":       "intune.remediation_run_states.devices",
	} {
		if total(metric) != float64(len(s.logs[name])) {
			t.Errorf("%s count does not match twins", metric)
		}
	}
	assignment := map[[2]any]any{}
	omittedUPN := false
	for _, row := range s.logs["intune.config_assignment_status"] {
		key := [2]any{row.Attrs["device_id"], row.Attrs["policy_id"]}
		assignment[key] = row.Attrs["report_status"]
		_, hasUPN := row.Attrs["upn"]
		omittedUPN = omittedUPN || !hasUPN
	}
	if !omittedUPN {
		t.Error("no device-only report row with omitted upn")
	}
	for _, row := range s.logs["intune.config_profile_device_status"] {
		key := [2]any{row.Attrs["device_id"], row.Attrs["policy_id"]}
		if assignment[key] != row.Attrs["report_status"] {
			t.Errorf("device/profile report does not join matching assignment: %v", key)
		}
	}
	var installs float64
	for _, row := range s.logs["intune.app_install_status"] {
		for _, k := range strings.Fields("installed_device_count failed_device_count not_applicable_device_count not_installed_device_count pending_install_device_count") {
			n, err := strconv.Atoi(row.Attrs[k].(string))
			if err != nil {
				t.Fatal(err)
			}
			installs += float64(n)
		}
	}
	if installs != total("intune.app_install_status.installations") {
		t.Error("install counts do not match per-app report twins")
	}
	for _, row := range s.logs["intune.app_registration"] {
		if row.Attrs["flagged_reasons"] != "rooted_device" || row.Severity != otlp.SeverityWarn {
			t.Errorf("unflagged or non-Warn registration twin: %+v", row)
		}
	}
}

// Four complete 100-user cohorts give 320 Windows and 80 Mac workstations.
// This checks absolute populations as a gauge and its twins can agree even
// when both omit the same machines.
func assertEligiblePopulations(t *testing.T, s snapshot, roster []devicefacts.Device) {
	t.Helper()
	assigned := make(map[any]any)
	for _, row := range s.logs["intune.config_assignment_status"] {
		assigned[row.Attrs["device_id"]] = row.Attrs["policy_platform"]
	}
	windows := make(map[any]bool)
	for _, d := range roster {
		id := string(d.IntuneID)
		switch assigned[id] {
		case "Windows10":
			windows[id] = true
		case "MacOS":
		default:
			t.Fatalf("missing or unexpected platform for %s", id)
		}
	}
	if len(windows) != 320 {
		t.Fatalf("got %d distinct Windows assignments, want 320", len(windows))
	}
	for _, row := range s.logs["intune.remediation_run_states"] {
		id := row.Attrs["device_id"]
		if !windows[id] {
			t.Fatalf("unexpected or repeated remediation on %v", id)
		}
		delete(windows, id)
	}
	if len(windows) != 0 {
		t.Errorf("%d Windows devices missing a remediation run state", len(windows))
	}
	for metric, want := range map[string]float64{
		"config_assignment_status.assignments": 400,
		"config_profile_device_status.devices": 400,
		"config_profile.status":                400,
		"config_setting_status.devices":        388, // eight pending and four inapplicable
		"script.run_summary":                   392, // eight pending first check-in
		"security_baseline.devices":            320,
		"intent.devices":                       640, // legacy and migrated
		"intent.count":                         1,
		"app_install_status.installations":     1000, // three Windows apps and 40 mobile installs
		"mobile_app_config.status":             40,
		"app_protection.flagged_registrations": 80, // includes ordinary registrations
	} {
		var got float64
		for _, point := range s.metrics["intune."+metric].Numbers {
			got += point.Value
		}
		if got != want {
			t.Errorf("%s totals %g, want %g", metric, got, want)
		}
	}
	if rows := s.logs["intune.app_registration"]; len(rows) != 1 || rows[0].Attrs["user_id"] != roster[120].UserID {
		t.Error("expected one flagged registration for the designated mobile user")
	}
}
