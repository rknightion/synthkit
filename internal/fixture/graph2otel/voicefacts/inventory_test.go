// SPDX-License-Identifier: AGPL-3.0-only

package voicefacts_test

import (
	"slices"
	"strings"
	"testing"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
)

func inventoryInput(t *testing.T) (*common.World, voicefacts.Spec) {
	t.Helper()
	count := 3
	w, err := common.NewWorld("voice-fixture", common.TenantConfig{
		UserCount: &count,
		Sites: []common.SiteConfig{
			{Name: "Office", Country: "GB", TimeZone: "Europe/London", PhoneCount: 3},
			{Name: "Branch", Country: "GB", TimeZone: "Europe/London"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	site, nums := w.Sites[0].ID, w.PhoneRanges[0].Numbers
	return w, voicefacts.Spec{
		Numbers: []voicefacts.NumberSpec{
			{E164: nums[0], Route: callfacts.DirectRouting, AppKey: "menu"},
			{E164: nums[1], Route: callfacts.CallingPlan, SubscriberID: w.Users[0].ID},
		},
		Attendants: []voicefacts.AttendantSpec{
			{Key: "menu", Name: "Example Menu", SiteID: site, MenuQueueKeys: []string{"orders", "help"}},
		},
		Queues: []voicefacts.QueueSpec{
			{Key: "help", Name: "Example Help", SiteID: site, Agents: []voicefacts.AgentSpec{{UserID: w.Users[0].ID}}},
			{Key: "orders", Name: "Example Orders", SiteID: site, Agents: []voicefacts.AgentSpec{{UserID: w.Users[1].ID, OptedIn: true}}},
		},
		SIPDevices: []voicefacts.SIPDeviceSpec{{Key: "help", SiteID: site}},
	}
}

func TestAssignmentsTieOneIngressToOrderedChoicesAndKeepReserve(t *testing.T) {
	w, spec := inventoryInput(t)
	inv, err := voicefacts.New(w, spec)
	if err != nil {
		t.Fatal(err)
	}
	numbers, subs, services := inv.Numbers(), inv.Subscribers(), inv.ServiceNumbers()
	if len(numbers) != 3 || len(subs) != 1 || len(services) != 1 {
		t.Fatalf("want three reservations, a subscriber and one service group; got %+v, %+v, %+v", numbers, subs, services)
	}
	a, q := inv.Attendants(), inv.Queues()
	if len(a) != 1 || len(a[0].Menu) != 2 || len(q) != 2 || len(services[0].Routes) != 2 {
		t.Fatalf("one attendant must reach both queues: %+v, %+v, %+v", a, q, services)
	}
	// Both queues are reachable without a number or a second assignment.
	for choice, idx := range []int{1, 0} {
		menu, route, queue := a[0].Menu[choice], services[0].Routes[choice], q[idx]
		if menu.QueueID != queue.App.ID || menu.AccountID != queue.App.AccountID ||
			route.Queue.ID != queue.App.ID || route.Attendant.ID != a[0].App.ID ||
			route.Number != numbers[0].E164 || route.SiteID != w.Sites[0].ID {
			t.Fatalf("choice %d must join the same ingress to queue %q: menu=%+v route=%+v", choice, queue.App.Name, menu, route)
		}
	}
	service := services[0]
	wantNums := w.PhoneRanges[0].Numbers
	if service.Number != numbers[0] || service.Number.E164 != wantNums[0] ||
		service.Number.Route != callfacts.DirectRouting ||
		service.Number.Assignment != (voicefacts.Assignment{Kind: voicefacts.ResourceAccountAssignment, TargetID: service.Account.ID}) ||
		service.Account.ID != a[0].App.AccountID || service.Account.SiteID != service.Number.SiteID {
		t.Fatalf("service assignment must join the reserved number to the attendant account; got %+v", service)
	}
	if subs[0].Number != numbers[1] || numbers[1].E164 != wantNums[1] || numbers[1].Route != callfacts.CallingPlan ||
		subs[0].User != w.Users[0] || numbers[1].Assignment != (voicefacts.Assignment{Kind: voicefacts.SubscriberAssignment, TargetID: w.Users[0].ID}) {
		t.Fatalf("subscriber assignment must use the actual world user and reservation; got %+v", subs[0])
	}
	if reserve := numbers[2]; reserve.E164 != wantNums[2] || reserve.Assignment != (voicefacts.Assignment{}) || reserve.Route != "" {
		t.Fatalf("unselected reservation gained ownership or type: %+v", reserve)
	}
	if len(q[0].Agents) != 1 || q[0].Agents[0] != (voicefacts.Agent{User: w.Users[0]}) ||
		len(q[1].Agents) != 1 || q[1].Agents[0] != (voicefacts.Agent{User: w.Users[1], OptedIn: true}) {
		t.Fatalf("queue rosters must keep world user identity and opt-in: %+v", q)
	}
}

func TestIdentityNamespacesAreDistinctAndStableAcrossEdits(t *testing.T) {
	w, spec := inventoryInput(t)
	first, err := voicefacts.New(w, spec)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{w.Users[0].ID: "subscriber", w.Users[1].ID: "agent"}
	add := func(id, what string) {
		t.Helper()
		if common.CanonicalTenantID(id) != id || id == "" {
			t.Fatalf("%s has no canonical synthetic GUID: %q", what, id)
		}
		if prev := seen[id]; prev != "" {
			t.Fatalf("%s and %s reused identity %q", prev, what, id)
		}
		seen[id] = what
	}
	for _, n := range first.Numbers() {
		add(n.ID, "number row")
	}
	for _, a := range first.Attendants() {
		add(a.App.ID, "attendant config")
	}
	for _, q := range first.Queues() {
		add(q.App.ID, "queue config")
	}
	accounts, devices := first.ResourceAccounts(), first.SIPDevices()
	if len(accounts) != 3 || len(devices) != 1 || devices[0].SiteID != w.Sites[0].ID {
		t.Fatalf("want three app accounts and one separate sited SIP device; got %+v, %+v", accounts, devices)
	}
	upns := map[string]bool{}
	for _, u := range w.Users {
		upns[u.UPN] = true
	}
	for _, a := range accounts {
		add(a.ID, "app account")
		local, domain, _ := strings.Cut(a.UPN, "@")
		if local == "" || domain != w.Domain || upns[a.UPN] {
			t.Fatalf("account %s has no distinct tenant-scoped synthetic UPN: %q", a.ID, a.UPN)
		}
		upns[a.UPN] = true
	}
	add(devices[0].ID, "SIP device with a key reused by a queue")

	spec.Attendants[0].Name = "Example Renamed"
	slices.Reverse(spec.Attendants[0].MenuQueueKeys)
	slices.Reverse(spec.Queues)
	spec.Numbers[0].E164 = w.PhoneRanges[0].Numbers[2]
	next, err := voicefacts.New(w, spec)
	if err != nil {
		t.Fatal(err)
	}
	before, after := first.ServiceNumbers()[0], next.ServiceNumbers()[0]
	if after.Account.ID != before.Account.ID || after.Account.UPN != before.Account.UPN ||
		after.Routes[0].Attendant.ID != before.Routes[0].Attendant.ID || after.Routes[0].Attendant.DisplayName != spec.Attendants[0].Name ||
		after.Routes[0].Queue.ID != before.Routes[1].Queue.ID || after.Routes[1].Queue.ID != before.Routes[0].Queue.ID ||
		after.Number.ID != first.Numbers()[2].ID || next.Numbers()[0].ID != before.Number.ID ||
		next.Numbers()[0].Assignment.Kind != voicefacts.Unassigned || next.SIPDevices()[0] != devices[0] {
		t.Fatalf("a rename, menu reorder or reassignment changed unrelated identities: before=%+v after=%+v", before, after)
	}
}

func TestInvalidTopologyReturnsNoInventory(t *testing.T) {
	cases := []struct {
		name string
		edit func(*common.World, *voicefacts.Spec)
	}{
		{"empty spec", func(_ *common.World, s *voicefacts.Spec) { *s = voicefacts.Spec{} }},
		{"unreserved number", func(_ *common.World, s *voicefacts.Spec) { s.Numbers[0].E164 = "+12025550112" }},
		{"duplicate number", func(_ *common.World, s *voicefacts.Spec) { s.Numbers[1].E164 = s.Numbers[0].E164 }},
		{"two owners for number", func(w *common.World, s *voicefacts.Spec) { s.Numbers[0].SubscriberID = w.Users[0].ID }},
		{"unknown subscriber", func(_ *common.World, s *voicefacts.Spec) { s.Numbers[1].SubscriberID = "unknown" }},
		{"cross-site subscriber", func(w *common.World, s *voicefacts.Spec) { s.Numbers[1].SubscriberID = w.Users[1].ID }},
		{"missing route type", func(_ *common.World, s *voicefacts.Spec) { s.Numbers[0].Route = "" }},
		{"direct routing without trunk", func(w *common.World, _ *voicefacts.Spec) { w.Trunks = nil }},
		{"multiple primary numbers for user", func(_ *common.World, s *voicefacts.Spec) {
			s.Numbers[0].AppKey, s.Numbers[0].SubscriberID = "", s.Numbers[1].SubscriberID
		}},
		{"multiple primary numbers for app", func(_ *common.World, s *voicefacts.Spec) {
			s.Numbers[1].AppKey, s.Numbers[1].SubscriberID = s.Numbers[0].AppKey, ""
		}},
		{"unknown app assignment", func(_ *common.World, s *voicefacts.Spec) { s.Numbers[0].AppKey = "unknown" }},
		{"unknown menu queue", func(_ *common.World, s *voicefacts.Spec) { s.Attendants[0].MenuQueueKeys[1] = "unknown" }},
		{"duplicate app key", func(_ *common.World, s *voicefacts.Spec) { s.Attendants[0].Key = s.Queues[0].Key }},
		{"unknown opted-in agent", func(_ *common.World, s *voicefacts.Spec) { s.Queues[1].Agents[0].UserID = "unknown" }},
		{"duplicate agent", func(_ *common.World, s *voicefacts.Spec) {
			s.Queues[1].Agents = append(s.Queues[1].Agents, s.Queues[1].Agents[0])
		}},
		{"no idle reserve", func(w *common.World, s *voicefacts.Spec) {
			s.Numbers = append(s.Numbers, voicefacts.NumberSpec{E164: w.PhoneRanges[0].Numbers[2], Route: callfacts.OperatorConnect, SubscriberID: w.Users[2].ID})
		}},
		{"device at unknown site", func(_ *common.World, s *voicefacts.Spec) { s.SIPDevices[0].SiteID = "unknown" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, spec := inventoryInput(t)
			tc.edit(w, &spec)
			if inv, err := voicefacts.New(w, spec); err == nil || inv != nil {
				t.Fatalf("invalid topology must fail without partial output: inventory returned=%t, err=%v", inv != nil, err)
			}
		})
	}
}

func TestPartialAdoptionDoesNotInferOtherAssignments(t *testing.T) {
	w, spec := inventoryInput(t)
	spec.Numbers[0].AppKey = spec.Queues[0].Key
	spec.Numbers[1].SubscriberID = "" // Keep known type on an idle reservation.
	spec.Attendants, spec.SIPDevices = nil, nil
	spec.Queues = spec.Queues[:1]
	inv, err := voicefacts.New(w, spec)
	if err != nil {
		t.Fatal(err)
	}
	numbers, services, queues := inv.Numbers(), inv.ServiceNumbers(), inv.Queues()
	if len(services) != 1 || len(services[0].Routes) != 1 || len(queues) != 1 ||
		services[0].Routes[0].Queue.ID != queues[0].App.ID || services[0].Routes[0].Attendant.ID != "" ||
		services[0].Number.Assignment.TargetID != queues[0].App.AccountID ||
		len(inv.Subscribers()) != 0 || len(inv.Attendants()) != 0 || len(inv.SIPDevices()) != 0 {
		t.Fatalf("want only the explicitly assigned direct queue; got numbers=%+v services=%+v queues=%+v", numbers, services, queues)
	}
	if numbers[1].Route != callfacts.CallingPlan || numbers[1].Assignment.Kind != voicefacts.Unassigned || numbers[2].Route != "" {
		t.Fatalf("classified idle rows must stay idle, with no inferred type on other rows: %+v", numbers)
	}
}

func TestOneAdaptersEditsCannotChangeAnotherAdaptersFacts(t *testing.T) {
	w, spec := inventoryInput(t)
	inv, err := voicefacts.New(w, spec)
	if err != nil {
		t.Fatal(err)
	}
	selected := inv.ServiceNumbers()[0].Routes[0]
	agent := w.Users[1]
	nums := inv.Numbers()
	nums[0].Assignment.TargetID = "edited"
	inv.ServiceNumbers()[0].Routes[0] = callfacts.VoiceAppRoute{}
	inv.Attendants()[0].Menu[0] = voicefacts.MenuChoice{}
	inv.Queues()[1].Agents[0] = voicefacts.Agent{}
	spec.Queues[1].Agents[0].OptedIn = false
	w.Users[1].UPN = "changed"
	w.PhoneRanges[0].Numbers[0] = "changed"
	fresh := inv.ServiceNumbers()[0]
	if fresh.Routes[0] != selected || inv.Numbers()[0] != fresh.Number ||
		inv.Attendants()[0].Menu[0].QueueID != selected.Queue.ID ||
		inv.Queues()[1].Agents[0] != (voicefacts.Agent{User: agent, OptedIn: true}) {
		t.Fatal("private inventory changed through a read view or constructor input")
	}
}
