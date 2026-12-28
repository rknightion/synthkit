// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"io/fs"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const riskTenant = "eeeeeeee-eeee-8eee-aeee-eeeeeeeeeeee"

// A separate eight-seat tenant has a finding for each subject type and a
// linked case at 03:15 UTC on 3 November 2024. Observe the actual alert and
// incident windows, then the next half-hour detection poll. Keep normal rates.
func captureEntraRisk(t *testing.T, cat catalogue) capture {
	t.Helper()
	first := time.Date(2024, 11, 3, 3, 40, 0, 0, time.UTC)
	ms, ls := captureEntraFrames(t, []byte(`name: entra-observation
environments:
  - name: prod
integrations:
  graph2otel:
    selfobs_collectors: {enabled: true}
    tenant: {id: `+riskTenant+`, user_count: 8}
    entra_directory: {enabled: true}
    entra_apps: {enabled: true}
    entra_governance: {enabled: true}
    entra_risk: {enabled: true}
`), first, first.Add(20*time.Minute))
	c, err := observed(cat, riskTenant, ms, ls)
	if err != nil {
		t.Fatal(err)
	}
	for _, res := range ls {
		for _, r := range res.Records {
			if riskWindow(r.EventName) > 0 {
				checkRiskClock(t, r)
			}
		}
	}
	checkRiskJoins(t, c)
	return c
}

func riskWindow(event string) time.Duration {
	switch event {
	case "entra.security_alert":
		return 10 * time.Minute
	case "entra.security_incident":
		return 12 * time.Minute
	case "entra.risk_detection", "entra.service_principal_risk_detection", "entra.agent_risk_detection":
		return 30 * time.Minute
	}
	return 0
}

func checkRiskClock(t *testing.T, r otlp.LogRecord) {
	t.Helper()
	interval := riskWindow(r.EventName)
	end := r.ObservedTime.Truncate(interval).Add(-15 * time.Minute)
	if r.Attrs["ingest_transport"] != "graph" || !r.Time.After(end.Add(-interval)) || r.Time.After(end) {
		t.Fatalf("%s outside its Graph window: source %s, observed %s", r.EventName, r.Time, r.ObservedTime)
	}
}

func checkRiskJoins(t *testing.T, c capture) {
	t.Helper()
	one := func(name, key string) string {
		t.Helper()
		rows := c.records[name]
		if len(rows) != 1 || rows[0].metadata[key] == "" {
			t.Fatalf("want one %s carrying %s, got %d rows", name, key, len(rows))
		}
		return rows[0].metadata[key]
	}
	match := func(name, key, value string) map[string]string {
		t.Helper()
		for _, r := range c.records[name] {
			if value != "" && r.metadata[key] == value {
				return r.metadata
			}
		}
		t.Fatalf("no matching %s.%s", name, key)
		return nil
	}
	user := one("entra.risk_detection", "user_id")
	match("entra.user_registration", "id", user)
	match("entra.risky_user", "id", user)
	agent := one("entra.agent_risk_detection", "agent_id")
	match("entra.agent_identity", "id", agent)
	match("entra.risky_agent", "id", agent)
	principal := one("entra.service_principal_risk_detection", "service_principal_id")
	app := match("entra.service_principal", "service_principal_object_id", principal)["app_id"]
	match("entra.app_signin_activity", "app_id", app)
	if match("entra.risky_service_principal", "id", principal)["app_id"] != app || one("entra.service_principal_risk_detection", "app_id") != app {
		t.Error("risk and application census disagree on logical application ID")
	}
	delegated := match("entra.consent_grant", "consent_type", "delegated")
	match("entra.user_registration", "id", delegated["principal_id"])
	match("entra.service_principal", "service_principal_object_id", delegated["client_id"])
	grant := match("entra.consent_grant", "consent_type", "application")
	if grant["principal_id"] != delegated["client_id"] || grant["resource_id"] == "" || grant["resource_id"] != delegated["resource_id"] {
		t.Error("consent grants disagree on client or resource principal")
	}
	role := match("entra.role_member", "principal_type", "service_principal")
	if match("entra.service_principal", "service_principal_object_id", role["principal_id"])["app_id"] != role["principal_app_id"] {
		t.Error("standing membership does not join its principal")
	}
	if one("entra.security_alert", "incident_id") != one("entra.security_incident", "id") {
		t.Error("alert and incident did not join")
	}
}

// Keep the catalogue override separate from the dashboard binding so that
// removing a catalogue row leaves the dashboard observations intact.
func withRiskCensus(risk capture, fallback inputWitness) inputWitness {
	return func(r requirement) (bool, error) {
		if r.signal.family == "entra-risk" && r.expr == nil {
			return risk.witness(r)
		}
		return fallback(r)
	}
}

func checkEntraCensusRemoval(t *testing.T, pending fs.FS, reqs []requirement, baseline inputWitness, risk, main capture, cat catalogue) {
	t.Helper()
	reduced := main.withoutInstrument(cat, "entra.related_tenants.total").withoutEvents("entra.consent_grant", "entra.role_member")
	changed := withRiskCensus(risk.withoutEvents("entra.risky_agent"), func(r requirement) (bool, error) {
		switch r.signal.name {
		case "entra.related_tenants.total", "entra.consent_grant", "entra.role_member":
			if r.expr == nil {
				return reduced.witness(r)
			}
		}
		return baseline(r)
	})
	problems := checkPending(pending, reqs, changed)
	want := []string{
		"catalogue/metric/entra.related_tenants.total: uncovered and not pending in entra-policy.json",
		"catalogue/log/entra.consent_grant: uncovered and not pending in entra-apps.json",
		"catalogue/log/entra.risky_agent: uncovered and not pending in entra-risk.json",
		"catalogue/log/entra.role_member: uncovered and not pending in entra-governance.json",
	}
	if len(problems) != len(want) {
		t.Fatalf("Entra removals: %v", problems)
	}
	for i, msg := range want {
		if problems[i].Error() != msg {
			t.Fatalf("Entra removal: got %v, want %s", problems[i], msg)
		}
	}
	t.Logf("Entra removals correctly failed: %v", problems)
}
