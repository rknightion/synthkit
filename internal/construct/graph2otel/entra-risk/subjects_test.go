// SPDX-License-Identifier: AGPL-3.0-only

package entrarisk_test

import (
	"context"
	"testing"
	"time"

	entrarisk "github.com/rknightion/synthkit/internal/construct/graph2otel/entra-risk"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestSharedRiskSubjects(t *testing.T) {
	var worlds []*common.World
	var inventories []*directoryfacts.ApplicationInventory
	ids := map[string]bool{}
	for _, name := range []string{"offline-risk-one", "offline-risk-two"} {
		n := 0
		w, err := common.NewWorld(name, common.TenantConfig{UserCount: &n})
		if err != nil {
			t.Fatal(err)
		}
		w.Seed = 1 // Same phase for both tenants; not a source of subject IDs.
		i, err := directoryfacts.NewApplicationInventory(w)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range i.Applications {
			for _, id := range []string{string(p.App.AppID), string(p.App.ObjectID), string(p.Principal.ObjectID)} {
				if ids[id] {
					t.Fatalf("test requires separate subject namespaces and tenants: %s", id)
				}
				ids[id] = true
			}
		}
		for _, a := range i.Agents {
			if ids[string(a.ID)] {
				t.Fatalf("test requires a distinct agent identity: %s", a.ID)
			}
			ids[string(a.ID)] = true
		}
		worlds, inventories = append(worlds, w), append(inventories, &i)
	}
	if worlds[0].TenantID == worlds[1].TenantID {
		t.Fatal("test requires distinct tenants")
	}

	start := time.Unix(0, 0).UTC().Add(30 * time.Minute)
	for j, w := range worlds {
		inventory := inventories[j]
		f, err := (entrarisk.Config{Enabled: true}).BuildWithInventory(inventory)
		if err != nil {
			t.Fatal(err)
		}
		for _, sample := range []struct {
			now      time.Time
			enriched bool
		}{{start, true}, {start.Add(1000 * 24 * time.Hour), false}} {
			c := poll(t, f, w, sample.now)
			sp := subjectRow(t, c, "entra.risky_service_principal")
			d := subjectRow(t, c, "entra.service_principal_risk_detection")
			agent := subjectRow(t, c, "entra.risky_agent")
			ad := subjectRow(t, c, "entra.agent_risk_detection")
			var matched bool
			for _, pair := range inventory.Applications {
				if sp.Attrs["id"] != string(pair.Principal.ObjectID) {
					continue
				}
				matched = true
				if sp.Attrs["app_id"] != string(pair.App.AppID) || sp.Attrs["display_name"] != pair.Principal.DisplayName || d.Attrs["service_principal_id"] != sp.Attrs["id"] {
					t.Fatalf("workload join uses the wrong identity namespace: twin=%v detection=%v", sp.Attrs, d.Attrs)
				}
				if sample.enriched {
					if d.Attrs["app_id"] != sp.Attrs["app_id"] || d.Attrs["service_principal_name"] != sp.Attrs["display_name"] || d.Attrs["source"] != "IdentityProtection" || d.Attrs["detection_timing_type"] != "offline" {
						t.Fatalf("enriched workload detection does not match the shared principal: %v", d.Attrs)
					}
				} else {
					assertAbsent(t, d, "app_id", "service_principal_name", "source", "detection_timing_type")
				}
			}
			if !matched {
				t.Fatalf("workload twin does not use a principal object ID from its own tenant: %v", sp.Attrs)
			}
			a := inventory.Agents[0]
			if agent.Attrs["id"] != string(a.ID) || ad.Attrs["agent_id"] != agent.Attrs["id"] || ad.Attrs["agent_display_name"] != a.DisplayName || agent.Attrs["agent_display_name"] != a.DisplayName || agent.Attrs["identity_type"] != "agentIdentity" || ad.Attrs["identity_type"] != "agentIdentity" {
				t.Fatalf("agent join uses the wrong identity: twin=%v detection=%v", agent.Attrs, ad.Attrs)
			}
			assertAbsent(t, sp, "is_deleted", "is_processing", "user_id", "user_principal_name")
			assertAbsent(t, agent, "blueprint_id", "app_id", "owner_id", "sponsor_id")
			assertAbsent(t, ad, "blueprint_id", "app_id", "risk_evidence")
			for _, row := range []entry{d, ad} {
				id, _ := row.Attrs["id"].(string)
				if id == "" || ids[id] || row.Severity != otlp.SeverityError || row.Attrs["risk_level"] != "high" || row.Attrs["risk_state"] != "confirmedCompromised" || !row.Time.Equal(sample.now.Add(-30*time.Minute+time.Second)) {
					t.Fatalf("missing fresh record identity, confirmed outcome, or source time: %+v", row)
				}
				ids[id] = true
				assertAbsent(t, row, "request_id", "correlation_id", "sign_in_request_id", "sign_in_correlation_id", "mitre_techniques", "ip_address")
			}
			for _, pair := range [][2]entry{{sp, d}, {agent, ad}} {
				if pair[1].Attrs["risk_event_type"] != pair[1].Attrs["risk_detail"] || pair[0].Attrs["risk_detail"] != pair[1].Attrs["risk_detail"] || pair[0].Attrs["risk_state"] != pair[1].Attrs["risk_state"] || pair[0].Attrs["risk_last_updated"] != pair[1].Time.Format(time.RFC3339) || !pair[0].Time.IsZero() {
					t.Fatalf("snapshot and detection disagree on assessment: %+v", pair)
				}
			}
			assertSubjectGauge(t, c, "entra.risky_service_principals.total", "{service_principal}", sample.now, sp)
			assertSubjectGauge(t, c, "entra.risky_agents.total", "{agent}", sample.now, agent)
			between := sample.now.Add(time.Minute)
			repeat := poll(t, f, w, between)
			if len(repeat.logs) != 0 || len(repeat.metrics) != 2 {
				t.Fatalf("want two standing gauges and no repeat logs: %+v", repeat)
			}
			assertSubjectGauge(t, repeat, "entra.risky_service_principals.total", "{service_principal}", between, sp)
			assertSubjectGauge(t, repeat, "entra.risky_agents.total", "{agent}", between, agent)
			later := sample.now.Add(24 * time.Hour)
			updated := poll(t, f, w, later)
			spLater := subjectRow(t, updated, "entra.risky_service_principal")
			if spLater.Attrs["id"] != sp.Attrs["id"] || spLater.Attrs["risk_level"] != "low" || spLater.Attrs["risk_state"] != "remediated" || spLater.Attrs["risk_last_updated"] != d.Time.Add(24*time.Hour).Format(time.RFC3339) {
				t.Fatalf("remediated snapshot changes subject or loses the outcome timestamp: %+v", spLater)
			}
			assertSubjectGauge(t, updated, "entra.risky_service_principals.total", "{service_principal}", later, spLater)
			assertSubjectGauge(t, poll(t, f, w, later.Add(time.Minute)), "entra.risky_service_principals.total", "{service_principal}", later.Add(time.Minute), spLater)
			for _, offset := range []time.Duration{0, time.Minute} {
				at := sample.now.Add(7*24*time.Hour + offset)
				if c := poll(t, f, w, at); len(c.metrics)+len(c.logs) != 0 {
					t.Fatalf("expired risky principal or agent still appears at %v: %+v", at, c)
				}
			}
		}
		// A fresh projector observing the same source window gets fresh event IDs.
		rebuilt, err := entrarisk.NewProjection(inventory)
		if err != nil {
			t.Fatal(err)
		}
		c := poll(t, rebuilt, w, start)
		for _, name := range []string{"entra.service_principal_risk_detection", "entra.agent_risk_detection"} {
			id, _ := subjectRow(t, c, name).Attrs["id"].(string)
			if id == "" || ids[id] {
				t.Fatalf("record ID reused on reconstruction: %s", id)
			}
			ids[id] = true
		}
	}

	f, err := entrarisk.NewProjection(inventories[1])
	if err != nil {
		t.Fatal(err)
	}
	var c capture
	if err := f.Emit(context.Background(), &common.Tick{World: worlds[0], Now: start, Emitter: &c}); err == nil || len(c.logs) != 0 || len(c.metrics) != 0 || len(c.intervals) != 0 {
		t.Fatalf("cross-tenant injection must fail before any publication: %+v, %v", c, err)
	}
}

func subjectRow(t *testing.T, c capture, name string) entry {
	t.Helper()
	var matches []entry
	for _, row := range c.logs {
		if row.EventName == name {
			matches = append(matches, row)
		}
	}
	if len(matches) != 1 || matches[0].transport != common.TransportGraph {
		t.Fatalf("want one %s Graph record, got %+v", name, matches)
	}
	return matches[0]
}

func assertAbsent(t *testing.T, row entry, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, present := row.Attrs[key]; present {
			t.Fatalf("%s must omit %q: %v", row.EventName, key, row.Attrs)
		}
	}
}

func assertSubjectGauge(t *testing.T, c capture, name, unit string, now time.Time, twin entry) {
	t.Helper()
	var matches []otlp.Metric
	for _, m := range c.metrics {
		if m.Name == name {
			matches = append(matches, m)
		}
	}
	if len(matches) != 1 || matches[0].Kind != otlp.MetricGauge || matches[0].Unit != unit || len(matches[0].Numbers) != 1 {
		t.Fatalf("want one %s gauge with unit %s and a single bucket: %+v", name, unit, matches)
	}
	p := matches[0].Numbers[0]
	if !p.Time.Equal(now) || p.Value != 1 || len(p.Attrs) != 2 || p.Attrs["risk_level"] != twin.Attrs["risk_level"] || p.Attrs["risk_state"] != twin.Attrs["risk_state"] {
		t.Fatalf("%s gauge does not count its snapshot: %+v", name, p)
	}
}
