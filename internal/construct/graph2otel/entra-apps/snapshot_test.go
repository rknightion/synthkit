// SPDX-License-Identifier: AGPL-3.0-only

package entraapps

import (
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

var snapshotTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func testInventory(t *testing.T, seed string) (*common.World, *directoryfacts.ApplicationInventory) {
	t.Helper()
	world, err := common.NewWorld(seed, common.TenantConfig{UserCount: new(501)})
	if err != nil {
		t.Fatal(err)
	}
	facts, err := directoryfacts.NewApplicationInventory(world)
	if err != nil {
		t.Fatal(err)
	}
	return world, &facts
}

func TestApplicationSnapshotScopeAndLegacyBuild(t *testing.T) {
	world, facts := testInventory(t, "app-scope")
	foreign, _ := testInventory(t, "foreign-app-scope")
	assertEmpty := func(got Snapshot) {
		t.Helper()
		if len(got.Logs)+len(got.Metrics) != 0 {
			t.Fatal("unexpected application facts")
		}
	}
	disabled := Config{}
	got, err := disabled.ProjectSnapshot(nil, nil, time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	assertEmpty(got)
	got, err = disabled.ProjectSnapshot(world, facts, snapshotTime, snapshotTime)
	if err != nil {
		t.Fatal(err)
	}
	assertEmpty(got)
	f, err := disabled.Build()
	if err != nil || len(f.Collectors)+len(f.Signals) != 0 || f.Emit != nil || f.AccountPolls != nil || f.AfterPolls != nil {
		t.Fatalf("disabled legacy Build changed: %+v, %v", f, err)
	}
	config := Config{Enabled: true}
	f, err = config.Build()
	if err != nil || len(f.Collectors) != 1 || f.Collectors[0] != (common.Collector{Name: "entra.app_ownership", Transport: common.TransportGraph, Interval: 6 * time.Hour}) || f.Emit == nil || f.AccountPolls != nil || f.AfterPolls != nil {
		t.Fatalf("selected legacy Build changed: %+v, %v", f, err)
	}
	missingRoster := *world
	missingRoster.Users = nil
	for _, tc := range []struct {
		name          string
		world         *common.World
		facts         *directoryfacts.ApplicationInventory
		anchor, clock time.Time
	}{
		{"missing world", nil, facts, snapshotTime, snapshotTime},
		{"missing inventory", world, nil, snapshotTime, snapshotTime},
		{"foreign tenant", foreign, facts, snapshotTime, snapshotTime},
		{"unresolved roster", &missingRoster, facts, snapshotTime, snapshotTime},
		{"missing anchor", world, facts, time.Time{}, snapshotTime},
		{"reversed clock", world, facts, snapshotTime, snapshotTime.Add(-time.Second)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := config.ProjectSnapshot(tc.world, tc.facts, tc.anchor, tc.clock)
			if err == nil {
				t.Error("accepted invalid projection input")
			}
			assertEmpty(got)
		})
	}
}

func TestApplicationSnapshotDomains(t *testing.T) {
	world, facts := testInventory(t, "app-snapshot")
	// Separate the blueprint registration and logical app IDs so using one for
	// both fields cannot pass merely because the default fixture aliases them.
	facts.AgentBlueprint.App.ObjectID = "dddddddd-dddd-8ddd-addd-dddddddddddd"
	for i := range facts.Agents {
		facts.Agents[i].BlueprintObjectID = facts.AgentBlueprint.App.ObjectID
	}
	got, err := (Config{Enabled: true}).ProjectSnapshot(world, facts, snapshotTime, snapshotTime)
	if err != nil {
		t.Fatal(err)
	}
	rows := make(map[string][]otlp.LogRecord)
	for _, r := range got.Logs {
		rows[r.EventName] = append(rows[r.EventName], r)
		if !r.Time.IsZero() || !r.ObservedTime.IsZero() {
			t.Errorf("%s: a directory fact supplied event or observation time", r.EventName)
		}
	}
	index := func(event, key string, want int) map[string]map[string]any {
		t.Helper()
		out := make(map[string]map[string]any)
		for _, r := range rows[event] {
			id, ok := r.Attrs[key].(string)
			if !ok || id == "" || out[id] != nil {
				t.Fatalf("%s: missing or duplicate %s in %v", event, key, r.Attrs)
			}
			out[id] = r.Attrs
		}
		if len(out) != want {
			t.Fatalf("%s: got %d rows, want %d", event, len(out), want)
		}
		return out
	}
	equal := func(row map[string]any, key string, want any) {
		t.Helper()
		if row == nil || row[key] != want {
			t.Errorf("%s = %v, want %v in %v", key, row[key], want, row)
		}
	}
	absent := func(row map[string]any, key string) {
		t.Helper()
		if _, ok := row[key]; ok {
			t.Errorf("%s must be absent in %v", key, row)
		}
	}
	upns := make(map[directoryfacts.UserID]string)
	for _, u := range world.Users {
		upns[directoryfacts.UserID(u.ID)] = u.UPN
	}
	assertOwner := func(row map[string]any, id directoryfacts.UserID) {
		t.Helper()
		if id == "" {
			equal(row, "owner_count", int64(0))
			absent(row, "owner_principal_names")
		} else {
			equal(row, "owner_count", int64(1))
			equal(row, "owner_principal_names", upns[id])
		}
	}
	apps := index("entra.application", "app_id", len(facts.Applications)+1)
	principals := index("entra.service_principal", "service_principal_object_id", len(facts.Applications)+2)
	pairs := make(map[string]directoryfacts.ApplicationPair)
	for _, pair := range append(append([]directoryfacts.ApplicationPair(nil), facts.Applications...), facts.AgentBlueprint) {
		appID, principalID := string(pair.App.AppID), string(pair.Principal.ObjectID)
		pairs[appID] = pair
		equal(apps[appID], "display_name", pair.App.DisplayName)
		assertOwner(apps[appID], pair.App.OwnerUserID)
		equal(principals[principalID], "app_id", appID)
		equal(principals[principalID], "display_name", pair.Principal.DisplayName)
		assertOwner(principals[principalID], pair.Principal.OwnerUserID)
	}
	equal(principals[string(facts.Resource.ObjectID)], "app_id", string(facts.Resource.AppID))
	if apps[string(facts.Resource.AppID)] != nil {
		t.Error("resource principal created a local registration")
	}
	buildApp := string(facts.Applications[2].App.AppID)
	equal(index("entra.federated_identity_credential", "app_id", 1)[buildApp], "issuer", "https://identity."+world.Domain)
	owners := map[string]bool{}
	for _, r := range rows["entra.app_credential"] {
		appID, _ := r.Attrs["app_id"].(string)
		p, ok := pairs[appID]
		if !ok {
			t.Fatalf("credential does not refer to a logical app: %v", r.Attrs)
		}
		ownerType, _ := r.Attrs["owner_type"].(string)
		owners[ownerType] = true
		switch ownerType {
		case "application":
			equal(r.Attrs, "app_object_id", string(p.App.ObjectID))
		case "service_principal":
			equal(r.Attrs, "app_object_id", string(p.Principal.ObjectID))
		default:
			t.Errorf("unexpected credential owner: %v", r.Attrs)
		}
		absent(r.Attrs, "custom_key_identifier")
	}
	if !owners["application"] || !owners["service_principal"] {
		t.Fatalf("missing a credential owner domain: %v", owners)
	}
	bp := facts.AgentBlueprint
	b := index("entra.agent_blueprint", "id", 1)[string(bp.App.ObjectID)]
	equal(b, "app_id", string(bp.App.AppID))
	absent(b, "created_by_app_id")
	p := index("entra.agent_blueprint_principal", "id", 1)[string(bp.Principal.ObjectID)]
	equal(p, "app_id", string(bp.Principal.AppID))
	equal(p, "app_owner_organization_id", world.TenantID)
	agents := index("entra.agent_identity", "id", len(facts.Agents))
	for _, a := range facts.Agents {
		row := agents[string(a.ID)]
		equal(row, "blueprint_id", string(a.BlueprintObjectID))
		equal(row, "display_name", a.DisplayName)
		absent(row, "created_by_app_id")
		absent(row, "app_id")
		absent(row, "service_principal_object_id")
		for key, id := range map[string]directoryfacts.UserID{"owner": a.OwnerUserID, "sponsor": a.SponsorUserID} {
			if id == "" {
				equal(row, key+"_count", float64(0))
				absent(row, key+"_ids")
			} else {
				equal(row, key+"_count", float64(1))
				equal(row, key+"_ids", string(id))
			}
		}
	}
	if len(rows) != 7 || len(rows["entra.consent_grant"]) != 0 {
		t.Errorf("unexpected log families: %v", rows)
	}
	wantGauges := map[string]string{
		"entra.application.ownership": "{application}", "entra.service_principal.ownership": "{service_principal}",
		"entra.application.federated_credentials": "{credential}", "entra.credentials.expiring.total": "{credential}",
		"entra.agent_governance.blueprints.total": "{blueprint}", "entra.agent_governance.blueprint_principals": "{principal}",
		"entra.agent_governance.agents": "{agent}", "entra.agent_governance.agents.without_sponsor": "{agent}",
		"entra.agent_governance.agents.without_owner": "{agent}",
	}
	for _, m := range got.Metrics {
		if wantGauges[m.Name] != m.Unit || m.Unit == "" || m.Kind != otlp.MetricGauge || len(m.Numbers) == 0 {
			t.Errorf("unexpected metric: %+v", m)
		}
		delete(wantGauges, m.Name)
		for _, p := range m.Numbers {
			if !p.Time.Equal(snapshotTime) || !p.Start.IsZero() {
				t.Errorf("%s: wrong snapshot clock: %+v", m.Name, p)
			}
		}
	}
	if len(wantGauges) != 0 {
		t.Errorf("missing gauges: %v", wantGauges)
	}
}

func TestApplicationExpiryProjection(t *testing.T) {
	var got Snapshot
	// The pinned credential mapper skips records with no end time, then omits
	// unprovided properties even for an otherwise valid certificate.
	got.projectExpiry(snapshotTime, &inventory{credentials: []credential{
		{ownerType: principalOwner, kind: certificate, end: snapshotTime},
		{ownerType: principalOwner, kind: certificate, id: "missing-end"},
		{ownerType: applicationOwner, kind: secret, id: "secret-metadata", end: snapshotTime.Add(7*day + time.Nanosecond), keyType: "certificate-only", usage: "certificate-only"},
	}})
	if len(got.Logs) != 2 || len(got.Metrics) != 1 || len(got.Metrics[0].Numbers) != 20 {
		t.Fatalf("expected two valid records and twenty fixed expiry buckets, got %+v", got)
	}
	cert, password := got.Logs[0], got.Logs[1]
	for _, r := range got.Logs {
		for _, key := range []string{"start_date_time", "credential_display_name", "key_type", "key_usage", "custom_key_identifier"} {
			if _, ok := r.Attrs[key]; ok {
				t.Errorf("unexpected %s in %v", key, r.Attrs)
			}
		}
	}
	if _, ok := cert.Attrs["key_id"]; ok {
		t.Error("missing certificate key ID must not be attached")
	}
	if cert.Attrs["expiry_bucket"] != "expired" || cert.Severity != otlp.SeverityWarn ||
		password.Attrs["expiry_bucket"] != "lt_30d" || password.Severity != otlp.SeverityInfo ||
		password.Attrs["end_date_time"] != "2026-01-08T00:00:00.000000001Z" {
		t.Fatalf("wrong boundary classification: %+v %+v", cert, password)
	}
	want := map[[3]any]float64{
		{principalOwner, certificate, "expired"}: 1,
		{applicationOwner, secret, "lt_30d"}:     1,
	}
	for _, p := range got.Metrics[0].Numbers {
		key := [3]any{p.Attrs["owner_type"], p.Attrs["credential_type"], p.Attrs["expiry_bucket"]}
		if p.Value != want[key] {
			t.Errorf("wrong expiry point: %+v", p)
		}
		delete(want, key)
	}
	if len(want) != 0 {
		t.Errorf("missing expiry points: %v", want)
	}

	world, facts := testInventory(t, "app-expiry")
	config := Config{Enabled: true}
	appID := string(facts.Applications[0].App.AppID)
	find := func(observedAt time.Time) map[string]any {
		t.Helper()
		snapshot, err := config.ProjectSnapshot(world, facts, snapshotTime, observedAt)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range snapshot.Logs {
			if r.EventName == "entra.app_credential" && r.Attrs["owner_type"] == "application" && r.Attrs["app_id"] == appID {
				return r.Attrs
			}
		}
		t.Fatal("missing application credential")
		return nil
	}
	before := find(snapshotTime)
	end, err := time.Parse(time.RFC3339Nano, before["end_date_time"].(string))
	if err != nil {
		t.Fatal(err)
	}
	after := find(end)
	if after["key_id"] != before["key_id"] || after["end_date_time"] != before["end_date_time"] || before["expiry_bucket"] != "gt_90d" || after["expiry_bucket"] != "expired" {
		t.Errorf("credential did not age against a fixed inventory clock: %v -> %v", before, after)
	}
}
