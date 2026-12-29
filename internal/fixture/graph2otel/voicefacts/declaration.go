// SPDX-License-Identifier: AGPL-3.0-only

package voicefacts

import (
	"fmt"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"go.yaml.in/yaml/v4"
)

// Ordinal is an integer selector. Its valid range depends on the resolved site.
type Ordinal int

// UnmarshalYAML checks the scalar type before the decoder can coerce a float to int.
func (o *Ordinal) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!int" {
		return fmt.Errorf("line %d: voice ordinal must be a YAML integer", node.Line)
	}
	var value int
	if err := node.Decode(&value); err != nil {
		// yaml.v4 can include the raw scalar on malformed explicit tags.
		return fmt.Errorf("line %d: voice ordinal must be a YAML integer representable as int", node.Line)
	}
	*o = Ordinal(value)
	return nil
}

// Declaration selects existing reservations and users by their named site and
// local ordinal. It does not allocate numbers, users or call demand.
type Declaration struct {
	Numbers    []NumberDeclaration    `yaml:"numbers,omitempty"`
	Attendants []AttendantDeclaration `yaml:"attendants,omitempty"`
	Queues     []QueueDeclaration     `yaml:"queues,omitempty"`
	SIPDevices []SIPDeviceDeclaration `yaml:"sip_devices,omitempty"`
}

// NumberDeclaration types one existing reservation and optionally assigns it.
// Slot is one-based within the site's reserved numbers. Subscriber is a
// one-based local user ordinal, mutually exclusive with App (a local app key).
type NumberDeclaration struct {
	Site string `yaml:"site"`
	// Slot is a one-based YAML integer selecting an existing number at this site.
	Slot  Ordinal              `yaml:"slot"`
	Route callfacts.PhoneRoute `yaml:"route"`
	// Subscriber is a one-based YAML integer selecting a user at this site. Omit when assigning to an app.
	Subscriber *Ordinal `yaml:"subscriber,omitempty"`
	App        *string  `yaml:"app,omitempty"`
}

// AttendantDeclaration declares an app and its menu of ordered queue keys.
type AttendantDeclaration struct {
	Key  string   `yaml:"key"`
	Name string   `yaml:"name"`
	Site string   `yaml:"site"`
	Menu []string `yaml:"menu,omitempty"`
}

// QueueDeclaration declares an app and its roster, independent of numbering.
type QueueDeclaration struct {
	Key    string             `yaml:"key"`
	Name   string             `yaml:"name"`
	Site   string             `yaml:"site"`
	Agents []AgentDeclaration `yaml:"agents,omitempty"`
}

// AgentDeclaration names an existing user by their own site and one-based
// local user ordinal. The user's site need not be the queue's site.
type AgentDeclaration struct {
	Site string `yaml:"site"`
	// User is a one-based YAML integer selecting a user at the agent's site.
	User    Ordinal `yaml:"user"`
	OptedIn bool    `yaml:"opted_in,omitempty"`
}

// SIPDeviceDeclaration names an independent synthetic device and its site.
type SIPDeviceDeclaration struct {
	Key  string `yaml:"key"`
	Site string `yaml:"site"`
}

