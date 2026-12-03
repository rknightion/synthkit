// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"context"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/shape"
)

func TestAssignedArrivalsShareOneIngressAndItsChoices(t *testing.T) {
	w, inv := workloadFixture(t, "shared-ingress", true)
	ingress := inv.ServiceNumbers()[0]
	subscriber := inv.Subscribers()[0]
	// The seat count, demand and split are assumptions inspired by aggregate
	// evidence. They are not measured rates and never feed a shipped default.
	profile := WorkloadProfile{EmployeeStartsPerSeatBusyHour: .40, OfferedInboundPerBusyHour: 48, ServiceInboundShare: .90}
	prepare := NewPreparation(inv, &profile)
	start := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	seenCalls := map[string]*callfacts.Call{}
	keys := map[string]bool{}
	released := map[string]bool{}
	choices := map[string]int{}
	var service, people, failed int
	newKey := func(id string) {
		t.Helper()
		if common.CanonicalTenantID(id) != id || id == "" || keys[id] {
			t.Fatalf("source key is absent, not a canonical GUID, or reused: %q", id)
		}
		keys[id] = true
	}
	for now := start; !now.After(start.Add(12 * time.Hour)); now = now.Add(5 * time.Minute) {
		batch, err := prepare(t.Context(), &common.Tick{World: w, Now: now})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range batch.Calls {
			newKey(c.ID)
			seenCalls[c.ID] = c
			if c.Phone == nil {
				continue
			}
			p := c.Phone
			newKey(p.ReportID)
			if !p.Inbound || c.Organizer.Kind != "pstn" {
				t.Fatal("explicit workload without outbound share created an outbound phone call")
			}
			if !p.IsServiceNumber {
				if p.To != subscriber.Number.E164 || c.SiteID != subscriber.Number.SiteID || p.Route != subscriber.Number.Route ||
					p.Subscriber.ID != subscriber.User.ID || p.Subscriber.UPN != subscriber.User.UPN || p.ResourceAccount.ID != "" ||
					p.VoiceApp != nil || p.RoutingResult != nil || p.TrunkID != "" || len(c.Sessions) != 1 || c.Sessions[0].Callee.Identity != p.Subscriber {
					t.Fatalf("inbound subscriber does not match its whole assignment: %+v", p)
				}
				people++
				continue
			}
			service++
			if p.To != ingress.Number.E164 || c.SiteID != ingress.Number.SiteID || p.Route != ingress.Number.Route ||
				p.ResourceAccount.ID != ingress.Number.Assignment.TargetID || p.ResourceAccount.UPN != ingress.Account.UPN || p.Subscriber.ID != "" ||
				p.TrunkID != w.Trunks[0].ID || p.TrunkFQDN != w.Trunks[0].FQDN || p.RoutingResult == nil {
				t.Fatalf("service call does not match its assigned ingress/account/trunk: %+v", p)
			}
			newKey(p.RoutingCorrelationID)
			if !p.RoutingResult.Successful {
				failed++
				if p.VoiceApp != nil || len(c.Roster)+len(c.Sessions)+len(c.Modalities) != 0 {
					t.Fatal("failed service attempt represented connected media, participants or a voice-app leg")
				}
				continue
			}
			v := p.VoiceApp
			if v == nil || v.Attendant.ID != ingress.Routes[0].Attendant.ID ||
				v.Queue.ID != ingress.Routes[0].Queue.ID && v.Queue.ID != ingress.Routes[1].Queue.ID ||
				v.Start != c.Start || v.End != c.End || len(c.Roster) != 2 || len(c.Sessions) != 1 ||
				c.Roster[1].Identity != p.ResourceAccount || c.Sessions[0].Callee.Identity != p.ResourceAccount {
				t.Fatalf("connected app call did not keep the ingress account and one allowed choice: %+v", c)
			}
			newKey(v.ConferenceID)
			newKey(v.DialogID)
			choices[v.Queue.ID]++
		}
		for _, v := range batch.Versions {
			c := v.Call
			if seenCalls[c.ID] != c || c.Phone != nil && c.Phone.RoutingResult != nil && !c.Phone.RoutingResult.Successful {
				t.Fatal("foreign or unsuccessfully connected call published a call-record version")
			}
			released[c.ID] = true
		}
	}
	if len(choices) != 2 || service < 200 || people < 20 || failed < 1 || len(released) < 200 {
		t.Fatalf("insufficient cohort evidence: menu %v, %d service and %d subscriber attempts, %d failed, %d calls with versions", choices, service, people, failed, len(released))
	}
}

