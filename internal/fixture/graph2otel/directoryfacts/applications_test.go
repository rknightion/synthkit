// SPDX-License-Identifier: AGPL-3.0-only

package directoryfacts_test

import (
	"reflect"
	"testing"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
)

func TestApplicationInventoryPairs(t *testing.T) {
	world, err := common.NewWorld("application-pair-test", common.TenantConfig{})
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := directoryfacts.NewApplicationInventory(world)
	if err != nil {
		t.Fatal(err)
	}
	if len(inventory.Applications) == 0 {
		t.Fatal("no local application and service principal pairs")
	}
	ids := map[string]bool{world.TenantID: true}
	users := map[directoryfacts.UserID]bool{}
	for _, user := range world.Users {
		ids[user.ID] = true
		users[directoryfacts.UserID(user.ID)] = true
	}
	claim := func(id string) {
		t.Helper()
		if common.CanonicalTenantID(id) != id || id == "" || ids[id] {
			t.Fatalf("noncanonical or already claimed identity %q", id)
		}
		ids[id] = true
	}
	checkOwner := func(id directoryfacts.UserID) {
		t.Helper()
		if id != "" && !users[id] {
			t.Fatalf("owner or sponsor %q is not an existing roster user", id)
		}
	}
	var owned, ownerless bool
	for _, pair := range inventory.Applications {
		claim(string(pair.App.AppID))
		claim(string(pair.App.ObjectID))
		claim(string(pair.Principal.ObjectID))
		if pair.Principal.AppID != pair.App.AppID {
			t.Fatalf("principal for %s refers to %s", pair.App.AppID, pair.Principal.AppID)
		}
		checkOwner(pair.App.OwnerUserID)
		checkOwner(pair.Principal.OwnerUserID)
		owned = owned || pair.App.OwnerUserID != ""
		ownerless = ownerless || pair.App.OwnerUserID == ""
	}
	if !owned || !ownerless {
		t.Fatal("expected both assigned and unassigned ownership")
	}
	claim(string(inventory.Resource.AppID))
	claim(string(inventory.Resource.ObjectID))
	checkOwner(inventory.Resource.OwnerUserID)

	blueprint := inventory.AgentBlueprint
	claim(string(blueprint.App.AppID))
	claim(string(blueprint.Principal.ObjectID))
	// The pinned blueprint fixture explicitly observes the two application
	// fields aliasing. The blueprint service principal's object ID is separate.
	if blueprint.Principal.AppID != blueprint.App.AppID || string(blueprint.App.ObjectID) != string(blueprint.App.AppID) {
		t.Fatal("blueprint principal or blueprint object did not join its application as modelled")
	}
	checkOwner(blueprint.App.OwnerUserID)
	checkOwner(blueprint.Principal.OwnerUserID)
	if len(inventory.Agents) == 0 || inventory.Agents[0].SponsorUserID == "" {
		t.Fatal("no sponsored pilot agent in the populated tenant")
	}
	for _, agent := range inventory.Agents {
		claim(string(agent.ID))
		if agent.BlueprintObjectID != blueprint.App.ObjectID {
			t.Fatal("agent lineage does not resolve to the shared blueprint object")
		}
		checkOwner(agent.OwnerUserID)
		checkOwner(agent.SponsorUserID)
	}
}

func TestApplicationInventoryTenantScope(t *testing.T) {
	count := 0
	world, err := common.NewWorld("app-scope-test", common.TenantConfig{UserCount: &count})
	if err != nil {
		t.Fatal(err)
	}
	other, err := common.ResolveTopology("second-tenant-test", common.TenantConfig{})
	if err != nil {
		t.Fatal(err)
	}
	build := func(w *common.World) directoryfacts.ApplicationInventory {
		t.Helper()
		got, err := directoryfacts.NewApplicationInventory(w)
		if err != nil {
			t.Fatal(err)
		}
		if got.TenantID != w.TenantID {
			t.Fatalf("inventory does not identify its tenant: %s", got.TenantID)
		}
		return got
	}
	first := build(world)
	if rebuilt := build(world); !reflect.DeepEqual(first, rebuilt) {
		t.Fatal("reconstruction changed the inventory for the same world")
	}
	otherWorld := *world
	otherWorld.TenantID = other.TenantID() // Hold the seed, slots and empty roster fixed.
	second := build(&otherWorld)

	ids := func(inv directoryfacts.ApplicationInventory) map[string]bool {
		t.Helper()
		got := map[string]bool{}
		addPrincipal := func(p directoryfacts.ServicePrincipal) {
			if p.OwnerUserID != "" {
				t.Fatal("principal acquired an owner from an empty roster")
			}
			got[string(p.AppID)], got[string(p.ObjectID)] = true, true
		}
		addPair := func(pair directoryfacts.ApplicationPair) {
			if pair.App.OwnerUserID != "" {
				t.Fatal("application acquired an owner from an empty roster")
			}
			got[string(pair.App.ObjectID)] = true
			addPrincipal(pair.Principal)
		}
		for _, pair := range inv.Applications {
			addPair(pair)
		}
		addPair(inv.AgentBlueprint)
		addPrincipal(inv.Resource)
		for _, agent := range inv.Agents {
			if agent.OwnerUserID != "" || agent.SponsorUserID != "" {
				t.Fatal("agent acquired an owner or sponsor from an empty roster")
			}
			got[string(agent.ID)] = true
		}
		return got
	}
	firstIDs, secondIDs := ids(first), ids(second)
	for id := range firstIDs {
		if secondIDs[id] {
			t.Fatalf("different tenants with the same seed share identity %q", id)
		}
	}
}
