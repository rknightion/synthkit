// SPDX-License-Identifier: AGPL-3.0-only

package entragovernance_test

import (
	"context"
	"maps"
	"reflect"
	"testing"
	"time"

	gov "github.com/rknightion/synthkit/internal/construct/graph2otel/entra-governance"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestProjectionRejectsTenantSwitch(t *testing.T) {
	makeWorld := func(seed string) *common.World {
		t.Helper()
		count := 48
		world, err := common.NewWorld(seed, common.TenantConfig{Domain: "example.net", UserCount: &count})
		if err != nil {
			t.Fatal(err)
		}
		return world
	}
	world := makeWorld("governance-scope")
	foreign := makeWorld("governance-foreign-scope")
	sameTenant := makeWorld("governance-scope")
	if world.TenantID == foreign.TenantID || world.TenantID != sameTenant.TenantID {
		t.Fatal("fixture needs distinct tenants with the same census size and a rebuilt local world")
	}
	inventory, err := directoryfacts.NewApplicationInventory(world)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		make func() common.Family
	}{
		{"users only", gov.NewProjection},
		{"standing principal from same census", func() common.Family {
			f, err := gov.NewProjectionWithStandingPrincipal(inventory, gov.StandingPrincipalFact{
				RoleName: "Security Reader", PrincipalID: inventory.Applications[0].Principal.ObjectID,
			})
			if err != nil {
				t.Fatal(err)
			}
			return f
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, control := tc.make(), tc.make()
			at := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
			due := at.Add(time.Hour)
			poll(t, f, world, at)
			poll(t, control, world, at)
			for _, when := range []time.Time{at.Add(time.Minute), due} {
				out := &capture{metrics: make(map[string]otlp.Metric), intervals: make(map[string]time.Duration)}
				batch := &common.PollBatch{}
				err := f.Emit(t.Context(), &common.Tick{World: foreign, Now: when, Emitter: out, Polls: batch})
				if err == nil || len(out.metrics)+len(out.logs)+len(out.intervals)+len(batch.Completed()) != 0 {
					t.Errorf("foreign tick at %s: err=%v, metrics=%d logs=%d intervals=%d completed=%d; want rejection without output",
						when.Sub(at), err, len(out.metrics), len(out.logs), len(out.intervals), len(batch.Completed()))
				}
			}
			want := poll(t, control, sameTenant, due)
			got := poll(t, f, sameTenant, due)
			if len(want.logs) == 0 || len(want.metrics) == 0 || !reflect.DeepEqual(got, want) {
				t.Errorf("same-tenant tick at its due time did not preserve the snapshot: got %d metrics and %d logs, want %d metrics and %d logs",
					len(got.metrics), len(got.logs), len(want.metrics), len(want.logs))
			}
		})
	}
}