func TestWorkloadWithoutAssignmentDoesNotGeneratePhoneCalls(t *testing.T) {
	w, inventory := workloadFixture(t, "reserve-is-not-an-assignment", true)
	start := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	for _, inv := range []*voicefacts.Inventory{nil, inventory} {
		prepare := NewPreparation(inv, nil)
		var employees int
		for now := start; now.Before(start.Add(72 * time.Hour)); now = now.Add(5 * time.Minute) {
			for _, c := range prepareAt(t, prepare, w, now).Calls {
				if c.Phone != nil || c.Organizer.Kind != "user" {
					t.Fatal("an unconfigured workload generated an uncontrolled phone call")
				}
				employees++
			}
		}
		if employees < 70 || employees > 150 {
			t.Fatalf("default UC demand = %d over three winter weekdays, outside compatibility band [70,150]", employees)
		}
	}
	idle, err := voicefacts.New(w, voicefacts.Spec{Numbers: []voicefacts.NumberSpec{{E164: w.PhoneRanges[0].Numbers[0], Route: callfacts.CallingPlan}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, inv := range []*voicefacts.Inventory{nil, idle} {
		prepare := NewPreparation(inv, &WorkloadProfile{OfferedInboundPerBusyHour: 48})
		if b, err := prepare(t.Context(), &common.Tick{World: w, Now: start}); err == nil || b != nil || !strings.Contains(err.Error(), "assigned number") {
			t.Fatalf("unassigned positive offered demand did not fail closed: batch=%v, error=%v", b, err)
		}
	}
	zero := NewPreparation(inventory, &WorkloadProfile{})
	if b := prepareAt(t, zero, w, start); len(b.Calls)+len(b.Versions) != 0 {
		t.Fatal("explicit zero workload enabled latent traffic")
	}
}

func TestWorkloadRejectsInvalidRatesAndShares(t *testing.T) {
	w, inv := workloadFixture(t, "invalid-workloads", false)
	for _, tc := range []struct {
		name     string
		workload WorkloadProfile
		reason   string
	}{
		{"negative employee", WorkloadProfile{EmployeeStartsPerSeatBusyHour: -.1}, "rates"},
		{"nonfinite inbound", WorkloadProfile{OfferedInboundPerBusyHour: math.Inf(1)}, "rates"},
		{"excess combined peak", WorkloadProfile{OfferedInboundPerBusyHour: 5900, EmployeeStartsPerSeatBusyHour: 2}, "combined peak"},
		{"nonfinite service share", WorkloadProfile{ServiceInboundShare: math.NaN()}, "shares"},
		{"outbound share above one", WorkloadProfile{EmployeeOutboundShare: 1.01}, "shares"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := NewPreparation(inv, &tc.workload)
			if b, err := p(t.Context(), &common.Tick{World: w}); err == nil || b != nil || !strings.Contains(err.Error(), tc.reason) {
				t.Fatalf("invalid workload did not fail closed: batch=%v, error=%v", b, err)
			}
		})
	}
}

func TestHeldOutWorkloadWindows(t *testing.T) {
	// Independent workload assumptions, not rates fitted from a call export.
	profile := WorkloadProfile{EmployeeStartsPerSeatBusyHour: .40, OfferedInboundPerBusyHour: 48, ServiceInboundShare: .90}
	for _, tc := range []struct {
		seed    string
		day     int
		weekday bool
	}{
		{"december-midweek", 9, true},
		{"december-weekend", 19, false},
		{"december-holdout", 16, true},
	} {
		t.Run(tc.seed, func(t *testing.T) {
			w, inv := workloadFixture(t, tc.seed, true)
			start := time.Date(2026, 12, tc.day, 9, 20, 0, 0, time.UTC)
			end := start.Add(31 * time.Hour)
			stats := observeWindow(t, NewPreparation(inv, &profile), w, start, end)
			peakHours := localPeakHours(w.Sites[0].Location, start, end)
			checkDemand(t, "employee", len(stats.employee), 72*.40*peakHours)
			checkDemand(t, "offered service", len(stats.service), 48*.90*peakHours)
			checkDemand(t, "offered subscriber", len(stats.subscriber), 48*.10*peakHours)
			if tc.weekday && (stats.connected < 1200 || stats.connected > 1600) {
				t.Fatalf("connected starts = %d, outside provisional engineering band [1200,1600]", stats.connected)
			}
			if stats.connected != len(stats.employee)+len(stats.service)+len(stats.subscriber)-stats.failed || stats.released != stats.connected {
				t.Fatalf("attempts, connected calls and released cohort do not reconcile: connected %d, failed %d, released %d", stats.connected, stats.failed, stats.released)
			}
			if stats.versions <= stats.released {
				t.Fatal("no separately released call versions were observed")
			}
			t.Logf("peak-equivalent hours %.2f; employee %d, service offered %d, subscriber offered %d; failed %d, connected %d, released calls %d, versions %d",
				peakHours, len(stats.employee), len(stats.service), len(stats.subscriber), stats.failed, stats.connected, stats.released, stats.versions)

			// Same seed, rates and ingress, but only one menu choice.
			oneChoice := observeWindow(t, NewPreparation(workloadInventory(t, w, false), &profile), w, start, end)
			if !slices.Equal(stats.service, oneChoice.service) || !slices.Equal(stats.subscriber, oneChoice.subscriber) || !slices.Equal(stats.employee, oneChoice.employee) {
				t.Fatal("adding a menu option moved or duplicated source arrivals")
			}
			// Changing one rate must not change the other source budget or clock.
			employeeOnly := observeWindow(t, NewPreparation(inv, &WorkloadProfile{EmployeeStartsPerSeatBusyHour: .40}), w, start, end)
			inboundOnly := observeWindow(t, NewPreparation(inv, &WorkloadProfile{OfferedInboundPerBusyHour: 48, ServiceInboundShare: .90}), w, start, end)
			if !slices.Equal(stats.employee, employeeOnly.employee) || len(employeeOnly.service)+len(employeeOnly.subscriber) != 0 ||
				!slices.Equal(stats.service, inboundOnly.service) || !slices.Equal(stats.subscriber, inboundOnly.subscriber) || len(inboundOnly.employee) != 0 {
				t.Fatal("employee and offered inbound are not independent budgets")
			}
		})
	}
}

func TestServiceIngressFollowsItsLocalClockWithoutEmployees(t *testing.T) {
	seats := 0
	w, err := common.NewWorld("ingress-local-clock", common.TenantConfig{UserCount: &seats, Sites: []common.SiteConfig{
		{Name: "office", Country: "GB", TimeZone: "Europe/London"},
		{Name: "intake", Country: "US", TimeZone: "Pacific/Honolulu", PhoneCount: 2},
	}})
	if err != nil {
		t.Fatal(err)
	}
	pool := w.PhoneRanges[0]
	inv, err := voicefacts.New(w, voicefacts.Spec{
		Numbers: []voicefacts.NumberSpec{{E164: pool.Numbers[0], Route: callfacts.CallingPlan, AppKey: "queue"}},
		Queues:  []voicefacts.QueueSpec{{Key: "queue", Name: "Example direct queue", SiteID: pool.SiteID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	service := inv.ServiceNumbers()[0]
	eng := shape.New("UTC", nil)
	p := NewPreparation(inv, &WorkloadProfile{EmployeeStartsPerSeatBusyHour: .40, OfferedInboundPerBusyHour: 48, ServiceInboundShare: 1})
	start := time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
	windows := [2]int{}
	for now := start.Add(-time.Hour); !now.After(start.Add(20 * time.Hour)); now = now.Add(5 * time.Minute) {
		b, err := p(t.Context(), &common.Tick{World: w, Now: now, Shape: eng})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range b.Calls {
			phone := c.Phone
			if c.SiteID != pool.SiteID || phone == nil || !phone.Inbound || phone.To != service.Number.E164 || phone.Route != callfacts.CallingPlan ||
				phone.TrunkID != "" || phone.RoutingResult != nil || phone.VoiceApp == nil || phone.VoiceApp.Attendant.ID != "" ||
				phone.VoiceApp.Queue.ID != service.Routes[0].Queue.ID || len(c.Roster) != 2 || c.Roster[1].Identity.ID != service.Account.ID {
				t.Fatal("direct-queue arrival invented a trunk, an attendant or a user at the zero-seat ingress")
			}
			for i := range windows {
				from := start.Add(time.Duration(i*10) * time.Hour)
				if !c.Start.Before(from) && c.Start.Before(from.Add(4*time.Hour)) {
					windows[i]++
				}
			}
		}
	}
	for i, n := range windows {
		from := start.Add(time.Duration(i*10) * time.Hour)
		checkDemand(t, "zero-seat ingress", n, 48*localPeakHours(w.Sites[1].Location, from, from.Add(4*time.Hour)))
	}
	if windows[1] < 100 || windows[0] >= windows[1]/3 {
		t.Fatalf("ingress demand did not follow the assigned site's busy hours: local night/day %v", windows)
	}
}

func TestOutboundUsesOnlyTheOrganisersAssignment(t *testing.T) {
	w, inv := workloadFixture(t, "employee-outbound", false)
	pair := inv.Subscribers()[0]
	profile := WorkloadProfile{EmployeeStartsPerSeatBusyHour: .40, EmployeeOutboundShare: 1}
	bound := NewPreparation(inv, &profile)
	// Preparation owns a frozen workload input, not a live pointer to config.
	profile.EmployeeOutboundShare = 0
	internal := NewPreparation(inv, &profile)
	start := time.Date(2026, 12, 7, 8, 0, 0, 0, time.UTC)
	var outbound int
	for now := start; now.Before(start.Add(7 * 24 * time.Hour)); now = now.Add(5 * time.Minute) {
		a, b := prepareAt(t, bound, w, now).Calls, prepareAt(t, internal, w, now).Calls
		if len(a) != len(b) {
			t.Fatal("outbound share changed the employee start budget")
		}
		for i, c := range a {
			if c.Start != b[i].Start || b[i].Phone != nil {
				t.Fatal("outbound share changed the employee clock or escaped into the zero-share control")
			}
			if phone := c.Phone; phone != nil {
				if phone.Inbound || phone.From != pair.Number.E164 || c.SiteID != pair.Number.SiteID || phone.Route != pair.Number.Route ||
					phone.Subscriber.ID != pair.User.ID || phone.Subscriber.UPN != pair.User.UPN || c.Organizer != phone.Subscriber ||
					phone.ResourceAccount.ID != "" || phone.IsServiceNumber || phone.VoiceApp != nil || phone.RoutingResult != nil {
					t.Fatalf("employee used another subscriber's number or route: %+v", phone)
				}
				outbound++
			}
		}
	}
	if outbound < 5 {
		t.Fatalf("only %d eligible employees made an outbound call", outbound)
	}
}

type arrivals struct {
	employee, service, subscriber         []time.Time
	failed, connected, released, versions int
}

func observeWindow(t *testing.T, prepare func(context.Context, *common.Tick) (*callfacts.Batch, error), w *common.World, start, end time.Time) arrivals {
	t.Helper()
	var out arrivals
	announced := map[string]*callfacts.Call{}
	released := map[string]bool{}
	inWindow := func(c *callfacts.Call) bool { return !c.Start.Before(start) && c.Start.Before(end) }
	// Warm up the clock and drain longer than maximum duration plus publication
	// lag and all revision polls. Select both calls and versions by source time.
	eng := shape.New("UTC", nil)
	for now := start.Add(-time.Hour); !now.After(end.Add(3 * time.Hour)); now = now.Add(5 * time.Minute) {
		b, err := prepare(t.Context(), &common.Tick{World: w, Now: now, Shape: eng})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range b.Calls {
			if !inWindow(c) {
				continue
			}
			if announced[c.ID] != nil {
				t.Fatal("duplicate source announcement")
			}
			announced[c.ID] = c
			switch {
			case c.Phone == nil:
				out.employee = append(out.employee, c.Start)
			case c.Phone.IsServiceNumber:
				out.service = append(out.service, c.Start)
			default:
				out.subscriber = append(out.subscriber, c.Start)
			}
			if c.Phone != nil && c.Phone.RoutingResult != nil && !c.Phone.RoutingResult.Successful {
				out.failed++
			} else {
				out.connected++
			}
		}
		for _, v := range b.Versions {
			if !inWindow(v.Call) {
				continue
			}
			if announced[v.Call.ID] != v.Call || v.Call.Phone != nil && v.Call.Phone.RoutingResult != nil && !v.Call.Phone.RoutingResult.Successful {
				t.Fatal("released call is not part of the announced connected cohort")
			}
			released[v.Call.ID] = true
			out.versions++
		}
	}
	out.released = len(released)
	return out
}

func localPeakHours(location *time.Location, start, end time.Time) float64 {
	c := shape.DefaultCurve()
	var sum float64
	for now := start.Add(30 * time.Second); now.Before(end); now = now.Add(time.Minute) {
		local := now.In(location)
		sum += c.Diurnal(local) * c.BusinessWeekly(local)
	}
	return sum / 60
}

func checkDemand(t *testing.T, class string, observed int, expected float64) {
	t.Helper()
	// Five Poisson standard deviations plus rounding slack is an engineering
	// guard on these held-out draws, not a calibration confidence interval.
	if math.Abs(float64(observed)-expected) > 5*math.Sqrt(expected)+3 {
		t.Fatalf("%s arrivals = %d, do not follow modeled local exposure (mean %.1f)", class, observed, expected)
	}
}

func workloadFixture(t *testing.T, seed string, secondChoice bool) (*common.World, *voicefacts.Inventory) {
	t.Helper()
	seats := 72
	w, err := common.NewWorld(seed, common.TenantConfig{UserCount: &seats, Sites: []common.SiteConfig{{
		Name: "office", Country: "GB", TimeZone: "Europe/London", PhoneCount: 4,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return w, workloadInventory(t, w, secondChoice)
}

func workloadInventory(t *testing.T, w *common.World, secondChoice bool) *voicefacts.Inventory {
	t.Helper()
	pool := w.PhoneRanges[0]
	choices := []string{"first"}
	if secondChoice {
		choices = append(choices, "second")
	}
	inventory, err := voicefacts.New(w, voicefacts.Spec{
		Numbers: []voicefacts.NumberSpec{
			{E164: pool.Numbers[0], Route: callfacts.DirectRouting, AppKey: "desk"},
			{E164: pool.Numbers[1], Route: callfacts.OperatorConnect, SubscriberID: w.Users[0].ID},
			{E164: pool.Numbers[2], Route: callfacts.CallingPlan}, // explicitly idle
		},
		Attendants: []voicefacts.AttendantSpec{{Key: "desk", Name: "Example welcome desk", SiteID: pool.SiteID, MenuQueueKeys: choices}},
		Queues: []voicefacts.QueueSpec{
			{Key: "first", Name: "Example support", SiteID: pool.SiteID},
			{Key: "second", Name: "Example enquiries", SiteID: pool.SiteID},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return inventory
}

// prepareAt uses the same preparation boundary for every poll, including the
// separate drain polls used to observe published versions of source calls.
func prepareAt(t *testing.T, prepare func(context.Context, *common.Tick) (*callfacts.Batch, error), w *common.World, now time.Time) *callfacts.Batch {
	t.Helper()
	b, err := prepare(t.Context(), &common.Tick{World: w, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	return b
}
