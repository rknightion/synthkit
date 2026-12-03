// SPDX-License-Identifier: AGPL-3.0-only

// Package voicefacts holds passive, tenant-local voice inventory shared by call
// generation, voice apps and phone snapshots. It declares no wire schema.
package voicefacts

import (
	"slices"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
)

// Spec selects the voice inventory to model. Omitted entries do not assign a
// number, opt a user into a queue or create an application or device.
type Spec struct {
	Numbers    []NumberSpec
	Attendants []AttendantSpec
	Queues     []QueueSpec
	SIPDevices []SIPDeviceSpec
}

// NumberSpec classifies an exact world reservation and optionally assigns it.
// SubscriberID names a world user; AppKey names an attendant or queue. At most
// one is set. Omitted world reservations have no asserted route type.
type NumberSpec struct {
	E164                 string
	Route                callfacts.PhoneRoute
	SubscriberID, AppKey string
}

// AttendantSpec declares an app and its ordered queue choices (by QueueSpec.Key).
// An empty menu admits an attendant-only route.
type AttendantSpec struct {
	Key, Name, SiteID string
	MenuQueueKeys     []string
}

// QueueSpec declares an app and its roster; a queue need not own a number.
// App keys are stable and unique across attendants and queues.
type QueueSpec struct {
	Key, Name, SiteID string
	Agents            []AgentSpec
}

// AgentSpec names an existing world user and their explicit opt-in state.
type AgentSpec struct {
	UserID  string
	OptedIn bool
}

// SIPDeviceSpec declares a stable device key and its site, not an owner.
type SIPDeviceSpec struct{ Key, SiteID string }

// AssignmentKind distinguishes users from application accounts, not app configs.
type AssignmentKind uint8

const (
	Unassigned AssignmentKind = iota
	SubscriberAssignment
	ResourceAccountAssignment
)

// Assignment identifies exactly one owner, or no owner when unassigned.
type Assignment struct {
	Kind     AssignmentKind
	TargetID string
}

// Number is one reserved phone row, independent of its owner's identity.
type Number struct {
	ID, SiteID, E164 string
	Route            callfacts.PhoneRoute
	Assignment       Assignment
}

// Subscriber ties an assigned number to the same user used in the tenant world.
type Subscriber struct {
	Number Number
	User   common.User
}

// ResourceAccount is the addressable identity of an app, even without a number.
type ResourceAccount struct{ ID, SiteID, DisplayName, UPN string }

// App identifies an admin configuration object and links its separate account.
type App struct{ ID, Name, SiteID, AccountID string }

// Attendant holds the ordered choices of one admin configuration object.
type Attendant struct {
	App  App
	Menu []MenuChoice
}

// MenuChoice distinguishes the queue configuration ID from the menu transfer
// target (the queue resource account ID).
type MenuChoice struct{ QueueID, AccountID string }

// Queue holds the roster of one queue configuration object.
type Queue struct {
	App    App
	Agents []Agent
}

// Agent retains a tenant user and their explicit participation state.
type Agent struct {
	User    common.User
	OptedIn bool
}

// ServiceNumber groups choices under one inbound number and resource account.
// Routes use configuration GUIDs, not the resource-account ID of the endpoint.
type ServiceNumber struct {
	Number  Number
	Account ResourceAccount
	Routes  []callfacts.VoiceAppRoute
}

// SIPDevice identifies an independent device. SiteID is a model join only.
type SIPDevice struct{ ID, SiteID string }

// Inventory is a resolved immutable snapshot. Accessors return detached copies.
type Inventory struct {
	numbers     []Number
	subscribers []Subscriber
	accounts    []ResourceAccount
	attendants  []Attendant
	queues      []Queue
	services    []ServiceNumber
	devices     []SIPDevice
}

// Numbers returns reservations in world order, including unassigned numbers.
func (i *Inventory) Numbers() []Number { return slices.Clone(i.numbers) }

// Subscribers returns assigned users paired with their number.
func (i *Inventory) Subscribers() []Subscriber { return slices.Clone(i.subscribers) }

// ResourceAccounts returns all application accounts, including unnumbered ones.
func (i *Inventory) ResourceAccounts() []ResourceAccount { return slices.Clone(i.accounts) }

// Attendants returns config objects with their ordered menu choices.
func (i *Inventory) Attendants() []Attendant {
	out := slices.Clone(i.attendants)
	for j := range out {
		out[j].Menu = slices.Clone(out[j].Menu)
	}
	return out
}

// Queues returns config objects with their ordered agent rosters.
func (i *Inventory) Queues() []Queue {
	out := slices.Clone(i.queues)
	for j := range out {
		out[j].Agents = slices.Clone(out[j].Agents)
	}
	return out
}

// ServiceNumbers returns one ingress group per assigned app number.
func (i *Inventory) ServiceNumbers() []ServiceNumber {
	out := slices.Clone(i.services)
	for j := range out {
		out[j].Routes = slices.Clone(out[j].Routes)
	}
	return out
}

// SIPDevices returns device identities without number or user assignments.
func (i *Inventory) SIPDevices() []SIPDevice { return slices.Clone(i.devices) }
