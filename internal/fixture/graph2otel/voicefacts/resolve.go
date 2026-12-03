// SPDX-License-Identifier: AGPL-3.0-only

package voicefacts

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
)

// New resolves explicit topology against a world created by common.NewWorld.
// This slice models at most one primary number per owner and leaves part of a
// nonempty reserve idle. It does not prescribe operator assignment policies.
func New(world *common.World, spec Spec) (*Inventory, error) {
	if world == nil || common.CanonicalTenantID(world.TenantID) == "" || world.Domain == "" {
		return nil, fmt.Errorf("voice inventory requires a resolved tenant world")
	}
	if len(spec.Numbers) == 0 && len(spec.Queues) == 0 && len(spec.Attendants) == 0 && len(spec.SIPDevices) == 0 {
		return nil, fmt.Errorf("voice inventory requires explicit topology")
	}
	sites := make(map[string]bool, len(world.Sites))
	for _, site := range world.Sites {
		sites[site.ID] = true
	}
	users := make(map[string]common.User, len(world.Users))
	for _, user := range world.Users {
		users[user.ID] = user
	}

	inv := &Inventory{}
	apps, err := inv.resolveApps(world, spec, sites, users)
	if err != nil {
		return nil, err
	}
	if err := inv.resolveNumbers(world, spec.Numbers, sites, users, apps); err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(spec.SIPDevices))
	for i, device := range spec.SIPDevices {
		if !validKey(device.Key) || seen[device.Key] || !sites[device.SiteID] {
			return nil, fmt.Errorf("voice SIP device %d requires a unique key and declared site", i)
		}
		seen[device.Key] = true
		inv.devices = append(inv.devices, SIPDevice{ID: stableID(world.TenantID, "sip-device", device.Key), SiteID: device.SiteID})
	}
	return inv, nil
}

type resolvedApp struct {
	app     App
	account ResourceAccount
	isQueue bool
	choices []App
}

func (inv *Inventory) resolveApps(world *common.World, spec Spec, sites map[string]bool, users map[string]common.User) (map[string]resolvedApp, error) {
	apps := make(map[string]resolvedApp, len(spec.Queues)+len(spec.Attendants))
	add := func(key, name, siteID, kind string) (resolvedApp, error) {
		if !validKey(key) || apps[key].app.ID != "" || strings.TrimSpace(name) == "" || !sites[siteID] {
			return resolvedApp{}, fmt.Errorf("requires a unique app key, display name and declared site")
		}
		accountID := stableID(world.TenantID, "resource-account", key)
		account := ResourceAccount{ID: accountID, SiteID: siteID, DisplayName: name, UPN: "voice-" + accountID + "@" + world.Domain}
		inv.accounts = append(inv.accounts, account)
		return resolvedApp{app: App{ID: stableID(world.TenantID, kind, key), Name: name, SiteID: siteID, AccountID: accountID}, account: account, isQueue: kind == "queue"}, nil
	}
	for i, entry := range spec.Queues {
		app, err := add(entry.Key, entry.Name, entry.SiteID, "queue")
		if err != nil {
			return nil, fmt.Errorf("voice queue %d: %w", i, err)
		}
		queue := Queue{App: app.app}
		seen := make(map[string]bool, len(entry.Agents))
		for j, agent := range entry.Agents {
			user, ok := users[agent.UserID]
			if !ok || seen[agent.UserID] {
				return nil, fmt.Errorf("voice queue %d agent %d must name a distinct tenant user", i, j)
			}
			seen[agent.UserID] = true
			queue.Agents = append(queue.Agents, Agent{User: user, OptedIn: agent.OptedIn})
		}
		inv.queues = append(inv.queues, queue)
		apps[entry.Key] = app
	}
	for i, entry := range spec.Attendants {
		app, err := add(entry.Key, entry.Name, entry.SiteID, "attendant")
		if err != nil {
			return nil, fmt.Errorf("voice attendant %d: %w", i, err)
		}
		attendant := Attendant{App: app.app}
		for j, key := range entry.MenuQueueKeys {
			queue := apps[key]
			if !queue.isQueue {
				return nil, fmt.Errorf("voice attendant %d menu choice %d must name a declared queue", i, j)
			}
			attendant.Menu = append(attendant.Menu, MenuChoice{QueueID: queue.app.ID, AccountID: queue.account.ID})
			app.choices = append(app.choices, queue.app)
		}
		inv.attendants = append(inv.attendants, attendant)
		apps[entry.Key] = app
	}
	return apps, nil
}