func TestStandingPrincipalProjection(t *testing.T) {
	makeTenant := func(seed string) (*common.World, directoryfacts.ApplicationInventory) {
		t.Helper()
		count := 8
		world, err := common.NewWorld(seed, common.TenantConfig{Domain: "example.net", UserCount: &count})
		if err != nil {
			t.Fatal(err)
		}
		inventory, err := directoryfacts.NewApplicationInventory(world)
		if err != nil {
			t.Fatal(err)
		}
		return world, inventory
	}
	world, inventory := makeTenant("governance-office")
	foreign, foreignInventory := makeTenant("governance-other-office")
	pair := inventory.Applications[0]
	sp := pair.Principal
	const role = "Security Reader"
	const countMetric = "entra.roles.members.total"
	at := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
	build := func(inv directoryfacts.ApplicationInventory) common.Family {
		t.Helper()
		f, err := gov.NewProjectionWithStandingPrincipal(inv, gov.StandingPrincipalFact{RoleName: role, PrincipalID: sp.ObjectID})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}

	t.Run("one standing row in the selected role", func(t *testing.T) {
		baseline := poll(t, family(t), world, at)
		got := poll(t, build(inventory), world, at)
		var ordinary []otlp.LogRecord
		wantCounts := make(map[string]float64)
		var roleID any
		seen := 0
		for _, r := range got.logs {
			a := r.Attrs
			if a["principal_id"] == string(sp.ObjectID) {
				seen++
				want := map[string]any{
					"assignment_type": "standing", "role_name": role, "role_id": a["role_id"],
					"principal_id": string(sp.ObjectID), "principal_type": "service_principal",
					"principal_app_id": string(pair.App.AppID), "principal_display_name": sp.DisplayName,
				}
				if r.EventName != "entra.role_member" || !maps.Equal(a, want) || r.Severity != otlp.SeverityInfo || !r.Time.IsZero() {
					t.Fatalf("wrong standing twin (including source-only attributes): %+v", r)
				}
				roleID = a["role_id"]
			} else {
				ordinary = append(ordinary, r)
			}
			if r.EventName == "entra.role_member" && a["assignment_type"] == "standing" {
				wantCounts[a["role_name"].(string)]++
			}
		}
		if seen != 1 {
			t.Fatalf("got %d rows for the selected principal, want exactly one standing twin", seen)
		}
		if !reflect.DeepEqual(ordinary, baseline.logs) {
			t.Fatal("explicit membership changed unrelated logs (including users, owners, schedules or reviews)")
		}
		for _, r := range ordinary {
			if r.EventName == "entra.role_member" && r.Attrs["assignment_type"] == "standing" && (r.Attrs["role_id"] == roleID) != (r.Attrs["role_name"] == role) {
				t.Fatal("principal role ID did not join only to the selected role")
			}
		}
		counts := make(map[string]float64)
		m := got.metrics[countMetric]
		for _, p := range m.Numbers {
			name, ok := p.Attrs["role_name"].(string)
			if _, duplicate := counts[name]; !ok || duplicate || len(p.Attrs) != 1 {
				t.Fatalf("unbounded or duplicate standing count: %+v", p)
			}
			counts[name] = p.Value
		}
		if m.Kind != otlp.MetricGauge || !maps.Equal(counts, wantCounts) {
			t.Errorf("standing counts = %v, counted from rows = %v", counts, wantCounts)
		}
		delete(got.metrics, countMetric)
		delete(baseline.metrics, countMetric)
		if !reflect.DeepEqual(got.metrics, baseline.metrics) {
			t.Fatal("standing membership changed unrelated gauges")
		}
	})

	t.Run("absent principal metadata stays absent", func(t *testing.T) {
		sparse := inventory
		sparse.Applications = []directoryfacts.ApplicationPair{pair}
		sparse.Applications[0].Principal.AppID = ""
		sparse.Applications[0].Principal.DisplayName = ""
		for _, r := range poll(t, build(sparse), world, at).logs {
			if r.Attrs["principal_id"] != string(sp.ObjectID) {
				continue
			}
			for _, key := range []string{"principal_app_id", "principal_display_name", "principal_user_principal_name"} {
				if _, exists := r.Attrs[key]; exists {
					t.Errorf("invented absent principal property %s", key)
				}
			}
			return
		}
		t.Fatal("sparse source lost the standing twin")
	})

	t.Run("wrong role and foreign identity namespaces are rejected", func(t *testing.T) {
		for _, tc := range []struct {
			name, role string
			id         directoryfacts.ServicePrincipalObjectID
		}{
			{"inactive role", "Retired Directory Reader", sp.ObjectID},
			{"foreign principal", role, foreignInventory.Applications[0].Principal.ObjectID},
			{"registration", role, directoryfacts.ServicePrincipalObjectID(pair.App.ObjectID)},
			{"logical app", role, directoryfacts.ServicePrincipalObjectID(pair.App.AppID)},
			{"app owner", role, directoryfacts.ServicePrincipalObjectID(sp.OwnerUserID)},
			{"resource principal", role, inventory.Resource.ObjectID},
			{"agent blueprint principal", role, inventory.AgentBlueprint.Principal.ObjectID},
			{"agent", role, directoryfacts.ServicePrincipalObjectID(inventory.Agents[0].ID)},
			{"empty principal", role, ""},
		} {
			if _, err := gov.NewProjectionWithStandingPrincipal(inventory, gov.StandingPrincipalFact{RoleName: tc.role, PrincipalID: tc.id}); err == nil {
				t.Errorf("accepted %s", tc.name)
			}
		}
		f := build(inventory)
		c := &capture{metrics: make(map[string]otlp.Metric), intervals: make(map[string]time.Duration)}
		if err := f.Emit(context.Background(), &common.Tick{World: foreign, Now: at, Emitter: c}); err == nil || len(c.logs)+len(c.metrics)+len(c.intervals) != 0 {
			t.Fatal("foreign tenant used the bound family or emitted before rejection")
		}
		if _, ok := poll(t, f, world, at).metrics[countMetric]; !ok {
			t.Fatal("rejected tick advanced the bound family's poll")
		}
	})
}
