// SPDX-License-Identifier: AGPL-3.0-only

package entradirectory

import (
	"context"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type capture struct {
	common.Emitter
	metrics   map[string][]otlp.NumberPoint
	logs      map[string][]otlp.LogRecord
	intervals []common.Collector
}

func (c *capture) Metric(m otlp.Metric) { c.metrics[m.Name] = append(c.metrics[m.Name], m.Numbers...) }
func (c *capture) CollectorInterval(collector common.Collector) {
	c.intervals = append(c.intervals, collector)
}
func (c *capture) Log(transport common.Transport, record otlp.LogRecord) {
	if transport != common.TransportGraph {
		panic("directory log did not use Graph transport")
	}
	c.logs[record.EventName] = append(c.logs[record.EventName], record)
}

func sampleWorld(t *testing.T, users int) *common.World {
	t.Helper()
	w, err := common.NewWorld("directory-proof", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func collect(t *testing.T, f common.Family, w *common.World, now time.Time) *capture {
	t.Helper()
	c := &capture{metrics: map[string][]otlp.NumberPoint{}, logs: map[string][]otlp.LogRecord{}}
	if err := f.Emit(context.Background(), &common.Tick{World: w, Now: now, Emitter: c}); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestBuildProjectsDirectory(t *testing.T) {
	f, err := (Config{Enabled: true}).Build()
	if err != nil {
		t.Fatal(err)
	}
	c := collect(t, f, sampleWorld(t, 25), time.Date(2026, 1, 1, 3, 2, 0, 0, time.UTC))
	if len(f.Collectors) != 12 || len(c.intervals) != 12 || len(c.metrics["entra.organization.info"]) != 1 || len(c.logs["entra.user_registration"]) != 25 {
		t.Errorf("incomplete directory snapshot: collectors=%v intervals=%v registrations=%d", f.Collectors, c.intervals, len(c.logs["entra.user_registration"]))
	}
}

func TestCensusAndRegistrationAgree(t *testing.T) {
	w := sampleWorld(t, 2000)
	f, err := (Config{Enabled: true}).BuildWithApplications(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := collect(t, f, w, time.Date(2026, 1, 1, 3, 2, 0, 0, time.UTC))
	sum := func(name, axis string) float64 {
		var n float64
		for _, p := range c.metrics[name] {
			if axis == "" || p.Attrs[axis] != nil {
				n += p.Value
			}
		}
		return n
	}
	for _, axis := range []string{"account_enabled", "user_type", "on_premises_sync_enabled"} {
		if got := sum("entra.users.total", axis); got != float64(len(w.Users)) {
			t.Errorf("user axis %s totals %v, want %d", axis, got, len(w.Users))
		}
	}
	if got := sum("entra.users.population", ""); got != float64(len(w.Users)) {
		t.Errorf("joint user count = %v, want %d", got, len(w.Users))
	}
	objects := map[string]float64{}
	for _, p := range c.metrics["entra.directory.objects.total"] {
		objects[p.Attrs["type"].(string)] = p.Value
	}
	for _, axis := range []string{"group_type", "membership_type", "security_enabled", "mail_enabled"} {
		if got := sum("entra.groups.total", axis); got <= 0 || got != objects["group"] {
			t.Errorf("group axis %s totals %v, directory count %v", axis, got, objects["group"])
		}
	}
	for _, m := range []string{"entra.devices.total", "entra.devices.compliance.total", "entra.devices.managed.total", "entra.devices.os.total"} {
		if got := sum(m, ""); got <= 0 || got != objects["device"] {
			t.Errorf("%s totals %v, directory count %v", m, got, objects["device"])
		}
	}
	records := c.logs["entra.user_registration"]
	if len(records) == 0 {
		t.Fatal("missing MFA registration census")
	}
	users := map[string]string{}
	for _, u := range w.Users {
		users[u.ID] = u.UPN
	}
	byType := map[any]map[string]float64{}
	for _, rec := range records {
		id, ok := rec.Attrs["id"].(string)
		upn, exists := users[id]
		if !ok || !exists || rec.Attrs["user_principal_name"] != upn {
			t.Fatal("MFA twin without a unique matching world user")
		}
		delete(users, id)
		typ := rec.Attrs["user_type"]
		if byType[typ] == nil {
			byType[typ] = map[string]float64{}
		}
		for _, key := range []string{"mfa_registered", "mfa_capable", "sspr_registered", "sspr_enabled", "sspr_capable", "passwordless_capable"} {
			if rec.Attrs[key] == "true" {
				byType[typ][key]++
			}
		}
	}
	if got := len(c.metrics["entra.mfa.registration.users.total"]); got != 6*len(byType) {
		t.Errorf("MFA status series = %d, want %d", got, 6*len(byType))
	}
	for _, p := range c.metrics["entra.mfa.registration.users.total"] {
		if want := byType[p.Attrs["user_type"]][p.Attrs["status"].(string)]; p.Value != want {
			t.Errorf("MFA %v = %v, log census %v", p.Attrs, p.Value, want)
		}
	}
	var licensed float64
	for _, p := range c.metrics["entra.users.population"] {
		if p.Attrs["user_type"] == "member" && p.Attrs["account_enabled"] == "true" {
			licensed = p.Value
		}
	}
	if consumed, enabled := sum("entra.license.consumed", ""), sum("entra.license.enabled", ""); consumed != licensed || enabled < consumed || consumed == 0 {
		t.Errorf("licence seats: consumed %v, enabled %v, licensed members %v", consumed, enabled, licensed)
	}
	for _, p := range c.metrics["entra.users.total"] {
		if p.Attrs["account_enabled"] == "true" && p.Value != float64(len(records)) {
			t.Errorf("registration census has %d records for %v enabled accounts", len(records), p.Value)
		}
	}
}

func TestOmitUnobservedDirectoryMeasurements(t *testing.T) {
	now := time.Date(2026, 1, 1, 3, 2, 0, 0, time.UTC)
	observe := func(users int) *capture {
		f, err := (Config{Enabled: true}).BuildWithApplications(nil)
		if err != nil {
			t.Fatal(err)
		}
		return collect(t, f, sampleWorld(t, users), now)
	}
	cloud := observe(25)
	points := cloud.metrics["entra.organization.on_premises_sync_enabled"]
	if len(points) != 1 || points[0].Value != 0 {
		t.Fatalf("cloud-only tenant must report an observed sync-disabled zero, got %v", points)
	}
	for _, name := range []string{"entra.directory.sync.last_sync_age_seconds", "entra.directory.sync.errors.total", "entra.deleted_items.count"} {
		if _, exists := cloud.metrics[name]; exists {
			t.Errorf("cloud-only tenant with empty recycle bin emitted %s", name)
		}
	}
	clean := observe(300).metrics["entra.directory.sync.errors.total"]
	if len(clean) != 1 || clean[0].Value != 0 || clean[0].Attrs["category"] != "none" || clean[0].Attrs["property_causing_error"] != "none" {
		t.Fatalf("expected explicit zero on a successful empty hybrid sweep, got %v", clean)
	}
	hybrid := observe(2000)
	assertOmitted := func(a attrs, keys ...string) {
		for _, key := range keys {
			if _, exists := a[key]; exists {
				t.Errorf("unexpected unobserved attribute %q", key)
			}
		}
	}
	var absentPrivileged, absentMethods, neverSignedIn bool
	for _, rec := range hybrid.logs["entra.privileged_group"] {
		if rec.Attrs["accessible"] == "false" {
			absentPrivileged = true
			assertOmitted(rec.Attrs, "member_count")
			for _, p := range hybrid.metrics["entra.privileged_groups.members.total"] {
				if p.Attrs["group_id"] == rec.Attrs["group_id"] {
					t.Error("missing privileged group emitted a member-count gauge")
				}
			}
		} else {
			assertOmitted(rec.Attrs, "reason")
		}
	}
	for _, rec := range hybrid.logs["entra.user_registration"] {
		if rec.Attrs["mfa_registered"] == "false" {
			absentMethods = true
			assertOmitted(rec.Attrs, "methods_registered", "system_preferred_auth_methods", "user_preferred_secondary_method", "last_updated")
		}
	}
	for _, rec := range hybrid.logs["entra.app_signin_activity"] {
		assertOmitted(rec.Attrs, "service_principal_object_id", "last_non_interactive_sign_in_date_time", "last_successful_sign_in_date_time")
		if rec.Severity == otlp.SeverityWarn && rec.Attrs["last_sign_in_date_time"] == nil {
			neverSignedIn = true
			assertOmitted(rec.Attrs, "last_sign_in_date_time", "last_sign_in_request_id")
		}
	}
	if !absentPrivileged || !absentMethods || !neverSignedIn {
		t.Fatalf("missing omission witnesses: privileged=%t methods=%t never signed in=%t", absentPrivileged, absentMethods, neverSignedIn)
	}
}

func TestCollectorCadenceAndInventoryTwins(t *testing.T) {
	f, err := (Config{Enabled: true}).BuildWithApplications(nil)
	if err != nil {
		t.Fatal(err)
	}
	type expectation struct {
		interval int
		metric   string
		event    string
	}
	want := map[string]expectation{
		"entra.deleted_items":     {30, "entra.deleted_items.count", "entra.deleted_item"},
		"entra.devices":           {15, "entra.devices.total", ""},
		"entra.directory_counts":  {5, "entra.directory.objects.total", ""},
		"entra.domains":           {15, "entra.domains.total", "entra.domain"},
		"entra.groups":            {5, "entra.groups.total", ""},
		"entra.licensing":         {15, "entra.license.consumed", "entra.license_group_error"},
		"entra.mfa_registration":  {60, "entra.mfa.registration.users.total", "entra.user_registration"},
		"entra.organization":      {15, "entra.organization.info", ""},
		"entra.privileged_groups": {5, "entra.privileged_groups.accessible", "entra.privileged_group"},
		"entra.signin_activity":   {60, "entra.app.signin.summary.total", "entra.app_signin_activity"},
		"entra.syncerrors":        {360, "entra.directory.sync.errors.total", "entra.directory_sync_error"},
		"entra.users":             {15, "entra.users.total", ""},
	}
	if len(f.Collectors) != len(want) {
		t.Fatalf("registered %d collectors, want %d", len(f.Collectors), len(want))
	}
	seen := map[string]bool{}
	for _, c := range f.Collectors {
		if seen[c.Name] || c.Interval != time.Duration(want[c.Name].interval)*time.Minute || c.Transport != common.TransportGraph {
			t.Errorf("unexpected collector registration %+v", c)
		}
		seen[c.Name] = true
	}
	w := sampleWorld(t, 2000)
	start := time.Date(2026, 1, 1, 3, 2, 0, 0, time.UTC)
	initial := collect(t, f, w, start)
	for _, e := range want {
		if len(initial.metrics[e.metric]) == 0 || (e.event != "" && len(initial.logs[e.event]) == 0) {
			t.Errorf("initial poll lacks %s or its twin %q", e.metric, e.event)
		}
	}
	for minute := 1; minute <= 360; minute++ {
		at := start.Add(time.Duration(minute) * time.Minute)
		c := collect(t, f, w, at)
		// Age changes only on the 15-minute organisation poll, even when
		// the five-minute census refreshes. The observation time still advances.
		const age = "entra.organization.age_days"
		points := c.metrics[age]
		expected := start.Add(time.Duration(minute/15*15)*time.Minute).Sub(start.AddDate(-3, 0, 0)).Hours() / 24
		if len(points) != 1 || points[0].Value != expected || !points[0].Time.Equal(at) {
			t.Fatalf("minute %d: organisation age %v, want %v at %v", minute, points, expected, at)
		}
		for _, e := range want {
			due := minute%e.interval == 0
			if n := len(c.metrics[e.metric]); n != len(initial.metrics[e.metric]) {
				t.Fatalf("minute %d: %s has %d points, want %d", minute, e.metric, n, len(initial.metrics[e.metric]))
			}
			if e.event != "" {
				records := c.logs[e.event]
				if (len(records) != 0) != due || (due && len(records) != len(initial.logs[e.event])) {
					t.Fatalf("minute %d: %s repeated %d records, initial poll had %d", minute, e.event, len(records), len(initial.logs[e.event]))
				}
				for _, rec := range records {
					if !rec.Time.IsZero() {
						t.Errorf("%s inventory twin assigned an event timestamp", e.event)
					}
				}
			}
			for _, p := range c.metrics[e.metric] {
				if !p.Time.Equal(at) {
					t.Errorf("%s point timestamp = %v, want %v", e.metric, p.Time, at)
				}
			}
		}
	}
	if duplicate := collect(t, f, w, start.Add(6*time.Hour)); len(duplicate.metrics)+len(duplicate.logs) != 0 {
		t.Fatal("duplicate tick repeated directory snapshots")
	}
}

func TestRecycleBinSnapshotExpires(t *testing.T) {
	f, err := (Config{Enabled: true}).Build()
	if err != nil {
		t.Fatal(err)
	}
	w := sampleWorld(t, 100)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	const metric = "entra.deleted_items.count"
	initial := collect(t, f, w, start)
	if len(initial.metrics[metric]) != 1 || len(initial.logs["entra.deleted_item"]) != 1 {
		t.Fatal("missing recoverable user")
	}
	// The next poll sees a fully expired bin. A subsequent reader must not
	// resurrect the previous count or report a fabricated zero.
	for _, offset := range []time.Duration{30 * 24 * time.Hour, 30*24*time.Hour + time.Minute} {
		got := collect(t, f, w, start.Add(offset))
		if len(got.metrics[metric]) != 0 || len(got.logs["entra.deleted_item"]) != 0 || len(got.metrics["entra.users.total"]) == 0 {
			t.Fatalf("unexpected directory snapshot at %s", offset)
		}
	}
}