func (inv *Inventory) resolveNumbers(world *common.World, specs []NumberSpec, sites map[string]bool, users map[string]common.User, apps map[string]resolvedApp) error {
	index := make(map[string]int)
	for _, pool := range world.PhoneRanges {
		if !sites[pool.SiteID] {
			return fmt.Errorf("voice reservation must belong to a declared site")
		}
		for _, number := range pool.Numbers {
			if _, exists := index[number]; exists || number == "" {
				return fmt.Errorf("voice reservations must be nonempty and unique")
			}
			index[number] = len(inv.numbers)
			inv.numbers = append(inv.numbers, Number{ID: stableID(world.TenantID, "number-row", number), SiteID: pool.SiteID, E164: number})
		}
	}
	trunkSites := make(map[string]bool, len(world.Trunks))
	for _, trunk := range world.Trunks {
		trunkSites[trunk.SiteID] = true
	}
	seenNumbers := make(map[string]bool, len(specs))
	seenOwners := make(map[Assignment]bool, len(specs))
	for i, spec := range specs {
		idx, ok := index[spec.E164]
		if !ok || seenNumbers[spec.E164] {
			return fmt.Errorf("voice number %d must select a distinct world reservation", i)
		}
		seenNumbers[spec.E164] = true
		number := &inv.numbers[idx]
		switch spec.Route {
		case callfacts.DirectRouting, callfacts.CallingPlan, callfacts.OperatorConnect:
			number.Route = spec.Route
		default:
			return fmt.Errorf("voice number %d requires a supported route type", i)
		}
		assigned := spec.SubscriberID != "" || spec.AppKey != ""
		if assigned && spec.Route == callfacts.DirectRouting && !trunkSites[number.SiteID] {
			return fmt.Errorf("assigned Direct Routing number %d requires a declared trunk at its site", i)
		}
		switch {
		case spec.SubscriberID != "" && spec.AppKey != "":
			return fmt.Errorf("voice number %d cannot assign both a subscriber and an application", i)
		case spec.SubscriberID != "":
			user, ok := users[spec.SubscriberID]
			if !ok || user.SiteID != number.SiteID {
				return fmt.Errorf("voice number %d requires a declared subscriber at its site", i)
			}
			number.Assignment = Assignment{Kind: SubscriberAssignment, TargetID: user.ID}
			inv.subscribers = append(inv.subscribers, Subscriber{Number: *number, User: user})
		case spec.AppKey != "":
			app, ok := apps[spec.AppKey]
			if !ok || app.app.SiteID != number.SiteID {
				return fmt.Errorf("voice number %d requires a declared application at its site", i)
			}
			number.Assignment = Assignment{Kind: ResourceAccountAssignment, TargetID: app.account.ID}
			inv.services = append(inv.services, serviceNumber(*number, app))
		}
		if assigned {
			if seenOwners[number.Assignment] {
				return fmt.Errorf("voice number %d would assign a second primary number to the same owner", i)
			}
			seenOwners[number.Assignment] = true
		}
	}
	if len(inv.numbers) != 0 && len(seenOwners) == len(inv.numbers) {
		return fmt.Errorf("voice inventory must leave at least one number in reserve")
	}
	return nil
}

func serviceNumber(number Number, app resolvedApp) ServiceNumber {
	route := callfacts.VoiceAppRoute{SiteID: number.SiteID, Number: number.E164}
	service := ServiceNumber{Number: number, Account: app.account}
	if app.isQueue {
		route.Queue = configIdentity(app.app)
	} else {
		route.Attendant = configIdentity(app.app)
		for _, choice := range app.choices {
			selected := route
			selected.Queue = configIdentity(choice)
			service.Routes = append(service.Routes, selected)
		}
	}
	if len(service.Routes) == 0 {
		service.Routes = []callfacts.VoiceAppRoute{route}
	}
	return service
}

func configIdentity(app App) callfacts.Identity {
	return callfacts.Identity{ID: app.ID, DisplayName: app.Name, Kind: "app"}
}

func validKey(key string) bool {
	if key == "" {
		return false
	}
	for _, c := range key {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

func stableID(tenant, kind, key string) string {
	// Use separate UUIDv8 namespaces for row, config, account and device keys.
	value := sha256.Sum256([]byte("graph2otel/voicefacts/" + strings.ToLower(tenant) + "/" + kind + "/" + key))
	value[6] = value[6]&0x0f | 0x80
	value[8] = value[8]&0x3f | 0x80
	h := hex.EncodeToString(value[:16])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
