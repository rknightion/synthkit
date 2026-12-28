// SPDX-License-Identifier: AGPL-3.0-only

package intunedevices

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type capture struct {
	metrics    map[string]otlp.Metric
	rows       map[string][]otlp.LogRecord
	transports map[string]common.Transport
	intervals  map[string]common.Collector
}

func (c *capture) reset() {
	*c = capture{map[string]otlp.Metric{}, map[string][]otlp.LogRecord{}, map[string]common.Transport{}, map[string]common.Collector{}}
}

func (c *capture) Metric(m otlp.Metric) {
	if _, exists := c.metrics[m.Name]; exists {
		panic("duplicate instrument: " + m.Name)
	}
	c.metrics[m.Name] = m
}
func (c *capture) Log(transport common.Transport, row otlp.LogRecord) {
	c.rows[row.EventName] = append(c.rows[row.EventName], row)
	c.transports[row.EventName] = transport
}
func (*capture) StartupLog(otlp.LogRecord)              { panic("unexpected startup log") }
func (*capture) ProcessMetric(otlp.Metric)              { panic("unexpected process metric") }
func (*capture) SeriesTotal()                           { panic("unexpected series total") }
func (c *capture) CollectorInterval(v common.Collector) { c.intervals[v.Name] = v }

func sharedRoster(t *testing.T, world *common.World, count int) []devicefacts.Device {
	t.Helper()
	rows, err := devicefacts.NewRoster(world, count)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestIntuneRosterProjection(t *testing.T) {
	users := 250
	world, err := common.NewWorld("intune-shared-roster", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	rows := sharedRoster(t, world, users)[:200]
	// Change the tenant, not the census. Each managed key must follow the bound
	// tenant's roster while placement, profile metadata and gauges stay put.
	// Rotating keys between users of one tenant is rejected at admission.
	other := matchingPlacementTenant(t, "intune-shared-roster", users)
	changed := sharedRoster(t, other, users)[:200]
	byName := make(map[any]int, len(rows))
	byID := make(map[any]int, len(rows))
	for i, row := range rows {
		if c := changed[i]; c.UserID != row.UserID || c.SiteID != row.SiteID || c.Name != row.Name || c.IntuneID == row.IntuneID {
			t.Fatal("test requires matching placement and distinct tenant device keys")
		}
		byName[row.Name] = i
		byID[string(row.IntuneID)] = i
	}
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	emitFor := func(w *common.World, roster []devicefacts.Device) capture {
		t.Helper()
		family, err := (Config{Enabled: true}).BuildWithRoster(w, roster)
		if err != nil {
			t.Fatal(err)
		}
		var out capture
		out.reset()
		if err := family.Emit(context.Background(), &common.Tick{World: w, Now: at, Emitter: &out}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	emit := func(roster []devicefacts.Device) capture { t.Helper(); return emitFor(world, roster) }
	original, got := emit(rows), emitFor(other, changed)
	if len(got.rows["intune.managed_device"]) == 0 {
		t.Fatal("missing managed-device inventory")
	}
	for _, row := range got.rows["intune.managed_device"] {
		i, ok := byName[row.Attrs["device_name"]]
		if !ok || row.Attrs["id"] != string(changed[i].IntuneID) || row.Attrs["user_principal_name"] != world.Users[i].UPN {
			t.Fatalf("wrong managed-device identity or shared user placement: %+v", row.Attrs)
		}
	}
	if len(got.rows["intune.managed_device"]) != len(changed) {
		t.Fatal("did not respect selected roster count")
	}
	for _, event := range []string{
		"intune.managed_device", "intune.device_hardware", "intune.device_malware_state", "intune.defender_agent",
		"intune.device_encryption", "intune.device_boot_security", "intune.device_attestation",
		"intune.devices_without_compliance_policy", "intune.noncompliant_setting", "intune.firewall_status",
	} {
		key := "device_id"
		if event == "intune.managed_device" {
			key = "id"
		}
		before, after := original.rows[event], got.rows[event]
		if len(before) == 0 || len(after) != len(before) || original.transports[event] != got.transports[event] {
			t.Fatalf("identity changed eligibility or transport for %s", event)
		}
		for j, row := range after {
			i, ok := byID[before[j].Attrs[key]]
			if !ok || row.Attrs[key] != string(changed[i].IntuneID) {
				t.Fatalf("wrong Intune ID in %s: %+v", event, row.Attrs)
			}
			attrs := maps.Clone(row.Attrs)
			attrs[key] = before[j].Attrs[key]
			if !reflect.DeepEqual(attrs, before[j].Attrs) || row.Time != before[j].Time || row.Severity != before[j].Severity {
				t.Fatalf("identity changed metadata for %s: %+v", event, row)
			}
		}
	}
	if !reflect.DeepEqual(original.metrics, got.metrics) || !reflect.DeepEqual(original.intervals, got.intervals) {
		t.Fatal("device IDs changed gauges or registered intervals")
	}
	shifted := emit(rows[1:])
	for _, event := range []string{"intune.managed_device", "intune.device_hardware"} {
		before, after := original.rows[event], shifted.rows[event]
		if len(after) != len(before)-1 || !reflect.DeepEqual(after, before[1:]) {
			t.Fatalf("changing selected rows reassigned profile metadata in %s", event)
		}
	}
	if len(emit(nil).rows) != 0 {
		t.Fatal("empty roster generated per-device records")
	}
}

func TestIntuneRosterAdmission(t *testing.T) {
	world, err := common.NewWorld("intune-roster-admission", common.TenantConfig{})
	if err != nil {
		t.Fatal(err)
	}
	other, err := common.NewWorld("unrelated-roster-admission", common.TenantConfig{})
	if err != nil {
		t.Fatal(err)
	}
	rows := sharedRoster(t, world, 2)
	tests := []struct {
		name string
		edit func([]devicefacts.Device)
	}{
		{"missing Intune ID", func(r []devicefacts.Device) { r[0].IntuneID = "" }},
		{"Defender machine ID", func(r []devicefacts.Device) { r[0].IntuneID = devicefacts.IntuneManagedDeviceID(r[0].DefenderID) }},
		{"Entra registration ID", func(r []devicefacts.Device) { r[0].IntuneID = devicefacts.IntuneManagedDeviceID(r[0].EntraID) }},
		{"duplicate device", func(r []devicefacts.Device) { r[1].IntuneID = r[0].IntuneID }},
		{"swapped user keys", func(r []devicefacts.Device) { r[0].IntuneID, r[1].IntuneID = r[1].IntuneID, r[0].IntuneID }},
		{"duplicate user", func(r []devicefacts.Device) { r[1].UserID, r[1].SiteID = r[0].UserID, r[0].SiteID }},
		{"wrong site", func(r []devicefacts.Device) { r[0].SiteID = "not-a-site" }},
		{"renamed device", func(r []devicefacts.Device) { r[0].Name = "renamed-device" }},
		{"other tenant Defender ID", func(r []devicefacts.Device) { r[0].DefenderID = sharedRoster(t, other, 1)[0].DefenderID }},
		{"other tenant row", func(r []devicefacts.Device) { r[0] = sharedRoster(t, other, 1)[0] }},
	}
	cfg := Config{Enabled: true}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			bad := append([]devicefacts.Device(nil), rows...)
			tc.edit(bad)
			if _, err := cfg.BuildWithRoster(world, bad); err == nil {
				t.Fatal("accepted invalid shared roster")
			}
		})
	}
	family, err := cfg.BuildWithRoster(world, rows)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	var got capture
	got.reset()
	if err := family.Emit(context.Background(), &common.Tick{World: other, Now: at, Emitter: &got}); err == nil {
		t.Error("accepted another tenant's tick")
	}
	if len(got.rows)+len(got.metrics)+len(got.intervals) != 0 {
		t.Error("emitted signals for another tenant")
	}
	if err := family.Emit(context.Background(), &common.Tick{World: world, Now: at, Emitter: &got}); err != nil || len(got.rows["intune.managed_device"]) != len(rows) {
		t.Fatal("rejected tick poisoned the admitted tenant's first poll")
	}
}

// matchingPlacementTenant returns the same census as the declaration seed's
// default world under another synthetic tenant ID.
func matchingPlacementTenant(t *testing.T, seed string, users int) *common.World {
	t.Helper()
	w, err := common.NewWorld(seed, common.TenantConfig{ID: "00000000-0000-4000-8000-000000000902", UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestIntuneRosterRejectsForeignKeyWithMatchingPlacement(t *testing.T) {
	users := 25
	world, err := common.NewWorld("intune-matching-placement", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	foreign := matchingPlacementTenant(t, "intune-matching-placement", users)
	local, other := sharedRoster(t, world, 2), sharedRoster(t, foreign, 2)
	for i := range local {
		if local[i].UserID != other[i].UserID || local[i].SiteID != other[i].SiteID || local[i].IntuneID == other[i].IntuneID {
			t.Fatal("test requires matching placement and distinct tenant device keys")
		}
	}
	cfg := Config{Enabled: true}
	if _, err := cfg.BuildWithRoster(world, local); err != nil {
		t.Fatalf("local control rejected: %v", err)
	}
	for _, tc := range []struct {
		name string
		rows []devicefacts.Device
	}{{"foreign roster", other}, {"mixed roster", []devicefacts.Device{other[0], local[1]}}} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := cfg.BuildWithRoster(world, tc.rows)
			if err == nil {
				t.Fatal("admitted a foreign managed-device key under the local tenant with identical census placement")
			}
			if f.Emit != nil || len(f.Collectors)+len(f.Signals) != 0 {
				t.Fatal("rejection returned a registered family")
			}
		})
	}
}

func TestIntuneSnapshots(t *testing.T) {
	ctx := context.Background()
	users := 250
	world, err := common.NewWorld("intune-contract", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	family, err := (Config{Enabled: true}).BuildWithRoster(world, sharedRoster(t, world, users))
	if err != nil {
		t.Fatal(err)
	}
	var got capture
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	poll := func(offset time.Duration) {
		t.Helper()
		got.reset()
		if err := family.Emit(ctx, &common.Tick{World: world, Now: at.Add(offset), Emitter: &got}); err != nil {
			t.Fatal(err)
		}
	}
	poll(0)
	var want map[string]struct {
		Unit string
		Keys []string
	}
	f, err := os.Open("testdata/metrics.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := json.NewDecoder(f).Decode(&want); err != nil {
		t.Fatal(err)
	}
	for name, spec := range want {
		m, ok := got.metrics[name]
		if !ok || m.Unit != spec.Unit || m.Kind != otlp.MetricGauge || len(m.Numbers) == 0 {
			t.Errorf("missing or malformed gauge %s (want %q, got %+v)", name, spec.Unit, m)
			continue
		}
		for _, point := range m.Numbers {
			if !point.Time.Equal(at) || !point.Start.IsZero() || len(point.Attrs) != len(spec.Keys) {
				t.Errorf("invalid %s point %+v", name, point)
			}
			for _, key := range spec.Keys {
				if v, ok := point.Attrs[key].(string); !ok || v == "" {
					t.Errorf("%s %s absent or not a nonempty string: %+v", name, key, point.Attrs)
				}
			}
		}
	}
	if len(got.metrics) != len(want) {
		t.Errorf("gauge count: got %d, want %d", len(got.metrics), len(want))
	}
	if t.Failed() {
		t.FailNow()
	}

	fleet := got.rows["intune.managed_device"]
	if len(fleet) != len(world.Users) {
		t.Fatalf("got %d devices for %d users", len(fleet), len(world.Users))
	}
	known := map[any]otlp.LogRecord{}
	absentSync, hasSync := false, false
	for i, row := range fleet {
		id, ok := row.Attrs["id"].(string)
		if !ok || id == "" || row.Attrs["user_principal_name"] != world.Users[i].UPN {
			t.Fatalf("device identity did not join shared tenant user")
		}
		if _, duplicate := known[id]; duplicate {
			t.Fatal("duplicate device identity")
		}
		known[id] = row
		if got.transports[row.EventName] != common.TransportBlob || !row.Time.Before(at) {
			t.Fatal("managed-device twin must carry blob source time")
		}
		if _, present := row.Attrs["partner_reported_threat_state"]; present {
			t.Fatal("blob twin acquired Graph-only threat state")
		}
		if _, ok := row.Attrs["is_encrypted"].(string); !ok {
			t.Fatal("encrypted flag is not a string")
		}
		if v, ok := row.Attrs["last_sync_date_time"]; ok {
			if _, err := time.Parse(time.RFC3339, v.(string)); err != nil {
				t.Fatal(err)
			}
			hasSync = true
		} else {
			absentSync = true
		}
	}
	if !hasSync || !absentSync {
		t.Fatal("fixture did not exercise optional sync timestamp")
	}
	for event, transport := range map[string]common.Transport{
		"intune.device_boot_security": common.TransportReportExport, "intune.device_attestation": common.TransportReportExport,
		"intune.device_encryption": common.TransportGraph, "intune.devices_without_compliance_policy": common.TransportReportExport,
		"intune.firewall_status": common.TransportReportExport, "intune.noncompliant_setting": common.TransportReportExport,
		"intune.defender_agent": common.TransportReportExport, "intune.device_malware_state": common.TransportGraph,
		"intune.device_hardware": common.TransportGraph,
	} {
		rows := got.rows[event]
		if len(rows) == 0 || got.transports[event] != transport {
			t.Fatalf("missing twin or wrong transport: %s", event)
		}
		for _, row := range rows {
			if _, ok := known[row.Attrs["device_id"]]; !ok || !row.Time.IsZero() {
				t.Fatalf("wrong identity or source time: %+v", row)
			}
			for _, val := range row.Attrs {
				if val == "" {
					t.Fatalf("empty optional field: %+v", row)
				}
			}
		}
	}
	total := func(name string) float64 {
		n := 0.0
		for _, p := range got.metrics[name].Numbers {
			n += p.Value
		}
		return n
	}
	for _, name := range []string{"intune.devices.count", "intune.compliance.devices", "intune.devices.overview.total", "intune.devices.sync_staleness_seconds", "intune.device_encryption.devices", "intune.device_encryption.policy_state"} {
		if n := total(name); n != float64(len(fleet)) {
			t.Errorf("%s: %v devices, want %d", name, n, len(fleet))
		}
	}
	assigned := float64(len(fleet)) - total("intune.devices_without_compliance_policy.devices")
	for _, name := range []string{"intune.compliance.policy.devices", "intune.compliance.policy.users", "intune.compliance.setting.devices"} {
		if n := total(name); n != assigned {
			t.Errorf("%s: %v assigned, want %v", name, n, assigned)
		}
	}
	failed := float64(len(got.rows["intune.noncompliant_setting"]))
	if total("intune.noncompliant_settings.count") != failed {
		t.Error("noncompliant setting count does not match its twins")
	}
	for _, row := range got.rows["intune.noncompliant_setting"] {
		if row.Attrs["setting_status"] != "not_compliant" || row.Attrs["setting_status_code"] != "4" || known[row.Attrs["device_id"]].Attrs["compliance_state"] != "noncompliant" {
			t.Errorf("setting does not match fleet compliance: %+v", row)
		}
	}
	entityStatus := map[any]otlp.LogRecord{}
	for _, row := range got.rows["intune.device_malware_state"] {
		entityStatus[row.Attrs["device_id"]] = row
	}
	for _, row := range got.rows["intune.defender_agent"] {
		entity := entityStatus[row.Attrs["device_id"]]
		if entity.Attrs["signature_update_overdue"] != "true" || row.Attrs["signature_update_overdue"] != "True" || row.Attrs["product_status_code"] != "32" || entity.Attrs["product_status_raw"] != "avSignaturesOutOfDate" || row.Attrs["product_status"] != entity.Attrs["product_status"] || row.Severity != otlp.SeverityWarn {
			t.Errorf("export and Graph Defender states disagree: %+v, %+v", row, entity)
		}
	}
	if len(got.intervals) != 16 {
		t.Errorf("registered %d collectors, want 16", len(got.intervals))
	}
	for _, c := range family.Collectors {
		if got.intervals[c.Name] != c {
			t.Errorf("missing registered collector %+v", c)
		}
	}

	first := got.metrics
	poll(time.Minute)
	if len(got.metrics) != len(want) || len(got.rows) != 0 {
		t.Fatal("expected standing gauges without a new source poll")
	}
	for name, cached := range first {
		cached.Numbers = slices.Clone(cached.Numbers)
		for i := range cached.Numbers {
			cached.Numbers[i].Time = at.Add(time.Minute)
		}
		if !reflect.DeepEqual(cached, got.metrics[name]) {
			t.Errorf("%s changed between polls or has a stale timestamp", name)
		}
	}
	poll(time.Minute)
	if len(got.metrics)+len(got.rows) != 0 {
		t.Fatal("duplicate observation at the same tick")
	}
	poll(15 * time.Minute)
	if len(got.metrics) != len(want) || len(got.rows["intune.managed_device"]) != 0 {
		t.Fatal("wrong 15-minute poll")
	}
	poll(30 * time.Minute)
	if len(got.metrics) != len(want) || len(got.rows["intune.device_malware_state"]) == 0 {
		t.Fatal("wrong 30-minute poll")
	}
	poll(time.Hour)
	if len(got.metrics) != len(want) || len(got.rows["intune.managed_device"]) != len(fleet) || len(got.rows["intune.device_hardware"]) != 0 {
		t.Fatal("wrong hourly poll")
	}
	for i, row := range got.rows["intune.managed_device"] {
		if row.Attrs["id"] != fleet[i].Attrs["id"] {
			t.Fatal("device IDs changed at repoll")
		}
	}
	poll(6 * time.Hour)
	if len(got.metrics) != len(want) || len(got.rows["intune.firewall_status"]) == 0 || len(got.rows["intune.device_hardware"]) != 0 {
		t.Fatal("wrong six-hour poll")
	}
	poll(24 * time.Hour)
	if len(got.metrics) != len(want) || len(got.rows["intune.device_hardware"]) != len(fleet) {
		t.Fatal("wrong daily poll")
	}
	metricNames := maps.Keys(got.metrics)
	for name := range metricNames {
		if _, ok := want[name]; !ok {
			t.Errorf("unexpected gauge %s", name)
		}
	}

	inGrace := func() bool {
		for _, p := range got.metrics["intune.devices.count"].Numbers {
			if p.Attrs["compliance_state"] == "in_grace_period" {
				return true
			}
		}
		return false
	}
	if !inGrace() {
		t.Fatal("fixture needs devices in grace before expiry")
	}
	poll(48 * time.Hour)
	poll(48*time.Hour + time.Minute)
	if inGrace() || total("intune.devices.count") != float64(len(fleet)) {
		t.Fatal("replacement snapshot retained expired grace rows or lost devices")
	}

	disabled, err := (Config{}).Build()
	if err != nil || !reflect.DeepEqual(disabled, common.Family{}) {
		t.Fatal("disabled family is not empty")
	}
}

func TestIntuneEventWindows(t *testing.T) {
	users := 250
	world, err := common.NewWorld("intune-event-contract", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	family, err := (Config{Enabled: true}).BuildWithRoster(world, sharedRoster(t, world, users))
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[any]bool)
	for _, u := range world.Users {
		ids[u.ID] = true
	}
	devices := map[any]bool{}
	seen := map[any]bool{}
	var enrollment, alerts int
	var got capture
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	for offset := time.Duration(0); offset < 30*24*time.Hour; offset += 5 * time.Minute {
		now := at.Add(offset)
		tick := &common.Tick{World: world, Now: now, Emitter: &got}
		got.reset()
		if err := family.Emit(context.Background(), tick); err != nil {
			t.Fatal(err)
		}
		for _, row := range got.rows["intune.managed_device"] {
			devices[row.Attrs["id"]] = true
		}
		for _, row := range got.rows["intune.enrollment_event"] {
			enrollment++
			a := row.Attrs
			if got.transports[row.EventName] != common.TransportGraph || row.Severity != otlp.SeverityWarn || now != now.Truncate(20*time.Minute) || !row.Time.After(now.Add(-35*time.Minute)) || row.Time.After(now.Add(-15*time.Minute)) {
				t.Fatalf("enrolment event outside sourced Graph window: %+v", row)
			}
			if !ids[a["user_id"]] || a["failure_category"] != "authentication" || a["enrollment_type"] != "windowsAzureADJoin" || a["operating_system"] != "Windows" || !strings.HasPrefix(row.Body, "enrollment failure: authentication") {
				t.Fatalf("wrong enrolment fields: %+v", row)
			}
			for _, key := range []string{"id", "correlation_id"} {
				v, ok := a[key].(string)
				if !ok || len(v) != 36 || seen[v] {
					t.Fatalf("absent or reused %s: %+v", key, row)
				}
				seen[v] = true
			}
			for _, key := range []string{"device_id", "os_version"} {
				if _, present := a[key]; present {
					t.Fatalf("failed pre-enrolment unexpectedly reported %s", key)
				}
			}
		}
		for _, row := range got.rows["intune.compliance_alert"] {
			alerts++
			a := row.Attrs
			if got.transports[row.EventName] != common.TransportBlob || row.Severity != otlp.SeverityWarn || now != now.Truncate(15*time.Minute) || !row.Time.After(now.Add(-20*time.Minute)) || row.Time.After(now.Add(-5*time.Minute)) || !devices[a["device_id"]] || !ids[a["intune_user_id"]] || a["alert_type"] != "Managed Device Not Compliant" {
				t.Fatalf("wrong compliance alert shape or device join: %+v", row)
			}
		}
		if len(got.rows["intune.enrollment_event"]) != 0 || len(got.rows["intune.compliance_alert"]) != 0 {
			got.reset()
			if err := family.Emit(context.Background(), tick); err != nil {
				t.Fatal(err)
			}
			if len(got.rows) != 0 {
				t.Fatal("same poll emitted the same event window twice")
			}
		}
	}
	if enrollment < 1 || enrollment > 20 || alerts < 1 || alerts > 20 {
		t.Fatalf("want sparse nonzero events over a month, got %d enrolment and %d compliance alerts", enrollment, alerts)
	}
}

// The pinned malware collector counts every Windows device towards the sweep
// limit, but only readable protection states contribute points or log twins.
func TestIntuneProtectionSweepEligibility(t *testing.T) {
	users := 3800
	world, err := common.NewWorld("intune-sweep", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	roster := sharedRoster(t, world, users)
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		count int
		sweep bool
	}{
		{"empty", 0, false},
		// Each 100 laptops include 80 Windows, two still awaiting check-in.
		// 3,750 includes exactly 3,000 Windows, with some unreadable.
		{"at limit", 3750, true},
		{"over limit", 3800, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			family, err := (Config{Enabled: true}).BuildWithRoster(world, roster[:tc.count])
			if err != nil {
				t.Fatal(err)
			}
			var got capture
			got.reset()
			if err := family.Emit(context.Background(), &common.Tick{World: world, Now: at, Emitter: &got}); err != nil {
				t.Fatal(err)
			}
			if _, ok := got.metrics["intune.malware.overview.total"]; !ok {
				t.Fatal("tenant overview missing")
			}
			want := 0
			if tc.sweep {
				for _, row := range got.rows["intune.managed_device"] {
					if row.Attrs["operating_system"] == "Windows" && row.Attrs["last_sync_date_time"] != nil {
						want++
					}
				}
				if want == 0 || want >= 3000 {
					t.Fatalf("fixture needs a partially readable fleet, got %d", want)
				}
			}
			if n := len(got.rows["intune.device_malware_state"]); n != want {
				t.Errorf("protection twins = %d, want %d", n, want)
			}
			for _, name := range []string{"intune.defender.protection_state", "intune.defender.product_status"} {
				if _, ok := got.metrics[name]; ok != (want > 0) {
					t.Errorf("%s present=%t for %d readable sweep rows", name, ok, want)
				}
			}
		})
	}
}
