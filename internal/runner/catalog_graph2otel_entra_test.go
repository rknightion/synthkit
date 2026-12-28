// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// graph2otel 752c2ae, internal/collectors/entra. The user and principal
// snapshots share a collector, while the agent snapshot has its own.
var riskIntervals = map[string]float64{
	"entra.risk": 900, "entra.risk_detections": 1800, "entra.security_alerts": 600,
	"entra.security_incidents": 720, "entra.service_principal_risk_detections": 1800,
	"entra.risky_agents": 900, "entra.agent_risk_detections": 1800,
}

func TestGraph2otelEntraSelection(t *testing.T) {
	const active = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	const held = "bbbbbbbb-bbbb-8bbb-abbb-bbbbbbbbbbbb"
	reg := Catalog()
	for _, decl := range []string{
		"    entra_signin: {enabled: false, unknown_field: true}\n",
		"    entra_apps: {enabled: false, unknown_field: true}\n",
	} {
		if _, err := blueprint.Load([]byte(graph2otelDecl+decl), reg); err == nil || !strings.Contains(err.Error(), "unknown_field") {
			t.Fatalf("strict load accepted or misdiagnosed %q: %v", decl, err)
		}
	}
	selected := loadGraph2otelCase(t, reg, "signin-selected", active, `    entra_signin: {enabled: true}
    entra_directory: {enabled: true}
    entra_risk: {enabled: true}
    entra_apps: {enabled: true}
    entra_policy: {enabled: true}
    entra_governance: {enabled: true}
    selfobs_collectors: {enabled: true}
`)
	disabled := loadGraph2otelCase(t, reg, "signin-disabled", held, `    entra_signin: {enabled: false}
    entra_directory: {enabled: false}
    entra_risk: {enabled: false}
    entra_apps: {enabled: false}
    entra_policy: {enabled: false}
    entra_governance: {enabled: false}
    selfobs_collectors: {enabled: true}
`)
	metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
	metrics.Capture, logs.Capture = true, true
	run := New(Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	for _, bp := range []*blueprint.Resolved{selected, disabled} {
		if err := run.AddBlueprint(bp); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for _, offset := range []time.Duration{0, 0, 1, 5, 10, 15, 35, 60} {
		if err := run.RunOnce(t.Context(), start.Add(offset*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	// An empty source window is still a healthy, completed run.
	state := control.DefaultState()
	state.VolumeMultiplier = 0
	run.ApplyControl(state)
	emptyAt := start.Add(75 * time.Minute)
	if err := run.RunOnce(t.Context(), emptyAt); err != nil {
		t.Fatal(err)
	}
	signin := map[string]float64{
		"entra.signins.interactive": 300, "entra.signins.non_interactive.blob": 300,
		"entra.signins.service_principal.blob": 300, "entra.signins.managed_identity.blob": 300,
		"entra.signins.microsoft_service_principal": 300, "entra.graph_activity": 300,
		"entra.directory_audits": 300, "entra.network_access_traffic": 300,
		"entra.graph_notifications": 300, "entra.provisioning": 900,
	}
	empty := map[string]bool{}
	emptyOutcomes := map[string]float64{}
	census := map[time.Time]int{}
	policy := map[string]float64{
		"entra.conditional_access": 900, "entra.agreements": 900, "entra.auth_methods_policy": 900, "entra.auth_strength": 900,
		"entra.cross_tenant_access": 900, "entra.gsa": 21600, "entra.related_tenants": 21600, "entra.tenant_policy": 21600,
	}
	wantActive := map[string]float64{
		"entra.deleted_items": 1800, "entra.devices": 900, "entra.directory_counts": 300,
		"entra.domains": 900, "entra.groups": 300, "entra.licensing": 900,
		"entra.mfa_registration": 3600, "entra.organization": 900, "entra.privileged_groups": 300,
		"entra.signin_activity": 3600, "entra.syncerrors": 21600, "entra.users": 900,
		"entra.app_ownership": 21600, "entra.consent": 900, "entra.credential_expiry": 900, "entra.agent_governance": 900,
		"entra.roles": 600, "entra.recommendations": 1800, "entra.service_activity": 1800, "entra.access_reviews": 3600,
		"entra.directory_recovery": 3600, "entra.role_definitions": 3600, "entra.secure_score": 3600,
		"entra.pim_alerts": 21600, "entra.pim_role_policies": 21600,
	}
	maps.Copy(wantActive, signin)
	maps.Copy(wantActive, riskIntervals)
	maps.Copy(wantActive, policy)
	completed := map[string]bool{}
	checkSource := func(attrs map[string]any) string {
		t.Helper()
		name, _ := attrs["io.m7kni.exporter.collector.name"].(string)
		if attrs["tenant_id"] != active || wantActive[name] == 0 {
			t.Fatalf("unexpected completed poll: %v", attrs)
		}
		return name
	}
	gotIntervals := map[string]map[string]float64{active: {}, held: {}}
	for _, res := range metrics.Captured() {
		for _, m := range res.Metrics {
			switch {
			case m.Name == "graph2otel.collector.expected_interval":
				for _, p := range m.Numbers {
					id, _ := p.Attrs["tenant_id"].(string)
					if gotIntervals[id] == nil {
						t.Fatalf("interval for undeclared tenant: %v", p.Attrs)
					}
					gotIntervals[id][p.Attrs["io.m7kni.exporter.collector.name"].(string)] = p.Value
				}
			case m.Name == "graph2otel.collector.availability":
				for _, p := range m.Numbers {
					if p.Attrs["tenant_id"] == held {
						if p.Attrs["state"] != "starting" || p.Attrs["reason"] != "no_completed_run" {
							t.Errorf("held collector claimed a run: %v", p.Attrs)
						}
					} else if p.Time.Equal(emptyAt) {
						name, _ := p.Attrs["io.m7kni.exporter.collector.name"].(string)
						if signin[name] == 0 {
							continue
						}
						empty[name] = p.Attrs["state"] == "healthy_empty" && p.Attrs["reason"] == "empty"
					}
				}
			case m.Name == "graph2otel.collector.watermark_timestamp" || strings.HasPrefix(m.Name, "graph2otel.collection.") || strings.HasPrefix(m.Name, "io.m7kni.exporter.collector."):
				for _, p := range m.Numbers {
					name := checkSource(p.Attrs)
					if m.Name == "graph2otel.collection.outcomes" && p.Time.Equal(emptyAt) && p.Attrs["result"] == "empty" {
						emptyOutcomes[name] = p.Value
					}
					if m.Name == "graph2otel.collection.outcomes" {
						completed[name] = true
						if policy[name] > 0 {
							if p.Attrs["result"] != "success" || p.Attrs["ingest_transport"] != "graph" {
								t.Errorf("unexpected policy outcome: %v", p.Attrs)
							}
						}
					}
				}
				for _, h := range m.ExpHistograms {
					checkSource(h.Attrs)
				}
				for _, h := range m.Histograms {
					checkSource(h.Attrs)
				}
			case strings.HasPrefix(m.Name, "entra."):
				if !maps.Equal(res.Attrs, map[string]any{"service.name": "graph2otel"}) {
					t.Errorf("Entra metric resource attributes: %v", res.Attrs)
				}
				for _, p := range m.Numbers {
					if m.Name == "entra.directory.objects.total" && p.Attrs["type"] == "service_principal" {
						// Three ordinary pairs, the agent blueprint and a resource principal.
						if p.Value != 5 {
							t.Errorf("service principal census = %v, want 5", p.Value)
						}
						census[p.Time]++
					}
					if p.Attrs["tenant_id"] != active {
						t.Errorf("Entra point outside selected tenant: %s %v", m.Name, p.Attrs)
					}
				}
				for _, p := range m.ExpHistograms {
					if p.Attrs["tenant_id"] != active {
						t.Errorf("Entra histogram outside selected tenant: %s %v", m.Name, p.Attrs)
					}
				}
				for _, p := range m.Histograms {
					t.Errorf("unexpected explicit Entra histogram: %s %v", m.Name, p.Attrs)
				}
			}
		}
	}
	for name := range signin {
		if !empty[name] || emptyOutcomes[name] < 1 {
			t.Errorf("%s missing healthy empty poll at %v", name, emptyAt)
		}
	}
	// The metrics reader re-observes the last census even at minute one,
	// when no new directory poll is due. A repeated tick stays silent.
	wantCensus := map[time.Time]int{}
	for _, minute := range []time.Duration{0, 1, 5, 10, 15, 35, 60, 75} {
		wantCensus[start.Add(minute*time.Minute)] = 1
	}
	if !maps.Equal(census, wantCensus) {
		t.Errorf("directory observations = %v, want %v", census, wantCensus)
	}
	if len(completed) != len(wantActive) {
		t.Errorf("completed Entra sources = %v", completed)
	}
	if !maps.Equal(gotIntervals[active], wantActive) || len(gotIntervals[held]) != 0 {
		t.Errorf("selected intervals = %v, held intervals = %v", gotIntervals[active], gotIntervals[held])
	}
	seen := map[string]bool{}
	for _, res := range logs.Captured() {
		for _, record := range res.Records {
			if record.EventName == "graph2otel.startup" {
				continue
			}
			if !maps.Equal(res.Attrs, map[string]any{"service.name": "graph2otel", "graph2otel.event_domain": "entra"}) || record.Attrs["tenant_id"] != active {
				t.Fatalf("business event outside selected Entra envelope: %s %v %v", record.EventName, res.Attrs, record.Attrs)
			}
			seen[record.EventName] = true
		}
	}
	for _, want := range []string{"entra.signin", "entra.graph_activity", "entra.user_registration", "entra.app_signin_activity", "entra.consent_grant", "entra.role_member", "entra.conditional_access_policy"} {
		if !seen[want] {
			t.Errorf("registered selection did not emit %s", want)
		}
	}
}

func TestGraph2otelEntraIndependentFamilies(t *testing.T) {
	reg := Catalog()
	for _, tc := range []struct{ key, metric string }{
		{"entra_risk", "entra.risky_users.total"},
		{"entra_apps", "entra.consent.grants.total"},
		{"entra_policy", "entra.ca.policies.total"},
		{"entra_governance", "entra.roles.members.total"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			bp := loadGraph2otelCase(t, reg, "independent-entra", "", "    tenant: {user_count: 1000}\n    "+tc.key+": {enabled: true}\n")
			found := false
			for _, res := range captureGraph2otelSet(t, reg, bp) {
				for _, m := range res.Metrics {
					if m.Name == "entra.directory.objects.total" {
						t.Error("independent family enabled directory telemetry")
					}
					if m.Name == tc.metric && len(m.Numbers) > 0 {
						found = true
					}
				}
			}
			if !found {
				t.Errorf("missing %s with only %s enabled", tc.metric, tc.key)
			}
		})
	}
}

// The periodic reader at graph2otel 752c2ae (internal/telemetry/provider.go)
// exports gauges every minute. Only the underlying Graph polls produce logs.
func TestGraph2otelEntraAppGaugeCadence(t *testing.T) {
	const tenant = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	reg := Catalog()
	bp := loadGraph2otelCase(t, reg, "app-cadence", "", `    tenant: {id: `+tenant+`, user_count: 8}
    entra_apps: {enabled: true}
`)
	run, take := newGraph2otelWireCapture(t, reg)
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}

	// Three ordinary registrations and one blueprint, plus a local resource
	// principal. Two privileged grants and ten standard grants span four buckets.
	want := map[string]float64{
		"entra.application.ownership": 4, "entra.service_principal.ownership": 5,
		"entra.application.federated_credentials": 1, "entra.credentials.expiring.total": 3,
		"entra.agent_governance.blueprints.total": 1, "entra.agent_governance.blueprint_principals": 1,
		"entra.agent_governance.agents": 1, "entra.agent_governance.agents.without_owner": 1,
		"entra.agent_governance.agents.without_sponsor": 0, "entra.consent.grants.total": 12,
	}
	start := time.Date(2026, 12, 21, 9, 2, 0, 0, time.UTC)
	// Six minutes after either source poll the original sample has left a
	// five-minute instant selector's lookback. The cold and six-hour ticks
	// should include ownership records as well as the 15-minute census.
	var initial map[string]float64
	for _, minute := range []int{0, 6, 15, 21, 360} {
		at := start.Add(time.Duration(minute) * time.Minute)
		if err := run.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		frames := take()
		got := map[string]float64{}
		series := map[string]float64{}
		for _, m := range graph2otelWireMetrics(t, frames) {
			if !strings.HasPrefix(m.Name, "entra.") {
				continue
			}
			for _, p := range m.GetGauge().GetDataPoints() {
				if p.TimeUnixNano != uint64(at.UnixNano()) || p.StartTimeUnixNano != 0 || graph2otelString(p.Attributes, "tenant_id") != tenant {
					t.Errorf("T+%dm: stale or misattributed %s", minute, m.Name)
				}
				var labels []string
				for _, a := range p.Attributes {
					labels = append(labels, a.Key+"="+a.Value.GetStringValue())
				}
				slices.Sort(labels)
				key := m.Name + "{" + strings.Join(labels, ",") + "}"
				if _, duplicate := series[key]; duplicate {
					t.Errorf("T+%dm: duplicate %s", minute, key)
				}
				series[key] = p.GetAsDouble()
				got[m.Name] += p.GetAsDouble()
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("T+%dm: incomplete Entra application gauges, got %v, want %v", minute, got, want)
		}

		if minute == 0 {
			initial = series
		} else if !maps.Equal(initial, series) {
			t.Errorf("T+%dm: labelled application points changed during a stable inventory window", minute)
		}
		events := map[string]int{}
		for _, rows := range graph2otelWireLogs(t, frames) {
			for _, r := range rows {
				if r.TimeUnixNano != 0 || r.ObservedTimeUnixNano != uint64(at.UnixNano()) || graph2otelString(r.Attributes, "tenant_id") != tenant {
					t.Errorf("T+%dm: wrong snapshot clock or tenant for %s", minute, r.GetEventName())
				}
				events[r.GetEventName()]++
			}
		}
		due := map[string]int{}
		if minute%15 == 0 {
			due = map[string]int{"entra.app_credential": 3, "entra.agent_blueprint": 1, "entra.agent_blueprint_principal": 1, "entra.agent_identity": 1, "entra.consent_grant": 2}
		}
		if minute%360 == 0 {
			due["entra.application"], due["entra.service_principal"], due["entra.federated_identity_credential"] = 4, 5, 1
		}
		if !maps.Equal(events, due) {
			t.Errorf("T+%dm: inventory events %v, want %v", minute, events, due)
		}
	}
}
