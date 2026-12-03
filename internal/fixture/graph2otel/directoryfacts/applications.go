// SPDX-License-Identifier: AGPL-3.0-only

// Package directoryfacts builds passive tenant directory facts for graph2otel.
package directoryfacts

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"

	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// AppID identifies a logical application, not its registration or principal object.
type AppID string

// ApplicationObjectID identifies a registration in the tenant directory.
type ApplicationObjectID string

// ServicePrincipalObjectID identifies a tenant-local service principal object.
type ServicePrincipalObjectID string

// AgentID identifies an Entra Agent ID identity, not its blueprint or a logical app.
type AgentID string

// UserID references an existing user in the same World. Empty means no relation.
type UserID string

// Application is a local registration and its optional synthetic user owner.
type Application struct {
	AppID       AppID
	ObjectID    ApplicationObjectID
	DisplayName string
	OwnerUserID UserID
}

// ServicePrincipal is a tenant-local instance of an application. Its AppID alone
// does not imply that the application is registered in this tenant.
type ServicePrincipal struct {
	ObjectID    ServicePrincipalObjectID
	AppID       AppID
	DisplayName string
	OwnerUserID UserID
}

// ApplicationPair connects a local registration to its service principal by AppID.
type ApplicationPair struct {
	App       Application
	Principal ServicePrincipal
}

// Agent holds a directory identity, its blueprint lineage and optional user
// relations. The source does not establish a logical AppID for the agent itself.
type Agent struct {
	ID                AgentID
	DisplayName       string
	BlueprintObjectID ApplicationObjectID
	OwnerUserID       UserID
	SponsorUserID     UserID
}

// ApplicationInventory is a read-only census for one tenant. Applications holds
// the ordinary local pairs; AgentBlueprint is a separate, derived local pair.
// Resource has a local service principal but no local registration.
type ApplicationInventory struct {
	TenantID       string
	Applications   []ApplicationPair
	Resource       ServicePrincipal
	AgentBlueprint ApplicationPair
	Agents         []Agent
}

// NewApplicationInventory builds the census from an admitted World. Build it
// once per tenant and share it across projectors. Neither clocks nor event IDs
// enter this model, and no second user roster is created.
func NewApplicationInventory(world *common.World) (ApplicationInventory, error) {
	if world == nil {
		return ApplicationInventory{}, errors.New("application inventory requires a tenant world")
	}
	tenant := common.CanonicalTenantID(world.TenantID)
	if tenant == "" {
		return ApplicationInventory{}, errors.New("application inventory requires a valid tenant ID")
	}
	user := func(slot int) UserID {
		if len(world.Users) == 0 {
			return ""
		}
		return UserID(world.Users[slot%len(world.Users)].ID)
	}
	pair := func(slot int, name string, owner UserID) ApplicationPair {
		appID := AppID(objectID(tenant, "app", slot))
		return ApplicationPair{
			App: Application{
				AppID:       appID,
				ObjectID:    ApplicationObjectID(objectID(tenant, "registration", slot)),
				DisplayName: name,
				OwnerUserID: owner,
			},
			Principal: ServicePrincipal{
				ObjectID:    ServicePrincipalObjectID(objectID(tenant, "principal", slot)),
				AppID:       appID,
				DisplayName: name,
				OwnerUserID: owner,
			},
		}
	}

	// Model a small office with workflow, reporting, build and assistant
	// services, plus one integration per 100 users as the estate grows.
	names := [...]string{"Office Workflow", "Reporting Service", "Build Integration"}
	inventory := ApplicationInventory{TenantID: tenant, Applications: make([]ApplicationPair, 0, len(names)+len(world.Users)/100)}
	for slot, name := range names {
		owner := user(slot)
		if slot == 1 {
			owner = "" // A legacy reporting integration without an owner.
		}
		inventory.Applications = append(inventory.Applications, pair(slot, name, owner))
	}
	for i := range len(world.Users) / 100 {
		slot := i + 4 // Keep the assistant blueprint slot separate from ordinary integrations.
		inventory.Applications = append(inventory.Applications, pair(slot, "Internal Integration "+strconv.Itoa(i+1), user(slot)))
	}
	inventory.Resource = ServicePrincipal{
		ObjectID:    ServicePrincipalObjectID(objectID(tenant, "resource-principal", 0)),
		AppID:       AppID(objectID(tenant, "resource-app", 0)),
		DisplayName: "Directory Resource",
	}
	blueprint := pair(3, "Assistant Blueprint", user(3))
	// The agentgovernance blueprints fixture at graph2otel 752c2ae supplied the
	// same id and appId. Model that one alias, not a rule for registrations;
	// the principal object always keeps its own ID.
	blueprint.App.ObjectID = ApplicationObjectID(blueprint.App.AppID)
	inventory.AgentBlueprint = blueprint

	// Model one pilot assistant, plus one per 500 users for larger business units.
	inventory.Agents = make([]Agent, 1+len(world.Users)/500)
	for i := range inventory.Agents {
		agent := Agent{
			ID:                AgentID(objectID(tenant, "agent", i)),
			DisplayName:       "Office Assistant " + strconv.Itoa(i+1),
			BlueprintObjectID: blueprint.App.ObjectID,
			SponsorUserID:     user(i),
		}
		if i%12 != 0 {
			agent.OwnerUserID = user(i + 1)
		}
		inventory.Agents[i] = agent
	}
	return inventory, nil
}

func objectID(tenant, kind string, slot int) string {
	id, _ := hex.DecodeString(fixture.HexID(tenant, 32, "graph2otel-directory-apps", kind, strconv.Itoa(slot)))
	id[6] = id[6]&0x0f | 0x80 // UUIDv8, as in the tenant foundation.
	id[8] = id[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}
