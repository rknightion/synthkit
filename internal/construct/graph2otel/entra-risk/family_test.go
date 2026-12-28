// SPDX-License-Identifier: AGPL-3.0-only

package entrarisk_test

import (
	"context"
	"maps"
	"net/netip"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	entrarisk "github.com/rknightion/synthkit/internal/construct/graph2otel/entra-risk"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type entry struct {
	otlp.LogRecord
	transport common.Transport
}

type capture struct {
	logs      []entry
	metrics   []otlp.Metric
	intervals []common.Collector
}

func (c *capture) Log(t common.Transport, r otlp.LogRecord) { c.logs = append(c.logs, entry{r, t}) }
func (c *capture) Metric(m otlp.Metric)                     { c.metrics = append(c.metrics, m) }
func (c *capture) CollectorInterval(v common.Collector)     { c.intervals = append(c.intervals, v) }
func (*capture) ProcessMetric(otlp.Metric)                  { panic("risk has no process metrics") }
func (*capture) StartupLog(otlp.LogRecord)                  { panic("risk has no startup events") }
func (*capture) SeriesTotal()                               { panic("risk does not own the series total") }

func setup(t *testing.T) (common.Family, *common.World) {
	t.Helper()
	family, err := (entrarisk.Config{Enabled: true}).Build()
	if err != nil {
		t.Fatal(err)
	}
	n := 2500
	world, err := common.NewWorld("offline-risk-fixture", common.TenantConfig{UserCount: &n})
	if err != nil {
		t.Fatal(err)
	}
	return family, world
}

func poll(t *testing.T, f common.Family, w *common.World, now time.Time) capture {
	t.Helper()
	var c capture
	if err := f.Emit(context.Background(), &common.Tick{World: w, Now: now, Emitter: &c}); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRiskProjectionRejectsEmptyAndForeignTenantsWithoutConsumingPolls(t *testing.T) {
	family, world := setup(t)
	n := len(world.Users)
	foreign, err := common.NewWorld("offline-foreign-risk-fixture", common.TenantConfig{UserCount: &n})
	if err != nil {
		t.Fatal(err)
	}
	if foreign.TenantID == world.TenantID {
		t.Fatal("test requires distinct admitted tenants")
	}
	// The same source phase in both worlds makes an accidental switch capable
	// of publishing (and consuming) the real tenant's alert window.
	world.Seed, foreign.Seed = 1, 1
	epoch := time.Unix(0, 0).UTC()
	reject := func(label string, w *common.World, now time.Time) {
		t.Helper()
		var c capture
		err := family.Emit(context.Background(), &common.Tick{World: w, Now: now, Emitter: &c})
		if err == nil || len(c.intervals)+len(c.metrics)+len(c.logs) != 0 {
			t.Errorf("%s: want rejection without publication, got err=%v, intervals=%d, metrics=%d, logs=%d", label, err, len(c.intervals), len(c.metrics), len(c.logs))
		}
	}
	empty := *world
	empty.TenantID = ""
	first := epoch.Add(19 * time.Minute)
	reject("unbound empty tenant", &empty, first)
	if c := poll(t, family, world, first); len(c.metrics) == 0 {
		t.Error("empty tenant consumed the first admitted snapshot")
	}

	alertPoll := first.Add(time.Minute)
	reject("foreign tenant", foreign, alertPoll)
	alert := subjectRow(t, poll(t, family, world, alertPoll), "entra.security_alert")
	incidentPoll := epoch.Add(24 * time.Minute)
	reject("bound empty tenant", &empty, incidentPoll)
	incident := subjectRow(t, poll(t, family, world, incidentPoll), "entra.security_incident")
	if alert.Attrs["incident_id"] != incident.Attrs["id"] || incident.Attrs["created_time"] != alert.Time.Format(time.RFC3339) {
		t.Fatalf("rejected ticks broke the admitted alert/incident join: %v / %v", alert.Attrs, incident.Attrs)
	}
}

func TestRiskCaseIDIsCachedAcrossPollsAndFreshAcrossProjections(t *testing.T) {
	epoch := time.Unix(0, 0).UTC()
	for _, tc := range []struct {
		name                    string
		phase                   uint64
		alertPoll, incidentPoll time.Duration
	}{
		{"alert first", 1, 20 * time.Minute, 24 * time.Minute},
		{"incident first", 400, 30 * time.Minute, 24 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			family, world := setup(t)
			// Set the source phase so the epoch's case is visible on the given polls.
			world.Seed = tc.phase
			created := epoch.Add(time.Duration(tc.phase) * time.Second)
			observe := func(f common.Family) string {
				t.Helper()
				var alert, incident entry
				if tc.alertPoll < tc.incidentPoll {
					alert = subjectRow(t, poll(t, f, world, epoch.Add(tc.alertPoll)), "entra.security_alert")
					incident = subjectRow(t, poll(t, f, world, epoch.Add(tc.incidentPoll)), "entra.security_incident")
				} else {
					incident = subjectRow(t, poll(t, f, world, epoch.Add(tc.incidentPoll)), "entra.security_incident")
					alert = subjectRow(t, poll(t, f, world, epoch.Add(tc.alertPoll)), "entra.security_alert")
				}
				id, _ := incident.Attrs["id"].(string)
				n, err := strconv.ParseUint(id, 10, 63)
				if err != nil || n == 0 || strconv.FormatUint(n, 10) != id || alert.Attrs["incident_id"] != id {
					t.Fatalf("want one positive decimal case ID across both polls, got %v and %v", alert.Attrs["incident_id"], incident.Attrs["id"])
				}
				if !alert.Time.Equal(created) || !incident.Time.After(created) || incident.Attrs["created_time"] != created.Format(time.RFC3339) {
					t.Fatalf("want the same scheduled source case, got %v and %+v", alert.Time, incident)
				}
				return id
			}
			another, err := entrarisk.NewProjection(nil)
			if err != nil {
				t.Fatal(err)
			}
			if first, second := observe(family), observe(another); first == second {
				t.Fatalf("independent projections reused case ID %s for identical source inputs", first)
			}
		})
	}
}

func TestRiskSnapshotRepeatsByCollectorCadence(t *testing.T) {
	family, world := setup(t)
	disabled, err := (entrarisk.Config{}).Build()
	if err != nil || disabled.Emit != nil || len(disabled.Collectors) != 0 || len(disabled.Signals) != 0 {
		t.Fatalf("disabled family registered a port or signals: %+v (%v)", disabled, err)
	}
	want := map[string]time.Duration{
		"entra.risk": 15 * time.Minute, "entra.risk_detections": 30 * time.Minute,
		"entra.security_alerts": 10 * time.Minute, "entra.security_incidents": 12 * time.Minute,
	}
	registered := make(map[string]time.Duration)
	for _, c := range family.Collectors {
		if _, duplicate := registered[c.Name]; duplicate || c.Transport != common.TransportGraph {
			t.Fatalf("unexpected collector: %+v", c)
		}
		registered[c.Name] = c.Interval
	}
	if !maps.Equal(registered, want) {
		t.Errorf("registered %+v; want %+v", registered, want)
	}

	users := make(map[string]common.User)
	for _, u := range world.Users {
		users[u.ID] = u
	}
	start := time.Date(2026, time.December, 3, 12, 0, 0, 0, time.UTC)
	previous := map[any]bool{}
	var standing map[[2]any]float64
	for _, step := range []struct {
		offset      time.Duration
		poll, gauge bool
	}{
		{offset: 0, poll: true, gauge: true},
		{offset: 0},
		{offset: 14 * time.Minute, gauge: true},
		{offset: 14 * time.Minute},
		{offset: 15 * time.Minute, poll: true, gauge: true},
		{offset: 10 * time.Minute},
	} {
		now := start.Add(step.offset)
		c := poll(t, family, world, now)
		if !reflect.DeepEqual(c.intervals, family.Collectors) {
			t.Errorf("expected interval observations = %+v", c.intervals)
		}
		counts := map[[2]any]float64{}
		seen := map[any]bool{}
		for _, row := range c.logs {
			if row.EventName != "entra.risky_user" {
				continue
			}
			if !step.poll {
				t.Fatalf("duplicate/off-grid twin at %v", step.offset)
			}
			a := row.Attrs
			id, _ := a["id"].(string)
			u, exists := users[id]
			if !exists || a["user_principal_name"] != u.UPN || a["user_display_name"] != u.DisplayName || seen[id] {
				t.Fatalf("twin identity does not uniquely join the world: %+v", a)
			}
			seen[id] = true
			if row.transport != common.TransportGraph || !row.Time.IsZero() || a["is_deleted"] != false || a["is_processing"] != false {
				t.Fatalf("Graph snapshot must omit source time and retain observed false flags: %+v", row)
			}
			counts[[2]any{a["risk_level"], a["risk_state"]}]++
		}
		if step.poll {
			if len(seen) < 2 || len(previous) > 0 && !maps.Equal(previous, seen) {
				t.Fatalf("expected the same risky subset at %v: got %d, previous %d", step.offset, len(seen), len(previous))
			}
			previous, standing = seen, counts
		}
		if !step.gauge {
			if len(c.metrics) != 0 {
				t.Fatalf("duplicate or backdated gauge at %v", step.offset)
			}
			continue
		}
		if len(c.metrics) != 1 {
			t.Fatalf("want one risk gauge at %v, got %v", step.offset, c.metrics)
		}
		counts = maps.Clone(standing)
		m := c.metrics[0]
		if m.Name != "entra.risky_users.total" || m.Kind != otlp.MetricGauge || m.Unit != "{user}" {
			t.Fatalf("wrong native descriptor: %+v", m)
		}
		for _, p := range m.Numbers {
			key := [2]any{p.Attrs["risk_level"], p.Attrs["risk_state"]}
			if len(p.Attrs) != 2 || p.Value <= 0 || p.Value != counts[key] || !p.Time.Equal(now) {
				t.Fatalf("point does not match the most recent poll at %v: %+v", now, p)
			}
			delete(counts, key)
		}
		if len(counts) > 0 {
			t.Fatalf("buckets missing from gauge: %v", counts)
		}
	}
}

func TestRiskSnapshotDropsExpiredUser(t *testing.T) {
	users := 1
	world, err := common.NewWorld("offline-risk-expiry", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	world.Seed = 1
	family, err := (entrarisk.Config{Enabled: true}).Build()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Unix(0, 0).UTC().Add(30 * time.Minute)
	first := poll(t, family, world, start)
	twin := subjectRow(t, first, "entra.risky_user")
	assertSubjectGauge(t, first, "entra.risky_users.total", "{user}", start, twin)
	for _, offset := range []time.Duration{0, time.Minute} {
		at := start.Add(7*24*time.Hour + offset)
		if c := poll(t, family, world, at); len(c.metrics)+len(c.logs) != 0 {
			t.Fatalf("expired risky user still appears at %v: %+v", at, c)
		}
	}
}

func TestRiskStreamsKeepSourceTimesAndIncidentJoins(t *testing.T) {
	family, world := setup(t)
	users := make(map[string]string)
	for _, u := range world.Users {
		users[u.ID] = u.UPN
	}
	start := time.Date(2026, time.December, 3, 12, 0, 0, 0, time.UTC)
	// The pinned alert and incident mappers preserve positive decimal source
	// identifiers as strings, not numbers or GUIDs.
	decimalID := regexp.MustCompile(`^[1-9][0-9]*$`)
	alerts := map[string]time.Time{}
	incidents := map[string]entry{}
	seenIDs := map[any]bool{}
	detections := 0
	for now := start; now.Before(start.Add(6 * 24 * time.Hour)); now = now.Add(time.Minute) {
		c := poll(t, family, world, now)
		for _, row := range c.logs {
			if row.EventName == "entra.risky_user" {
				continue
			}
			a := row.Attrs
			id, _ := a["id"].(string)
			if row.transport != common.TransportGraph || row.Time.IsZero() || now.Sub(row.Time) < 15*time.Minute || id == "" || seenIDs[id] {
				t.Fatalf("event lost provenance, publication lag, or uniqueness: %+v at %v", row, now)
			}
			seenIDs[id] = true
			for _, absent := range []string{"risk_type", "request_id", "correlation_id", "user_agent", "mitre_techniques", "assigned_to", "alert_ids", "evidence_count", "tenant_id", "ingest_transport"} {
				if _, exists := a[absent]; exists {
					t.Fatalf("unexpected %q on %+v", absent, row)
				}
			}
			var interval time.Duration
			switch row.EventName {
			case "entra.risk_detection":
				interval = 30 * time.Minute
				detections++
				uid, _ := a["user_id"].(string)
				if users[uid] == "" || a["user_principal_name"] != users[uid] || a["risk_event_type"] != "anonymizedIPAddress" || a["risk_level"] != "medium" || a["risk_state"] != "atRisk" || row.Severity != otlp.SeverityWarn || !strings.Contains(row.Body, users[uid]) {
					t.Fatalf("detection did not carry the pinned passive category and shared user: %+v", row)
				}
				ip, _ := a["ip_address"].(string)
				if addr, err := netip.ParseAddr(ip); err != nil || !(netip.MustParsePrefix("192.0.2.0/24").Contains(addr) || netip.MustParsePrefix("198.51.100.0/24").Contains(addr) || netip.MustParsePrefix("203.0.113.0/24").Contains(addr)) {
					t.Fatalf("expected a documentation IP, got %q", ip)
				}
			case "entra.security_alert":
				interval = 10 * time.Minute
				if a["status"] != "new" || a["service_source"] != "identityProtection" || a["incident_id"] == nil || row.Severity != otlp.SeverityWarn {
					t.Fatalf("wrong alert status, source, link or severity: %+v", row)
				}
				link, ok := a["incident_id"].(string)
				if !ok || !decimalID.MatchString(link) {
					t.Errorf("alert incident_id has type/value %T %v, want a positive decimal string", a["incident_id"], a["incident_id"])
				}
				alerts[link] = row.Time
			case "entra.security_incident":
				interval = 12 * time.Minute
				if !decimalID.MatchString(id) {
					t.Errorf("incident id has type/value %T %v, want a positive decimal string", a["id"], a["id"])
				}
				if a["last_update_time"] != row.Time.Format(time.RFC3339) || a["status"] != "active" || row.Severity != otlp.SeverityWarn {
					t.Fatalf("incident timestamp must be the source update time: %+v", row)
				}
				incidents[id] = row
			default:
				t.Fatalf("unexpected stream %q", row.EventName)
			}
			if now.Sub(row.Time) >= 15*time.Minute+interval || !now.Equal(now.Truncate(interval)) {
				t.Fatalf("%s emitted off cadence or outside its source window at %v: %v", row.EventName, now, row.Time)
			}
		}
	}
	if detections < 10 || detections > 20 || len(alerts) < 2 || len(incidents) < 2 {
		t.Fatalf("want sparse but non-empty streams, got %d detections, %d alerts, %d incidents", detections, len(alerts), len(incidents))
	}
	joined := 0
	for id, alertTime := range alerts {
		inc, exists := incidents[id]
		if !exists {
			continue
		} // one side can fall just outside the observation window
		if !inc.Time.After(alertTime) || inc.Attrs["created_time"] != alertTime.Format(time.RFC3339) {
			t.Fatalf("linked records disagree on source time: %v / %+v", alertTime, inc)
		}
		joined++
	}
	if joined < 2 || joined < len(alerts)-1 || joined < len(incidents)-1 {
		t.Fatalf("only %d alert/incident joins for %d/%d records", joined, len(alerts), len(incidents))
	}
}
