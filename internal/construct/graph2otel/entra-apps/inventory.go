// SPDX-License-Identifier: AGPL-3.0-only

package entraapps

import (
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
)

const (
	applicationOwner = "application"
	principalOwner   = "service_principal"
	certificate      = "certificate"
	secret           = "secret"
	day              = 24 * time.Hour
)

type entity struct {
	id, appID, name string
	owner           *common.User
}

type application struct {
	entity
	audience string
	created  time.Time
}

type servicePrincipal struct {
	entity
	kind string
}

type credential struct {
	customKeyID                               string
	owner                                     entity
	ownerType, kind, id, name, keyType, usage string
	start, end                                time.Time
}

type federatedTrust struct {
	app                                 entity
	name, issuerHost, subject, audience string
}

type agentBlueprint struct {
	app       application
	principal servicePrincipal
	publisher string
	enabled   *bool
	tags      []string
}

type agent struct {
	directoryfacts.Agent
	created               time.Time
	enabled, roleRequired *bool
}

type inventory struct {
	makerAppID  string
	apps        []application
	principals  []servicePrincipal
	credentials []credential
	trusts      []federatedTrust
	blueprints  []agentBlueprint
	agents      []agent
	namespace   string
}

func buildInventory(world *common.World, shared *directoryfacts.ApplicationInventory, inventoryAt time.Time) (*inventory, error) {
	inv := &inventory{namespace: shared.TenantID + "/" + strconv.FormatUint(world.Seed, 10)}
	asOf := inventoryAt.UTC().Truncate(day)
	users := make(map[directoryfacts.UserID]*common.User, len(world.Users))
	for i := range world.Users {
		u := &world.Users[i]
		users[directoryfacts.UserID(u.ID)] = u
	}
	var unresolved bool
	resolve := func(id directoryfacts.UserID) *common.User {
		if id == "" {
			return nil
		}
		u := users[id]
		unresolved = unresolved || u == nil
		return u
	}
	principal := func(p directoryfacts.ServicePrincipal) servicePrincipal {
		return servicePrincipal{entity: entity{id: string(p.ObjectID), appID: string(p.AppID), name: p.DisplayName, owner: resolve(p.OwnerUserID)}, kind: "Application"}
	}
	addPair := func(pair directoryfacts.ApplicationPair, audience string) (application, servicePrincipal) {
		a := application{
			entity:   entity{id: string(pair.App.ObjectID), appID: string(pair.App.AppID), name: pair.App.DisplayName, owner: resolve(pair.App.OwnerUserID)},
			audience: audience, created: asOf.Add(-2 * 365 * day),
		}
		p := principal(pair.Principal)
		inv.apps = append(inv.apps, a)
		inv.principals = append(inv.principals, p)
		return a, p
	}
	for i, pair := range shared.Applications {
		slot := i
		if i >= 3 {
			slot++ // Keep the blueprint out of the ordinary application metadata schedule.
		}
		audience := "AzureADMyOrg"
		if slot%12 == 1 {
			audience = "AzureADMultipleOrgs"
		}
		a, p := addPair(pair, audience)
		if slot%20 == 2 {
			// Build identities use federation rather than storing a certificate or secret.
			inv.trusts = append(inv.trusts, federatedTrust{
				app: a.entity, name: "Build federation", issuerHost: "identity." + world.Domain,
				subject: "build-" + strconv.Itoa(slot+1), audience: "api://AzureADTokenExchange",
			})
		} else {
			inv.addExpiryMetadata(asOf, a, p, slot)
		}
	}
	a, p := addPair(shared.AgentBlueprint, "AzureADMyOrg")
	inv.blueprints = append(inv.blueprints, agentBlueprint{
		app: a, principal: p, publisher: world.Domain,
		enabled: new(true), tags: []string{"disableLegacyUserImpersonationClient"},
	})
	inv.principals = append(inv.principals, principal(shared.Resource))
	for i, identity := range shared.Agents {
		resolve(identity.OwnerUserID)
		resolve(identity.SponsorUserID)
		inv.agents = append(inv.agents, agent{Agent: identity, created: asOf.Add(-60 * day),
			enabled: new(i%12 != 11), roleRequired: new(i != 0)})
	}
	if unresolved {
		return nil, fmt.Errorf("entra-apps application inventory has user references outside the tenant roster")
	}
	return inv, nil
}

func (inv *inventory) addExpiryMetadata(asOf time.Time, a application, p servicePrincipal, i int) {
	// Staggered rotations leave most credentials with months to run and a
	// smaller legacy share expired or nearing renewal. This is metadata only.
	daysRemaining := [...]int{150, 6, 0, 135, 82, 150, 140, 175, 21, 123, 165, 150}
	remaining := daysRemaining[i%len(daysRemaining)]
	end := asOf.Add(time.Duration(remaining) * day)
	inv.credentials = append(inv.credentials, credential{
		owner: a.entity, ownerType: applicationOwner, kind: secret, id: inv.id("application-credential", i),
		name: "Application credential", start: end.Add(-180 * day), end: end,
	})
	// Enterprise sign-on certificates belong to the service principal. Model
	// them on the workflow and on a subset of additional services.
	if i%4 == 0 {
		end = asOf.Add(time.Duration(min(240, remaining+30)) * day)
		inv.credentials = append(inv.credentials, credential{
			owner: p.entity, ownerType: principalOwner, kind: certificate, id: inv.id("principal-certificate", i),
			name: "Verification certificate", start: end.Add(-365 * day), end: end, keyType: "AsymmetricX509Cert", usage: "Verify",
		})
	}
}

func (inv *inventory) id(kind string, slot int) string {
	// Fixture objects have stable, tenant-scoped UUIDv8 IDs; this is not event ID minting.
	v, _ := hex.DecodeString(fixture.HexID(inv.namespace, 32, "entra-apps", kind, strconv.Itoa(slot)))
	v[6] = v[6]&0x0f | 0x80
	v[8] = v[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", v[:4], v[4:6], v[6:8], v[8:10], v[10:])
}