// NewFromDeclaration builds the inventory using the already materialised world.
// Site references match Site.Name exactly. Slots follow PhoneRange.Numbers;
// user ordinals follow World.Users filtered to the named site. Check these
// selections after editing tenant topology or census size. Errors describe
// declaration paths and constraints without quoting submitted values.
func NewFromDeclaration(world *common.World, decl Declaration) (*Inventory, error) {
	sites, err := indexDeclarationSites(world)
	if err != nil {
		return nil, err
	}
	site := func(name, path string) (*declarationSite, error) {
		if resolved := sites[name]; resolved != nil {
			return resolved, nil
		}
		return nil, fmt.Errorf("voice.%s.site must name a resolved site", path)
	}
	var spec Spec
	for i, number := range decl.Numbers {
		path := fmt.Sprintf("numbers[%d]", i)
		s, err := site(number.Site, path)
		if err != nil {
			return nil, err
		}
		if number.Slot < 1 || int(number.Slot) > len(s.numbers) {
			return nil, fmt.Errorf("voice.%s.slot is outside the site's %d reserved numbers", path, len(s.numbers))
		}
		entry := NumberSpec{E164: s.numbers[number.Slot-1], Route: number.Route}
		switch {
		case number.Subscriber != nil && number.App != nil:
			return nil, fmt.Errorf("voice.%s cannot specify both subscriber and app", path)
		case number.Subscriber != nil:
			entry.SubscriberID, err = s.userID(*number.Subscriber, path+".subscriber")
			if err != nil {
				return nil, err
			}
		case number.App != nil:
			if !validKey(*number.App) {
				return nil, fmt.Errorf("voice.%s.app must be a synthetic app key", path)
			}
			entry.AppKey = *number.App
		}
		spec.Numbers = append(spec.Numbers, entry)
	}
	for i, attendant := range decl.Attendants {
		path := fmt.Sprintf("attendants[%d]", i)
		s, err := site(attendant.Site, path)
		if err != nil {
			return nil, err
		}
		seen := make(map[string]bool, len(attendant.Menu))
		for j, key := range attendant.Menu {
			if seen[key] {
				return nil, fmt.Errorf("voice.%s.menu[%d] repeats a queue key", path, j)
			}
			seen[key] = true
		}
		spec.Attendants = append(spec.Attendants, AttendantSpec{Key: attendant.Key, Name: attendant.Name, SiteID: s.id, MenuQueueKeys: attendant.Menu})
	}
	for i, queue := range decl.Queues {
		path := fmt.Sprintf("queues[%d]", i)
		s, err := site(queue.Site, path)
		if err != nil {
			return nil, err
		}
		entry := QueueSpec{Key: queue.Key, Name: queue.Name, SiteID: s.id}
		for j, agent := range queue.Agents {
			agentPath := fmt.Sprintf("%s.agents[%d]", path, j)
			agentSite, err := site(agent.Site, agentPath)
			if err != nil {
				return nil, err
			}
			id, err := agentSite.userID(agent.User, agentPath+".user")
			if err != nil {
				return nil, err
			}
			entry.Agents = append(entry.Agents, AgentSpec{UserID: id, OptedIn: agent.OptedIn})
		}
		spec.Queues = append(spec.Queues, entry)
	}
	for i, device := range decl.SIPDevices {
		s, err := site(device.Site, fmt.Sprintf("sip_devices[%d]", i))
		if err != nil {
			return nil, err
		}
		spec.SIPDevices = append(spec.SIPDevices, SIPDeviceSpec{Key: device.Key, SiteID: s.id})
	}
	return New(world, spec)
}

type declarationSite struct {
	id      string
	numbers []string
	users   []string
}

func (s *declarationSite) userID(ordinal Ordinal, path string) (string, error) {
	if ordinal < 1 || int(ordinal) > len(s.users) {
		return "", fmt.Errorf("voice.%s is outside the site's %d users", path, len(s.users))
	}
	return s.users[ordinal-1], nil
}

func indexDeclarationSites(world *common.World) (map[string]*declarationSite, error) {
	if world == nil {
		return nil, fmt.Errorf("voice declaration requires a resolved tenant world")
	}
	names := make(map[string]*declarationSite, len(world.Sites))
	ids := make(map[string]*declarationSite, len(world.Sites))
	for _, site := range world.Sites {
		if site.ID == "" || site.Name == "" || names[site.Name] != nil || ids[site.ID] != nil {
			return nil, fmt.Errorf("voice declaration requires distinct resolved site names and IDs")
		}
		entry := &declarationSite{id: site.ID}
		names[site.Name], ids[site.ID] = entry, entry
	}
	for _, pool := range world.PhoneRanges {
		site := ids[pool.SiteID]
		if site == nil || site.numbers != nil || len(pool.Numbers) == 0 {
			return nil, fmt.Errorf("voice declaration requires one nonempty reservation list per site with numbers")
		}
		site.numbers = pool.Numbers
	}
	for _, user := range world.Users {
		site := ids[user.SiteID]
		if site == nil || user.ID == "" {
			return nil, fmt.Errorf("voice declaration requires resolved users with declared sites")
		}
		site.users = append(site.users, user.ID)
	}
	return names, nil
}
