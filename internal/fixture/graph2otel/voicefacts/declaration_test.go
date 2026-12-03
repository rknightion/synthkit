// SPDX-License-Identifier: AGPL-3.0-only

package voicefacts_test

import (
	"reflect"
	"testing"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
)

func declarationFixture(t *testing.T) (*common.World, voicefacts.Declaration) {
	t.Helper()
	count := 5
	topology, err := common.ResolveTopology("voice-declaration-proof", common.TenantConfig{
		UserCount: &count,
		Sites: []common.SiteConfig{
			{Name: "Main", Country: "GB", TimeZone: "Europe/London", PhoneCount: 3},
			{Name: "Branch", Country: "GB", TimeZone: "Europe/London", PhoneCount: 2},
			{Name: "Annex", Country: "GB", TimeZone: "Europe/London"},
		},
		Trunks: []common.TrunkConfig{{Name: "Main-Trunk", Site: "Main"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return topology.NewWorld(), voicefacts.Declaration{
		Numbers: []voicefacts.NumberDeclaration{
			{Site: "Main", Slot: 2, Route: callfacts.DirectRouting, App: new("reception")},
			{Site: "Branch", Slot: 1, Route: callfacts.CallingPlan, Subscriber: new(voicefacts.Ordinal(2))},
			{Site: "Main", Slot: 1, Route: callfacts.CallingPlan},
		},
		Attendants: []voicefacts.AttendantDeclaration{
			{Key: "reception", Name: "Reception", Site: "Main", Menu: []string{"service", "support"}},
		},
		Queues: []voicefacts.QueueDeclaration{
			{Key: "support", Name: "Support", Site: "Branch", Agents: []voicefacts.AgentDeclaration{{Site: "Branch", User: 1, OptedIn: true}}},
			{Key: "service", Name: "Service", Site: "Main", Agents: []voicefacts.AgentDeclaration{{Site: "Main", User: 2, OptedIn: true}, {Site: "Annex", User: 1}}},
		},
		SIPDevices: []voicefacts.SIPDeviceDeclaration{{Key: "lobby", Site: "Main"}},
	}
}

func TestVoiceDeclarationMapsOnlyExplicitAssignments(t *testing.T) {
	world, decl := declarationFixture(t)
	inv, err := voicefacts.NewFromDeclaration(world, decl)
	if err != nil {
		t.Fatal(err)
	}
	main, branch := world.Sites[0].ID, world.Sites[1].ID
	caller := world.Users[4] // Second Branch user, not the second census entry.
	numbers := inv.Numbers()
	if len(numbers) != 5 {
		t.Fatalf("number rows = %d, want all five reservations", len(numbers))
	}
	for i, want := range []struct {
		site, number string
		route        callfacts.PhoneRoute
	}{
		{main, world.PhoneRanges[0].Numbers[0], callfacts.CallingPlan},
		{main, world.PhoneRanges[0].Numbers[1], callfacts.DirectRouting},
		{main, world.PhoneRanges[0].Numbers[2], ""},
		{branch, world.PhoneRanges[1].Numbers[0], callfacts.CallingPlan},
		{branch, world.PhoneRanges[1].Numbers[1], ""},
	} {
		if got := numbers[i]; got.SiteID != want.site || got.E164 != want.number || got.Route != want.route {
			t.Errorf("number row %d = %+v, want site/number/route %+v", i, got, want)
		}
	}
	for _, i := range []int{0, 2, 4} {
		if numbers[i].Assignment != (voicefacts.Assignment{}) {
			t.Errorf("idle row %d acquired an owner: %+v", i, numbers[i].Assignment)
		}
	}
	if numbers[3].Assignment != (voicefacts.Assignment{Kind: voicefacts.SubscriberAssignment, TargetID: caller.ID}) {
		t.Errorf("Branch number assigned to %+v, want local subscriber %s", numbers[3].Assignment, caller.ID)
	}
	if got := inv.Subscribers(); !reflect.DeepEqual(got, []voicefacts.Subscriber{{Number: numbers[3], User: caller}}) {
		t.Errorf("subscribers = %+v, want only Branch slot 1 paired with local user 2", got)
	}

	attendants, queues, services := inv.Attendants(), inv.Queues(), inv.ServiceNumbers()
	if len(attendants) != 1 || len(queues) != 2 || len(services) != 1 {
		t.Fatalf("got %d attendants, %d queues, %d service numbers; want 1, 2, 1", len(attendants), len(queues), len(services))
	}
	aa, support, service, ingress := attendants[0], queues[0], queues[1], services[0]
	if aa.App.Name != "Reception" || aa.App.SiteID != main || support.App.Name != "Support" || support.App.SiteID != branch || service.App.Name != "Service" || service.App.SiteID != main {
		t.Fatalf("apps not bound to declared sites: %+v, %+v, %+v", aa.App, support.App, service.App)
	}
	if ingress.Number != numbers[1] || ingress.Account.ID != aa.App.AccountID || ingress.Account.SiteID != main ||
		numbers[1].Assignment != (voicefacts.Assignment{Kind: voicefacts.ResourceAccountAssignment, TargetID: aa.App.AccountID}) {
		t.Errorf("service number not owned by the attendant account: %+v", ingress)
	}
	if len(aa.Menu) != 2 || len(ingress.Routes) != 2 {
		t.Fatalf("menu/routes must have two choices attached to one ingress: %+v, %+v", aa.Menu, ingress.Routes)
	}
	for i, q := range []voicefacts.Queue{service, support} {
		if got := aa.Menu[i]; got.QueueID != q.App.ID || got.AccountID != q.App.AccountID || got.AccountID == got.QueueID {
			t.Errorf("choice %d = %+v, want queue config and separate account %+v", i, got, q.App)
		}
		if got := ingress.Routes[i]; got.SiteID != main || got.Number != numbers[1].E164 || got.Attendant.ID != aa.App.ID || got.Queue.ID != q.App.ID {
			t.Errorf("route %d = %+v, want same local ingress with selected config IDs", i, got)
		}
	}
	if !reflect.DeepEqual(service.Agents, []voicefacts.Agent{{User: world.Users[3], OptedIn: true}, {User: world.Users[2]}}) ||
		!reflect.DeepEqual(support.Agents, []voicefacts.Agent{{User: world.Users[1], OptedIn: true}}) {
		t.Errorf("rosters lost local ordinal or opt-in: service %+v, support %+v", service.Agents, support.Agents)
	}
	if got := inv.SIPDevices(); len(got) != 1 || got[0].SiteID != main || got[0].ID == "" {
		t.Errorf("SIP devices = %+v, want one site-scoped device", got)
	}
}

func TestVoiceDeclarationRejectsInvalidInputWithoutInventory(t *testing.T) {
	type declaration = voicefacts.Declaration
	type world = common.World
	for _, tc := range []struct {
		name   string
		change func(*world, *declaration)
	}{
		{"empty declaration", func(_ *world, d *declaration) { *d = declaration{} }},
		{"malformed site", func(_ *world, d *declaration) { d.Numbers[0].Site = "Main " }},
		{"unknown site", func(_ *world, d *declaration) { d.Attendants[0].Site = "Missing" }},
		{"unknown roster site", func(_ *world, d *declaration) { d.Queues[0].Agents[0].Site = "Missing" }},
		{"unknown device site", func(_ *world, d *declaration) { d.SIPDevices[0].Site = "Missing" }},
		{"missing slot", func(_ *world, d *declaration) { d.Numbers[0].Slot = 0 }},
		{"slot belongs to no local reservation", func(_ *world, d *declaration) { d.Numbers[1].Slot = 3 }},
		{"site without numbers", func(_ *world, d *declaration) { d.Numbers[2].Site = "Annex" }},
		{"unknown route", func(_ *world, d *declaration) { d.Numbers[0].Route = "unknown" }},
		{"missing local trunk", func(_ *world, d *declaration) { d.Numbers[1].Route = callfacts.DirectRouting }},
		{"two assignment targets", func(_ *world, d *declaration) { d.Numbers[0].Subscriber = new(voicefacts.Ordinal(1)) }},
		{"explicit zero subscriber", func(_ *world, d *declaration) { d.Numbers[1].Subscriber = new(voicefacts.Ordinal(0)) }},
		{"subscriber outside local census", func(_ *world, d *declaration) { d.Numbers[1].Subscriber = new(voicefacts.Ordinal(3)) }},
		{"empty app selector", func(_ *world, d *declaration) { d.Numbers[0].App = new("") }},
		{"unknown app", func(_ *world, d *declaration) { d.Numbers[0].App = new("missing") }},
		{"app at another site", func(_ *world, d *declaration) { d.Numbers[0].App = new("support") }},
		{"not a queue key", func(_ *world, d *declaration) { d.Attendants[0].Menu[1] = "reception" }},
		{"negative roster ordinal", func(_ *world, d *declaration) { d.Queues[1].Agents[0].User = -1 }},
		{"duplicate menu choice", func(_ *world, d *declaration) { d.Attendants[0].Menu[1] = "service" }},
		{"duplicate app key", func(_ *world, d *declaration) { d.Attendants[0].Key = "support" }},
		{"duplicate agent", func(_ *world, d *declaration) {
			d.Queues[1].Agents[1] = d.Queues[1].Agents[0]
		}},
		{"duplicate number", func(_ *world, d *declaration) { d.Numbers[2].Slot = d.Numbers[0].Slot }},
		{"duplicate subscriber", func(_ *world, d *declaration) {
			n := d.Numbers[1]
			n.Slot = 2
			d.Numbers = append(d.Numbers, n)
		}},
		{"duplicate device", func(_ *world, d *declaration) { d.SIPDevices = append(d.SIPDevices, d.SIPDevices[0]) }},
		{"ambiguous resolved site name", func(w *world, _ *declaration) { w.Sites[1].Name = w.Sites[0].Name }},
		{"ambiguous reservation slots", func(w *world, _ *declaration) { w.PhoneRanges[1].SiteID = w.PhoneRanges[0].SiteID }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, d := declarationFixture(t)
			tc.change(w, &d)
			if inv, err := voicefacts.NewFromDeclaration(w, d); inv != nil || err == nil {
				t.Errorf("invalid declaration returned inventory=%t, err=%v; want nil inventory and an error", inv != nil, err)
			}
		})
	}
}
