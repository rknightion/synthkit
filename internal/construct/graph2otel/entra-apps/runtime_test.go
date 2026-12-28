// SPDX-License-Identifier: AGPL-3.0-only

package entraapps

import (
	"maps"
	"slices"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type appCapture struct {
	common.Emitter
	intervals []common.Collector
	metrics   map[string]otlp.Metric
	logs      map[string][]otlp.LogRecord
}

func (c *appCapture) CollectorInterval(collector common.Collector) {
	c.intervals = append(c.intervals, collector)
}
func (c *appCapture) Metric(m otlp.Metric) {
	if _, exists := c.metrics[m.Name]; exists {
		panic("duplicate application gauge")
	}
	c.metrics[m.Name] = m
}
func (c *appCapture) Log(transport common.Transport, r otlp.LogRecord) {
	if transport != common.TransportGraph || !r.Time.IsZero() {
		panic("application inventory must use Graph and leave source time absent")
	}
	c.logs[r.EventName] = append(c.logs[r.EventName], r)
}

func TestApplicationCollectors(t *testing.T) {
	disabled, err := (Config{}).BuildWithInventory(nil)
	if err != nil || disabled.Emit != nil || len(disabled.Collectors)+len(disabled.Signals) != 0 {
		t.Fatalf("disabled projection: %+v, %v", disabled, err)
	}
	config := Config{Enabled: true}
	if _, err := config.BuildWithInventory(nil); err == nil {
		t.Fatal("enabled projection accepted missing inventory")
	}
	world, facts := testInventory(t, "application-polls")
	f, err := config.BuildWithInventory(facts)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]time.Duration{
		"entra.app_ownership": 6 * time.Hour, "entra.credential_expiry": 15 * time.Minute,
		"entra.agent_governance": 15 * time.Minute, "entra.consent": 15 * time.Minute,
	}
	for _, c := range f.Collectors {
		if interval, ok := want[c.Name]; !ok || interval != c.Interval || c.Transport != common.TransportGraph {
			t.Fatalf("wrong collector: %+v", c)
		}
		delete(want, c.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing collectors: %v", want)
	}
	first := snapshotTime.Add(2 * time.Minute)
	collect := func(elapsed time.Duration, metrics, events int) *appCapture {
		t.Helper()
		out := &appCapture{metrics: make(map[string]otlp.Metric), logs: make(map[string][]otlp.LogRecord)}
		now := first.Add(elapsed)
		polls := &common.PollBatch{}
		if err := f.Emit(t.Context(), &common.Tick{World: world, Now: now, Emitter: out, Polls: polls}); err != nil {
			t.Fatal(err)
		}
		if len(out.metrics) != metrics {
			t.Fatalf("at %s: got %d application gauges, want %d", elapsed, len(out.metrics), metrics)
		}
		if events == 0 && len(polls.Completed()) != 0 {
			t.Fatalf("at %s: gauge observation recorded a source poll", elapsed)
		}
		if !slices.Equal(out.intervals, f.Collectors) || len(out.logs) != events {
			t.Fatalf("at %s: intervals=%v metrics=%v events=%v", elapsed, out.intervals, slices.Sorted(maps.Keys(out.metrics)), slices.Sorted(maps.Keys(out.logs)))
		}
		for _, m := range out.metrics {
			for _, p := range m.Numbers {
				if !p.Time.Equal(now) || !p.Start.IsZero() {
					t.Errorf("stale %s at %s", m.Name, elapsed)
				}
			}
		}
		return out
	}
	initial := collect(0, 10, 8)
	for _, name := range []string{"entra.agent_blueprint", "entra.agent_identity"} {
		for _, row := range initial.logs[name] {
			if row.Attrs["created_by_app_id"] != string(facts.Applications[0].App.AppID) {
				t.Errorf("maker does not join workflow application: %v", row.Attrs)
			}
		}
	}
	for _, row := range initial.logs["entra.app_credential"] {
		identifier, _ := row.Attrs["custom_key_identifier"].(string)
		if (identifier != "") != (row.Attrs["credential_type"] == "certificate") {
			t.Errorf("wrong public identifier presence: %v", row.Attrs)
		}
	}
	foreign, _ := testInventory(t, "other-app-polls")
	if err := f.Emit(t.Context(), &common.Tick{World: foreign, Now: first.Add(time.Hour)}); err == nil {
		t.Fatal("accepted a foreign tenant after initial poll")
	}
	// graph2otel 752c2ae internal/telemetry/emitter.go observes the last
	// snapshot independently of the source poll. Only logs wait for a poll.
	checkStanding := func(got *appCapture) {
		t.Helper()
		for name, m := range initial.metrics {
			points := got.metrics[name].Numbers
			if len(points) == 0 || len(points) != len(m.Numbers) {
				t.Fatalf("missing points for %s", name)
			}
			for i, p := range m.Numbers {
				if !p.Time.Equal(first) || p.Value != points[i].Value || !maps.Equal(p.Attrs, points[i].Attrs) {
					t.Fatalf("changed observation for %s: %+v vs %+v", name, p, points[i])
				}
			}
		}
	}
	six := collect(6*time.Minute, 10, 0)
	checkStanding(six)
	checkStanding(collect(15*time.Minute-time.Second, 10, 0))
	next := collect(15*time.Minute, 10, 5)
	checkStanding(next)
	collect(15*time.Minute, 0, 0)
	collect(14*time.Minute, 0, 0)
	checkStanding(collect(16*time.Minute, 10, 0))
	repeat := collect(6*time.Hour, 10, 8)
	checkStanding(repeat)
	for _, m := range six.metrics {
		for _, p := range m.Numbers {
			if !p.Time.Equal(first.Add(6 * time.Minute)) {
				t.Fatalf("later observation rewrote %s", m.Name)
			}
		}
	}
	// Observe a late poll just before the reporting credential expires at
	// midnight. The reader sees the new bucket only after the next poll.
	expired := func(out *appCapture) float64 {
		t.Helper()
		for _, p := range out.metrics["entra.credentials.expiring.total"].Numbers {
			if p.Attrs["credential_type"] == "secret" && p.Attrs["owner_type"] == "application" && p.Attrs["expiry_bucket"] == "expired" {
				return p.Value
			}
		}
		t.Fatal("missing expired secret bucket")
		return 0
	}
	// The preceding observation was on day one. Both poll clocks have
	// advanced, so even the six-hour ownership logs are due exactly once.
	late := collect(6*day-10*time.Minute, 10, 8)
	if len(late.logs["entra.application"]) != len(initial.logs["entra.application"]) {
		t.Fatal("late poll did not emit exactly one ownership snapshot")
	}
	if len(late.logs["entra.consent_grant"]) != 2 || expired(late) != 0 || expired(collect(6*day-time.Minute, 10, 0)) != 0 {
		t.Fatal("late poll replayed grants or refreshed expiry between polls")
	}
	if expired(collect(6*day, 10, 8)) != 1 || expired(collect(6*day+time.Minute, 10, 0)) != 1 || expired(late) != 0 {
		t.Fatal("expiry refresh was lost or rewrote the previous snapshot")
	}
	for event, rows := range initial.logs {
		if len(repeat.logs[event]) != len(rows) {
			t.Errorf("changed population for %s", event)
		}
	}
	if len(next.logs["entra.application"]) != 0 || len(next.logs["entra.agent_identity"]) != len(facts.Agents) || len(next.logs["entra.app_credential"]) == 0 {
		t.Fatal("wrong application poll cadence")
	}
	grant := next.metrics["entra.consent.grants.total"]
	if grant.Kind != otlp.MetricGauge || grant.Unit != "{grant}" || len(grant.Numbers) != 4 {
		t.Fatalf("wrong consent gauge: %+v", grant)
	}
	counts := map[[2]any]float64{
		{"delegated", "privileged"}: 1, {"application", "privileged"}: 1,
		{"delegated", "standard"}: float64(len(world.Users)), {"application", "standard"}: float64(len(facts.Applications) - 1),
	}
	for _, p := range grant.Numbers {
		key := [2]any{p.Attrs["consent_type"], p.Attrs["privilege"]}
		if n, ok := counts[key]; !ok || n != p.Value || len(p.Attrs) != 2 {
			t.Fatalf("wrong grant classification: %+v", p)
		}
		delete(counts, key)
	}
	client := facts.Applications[0].Principal
	grants := next.logs["entra.consent_grant"]
	if len(grants) != 2 || len(initial.logs["entra.consent_grant"]) != 2 {
		t.Fatal("only the two privileged grants should have twins at each poll")
	}
	for i, row := range grants {
		a := row.Attrs
		if row.Severity != otlp.SeverityWarn || a["privilege"] != "privileged" || a["resource_id"] != string(facts.Resource.ObjectID) || a["id"] == nil || !maps.Equal(a, initial.logs["entra.consent_grant"][i].Attrs) {
			t.Fatalf("invalid or unstable consent twin: %+v", row)
		}
	}
	d, a := grants[0].Attrs, grants[1].Attrs
	if d["consent_type"] != "delegated" || d["client_id"] != string(client.ObjectID) || d["principal_id"] != string(client.OwnerUserID) || d["scope"] != "Mail.Read" || len(d) != 7 {
		t.Errorf("delegated grant: %v", d)
	}
	if a["consent_type"] != "application" || a["principal_id"] != string(client.ObjectID) || a["principal_display_name"] != client.DisplayName || a["principal_type"] != "ServicePrincipal" ||
		a["resource_label"] != "microsoft_graph" || a["resource_display_name"] != facts.Resource.DisplayName || a["app_role"] != "Mail.Send" || a["app_role_id"] == nil || a["id"] == d["id"] || len(a) != 11 {
		t.Errorf("application grant: %v", a)
	}
}
