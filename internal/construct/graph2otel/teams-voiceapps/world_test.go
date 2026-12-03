// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"context"
	"strings"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func voiceWorld(t *testing.T) *common.World {
	t.Helper()
	w, err := common.NewWorld("voice-fixture", common.TenantConfig{
		UserCount: new(3),
		Sites:     []common.SiteConfig{{Name: "Office", Country: "GB", TimeZone: "Europe/London", PhoneCount: 3}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func buildInventory(t *testing.T, w *common.World, spec voicefacts.Spec) *voicefacts.Inventory {
	t.Helper()
	inv, err := voicefacts.New(w, spec)
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

func serviceCall(ingress voicefacts.ServiceNumber, selected callfacts.VoiceAppRoute, start, end time.Time, key string) *callfacts.Call {
	return &callfacts.Call{ID: "graph-" + key, SiteID: ingress.Number.SiteID, Start: start, End: end,
		Phone: &callfacts.PhoneCall{Route: ingress.Number.Route, Inbound: true, To: ingress.Number.E164, IsServiceNumber: true,
			ResourceAccount: callfacts.Identity{ID: ingress.Account.ID, UPN: ingress.Account.UPN, Kind: "app"},
			VoiceApp: &callfacts.VoiceAppCall{Start: start, End: end, Attendant: selected.Attendant, Queue: selected.Queue,
				ConferenceID: "conference-" + key, DialogID: "dialog-" + key}}}
}

func TestSharedIngressProjectsBothChoicesAndUnnumberedConfig(t *testing.T) {
	w := voiceWorld(t)
	site, numbers := w.Sites[0].ID, w.PhoneRanges[0].Numbers
	inv := buildInventory(t, w, voicefacts.Spec{
		Numbers: []voicefacts.NumberSpec{{E164: numbers[0], Route: callfacts.OperatorConnect, AppKey: "menu"}},
		Attendants: []voicefacts.AttendantSpec{
			{Key: "menu", Name: "Main menu", SiteID: site, MenuQueueKeys: []string{"orders", "help"}},
			{Key: "internal", Name: "Internal menu", SiteID: site},
		},
		Queues: []voicefacts.QueueSpec{
			{Key: "help", Name: "Help", SiteID: site, Agents: []voicefacts.AgentSpec{{UserID: w.Users[0].ID, OptedIn: true}}},
			{Key: "orders", Name: "Orders", SiteID: site, Agents: []voicefacts.AgentSpec{{UserID: w.Users[2].ID}, {UserID: w.Users[1].ID, OptedIn: true}}},
			{Key: "unused", Name: "Unused", SiteID: site},
		},
	})
	services := inv.ServiceNumbers()
	if len(services) != 1 || len(services[0].Routes) != 2 {
		t.Fatalf("expected one assigned ingress with two choices: %+v", services)
	}
	ingress := services[0]
	orders, help := ingress.Routes[0], ingress.Routes[1]
	apps := make(map[string]voicefacts.App)
	for _, a := range inv.Attendants() {
		apps[a.App.Name] = a.App
	}
	for _, q := range inv.Queues() {
		apps[q.App.Name] = q.App
	}
	accounts := make(map[string]string)
	for _, a := range inv.ResourceAccounts() {
		accounts[a.ID] = a.UPN
	}

	family, project := NewProjection(inv, map[string]QueuePolicy{orders.Queue.ID: {RoutingMethod: 2, Timeout: time.Minute}}, nil)
	if len(family.Collectors) != 3 {
		t.Fatalf("wrong collector registry: %v", family.Collectors)
	}
	at := time.Date(2031, 1, 3, 10, 5, 0, 0, time.UTC)
	call := func(r callfacts.VoiceAppRoute, secondsBefore, secondsAfter time.Duration, key string) *callfacts.Call {
		return serviceCall(ingress, r, at.Add(-secondsBefore*time.Second), at.Add(secondsAfter*time.Second), key)
	}
	first, waiting, other := call(orders, 10, 20, "first"), call(orders, 7, 10, "waiting"), call(help, 8, 22, "other")
	idle, outbound, wrongRoute, wrongAccount, wrongChoice := call(orders, 12, 24, "idle"), call(orders, 11, 30, "outbound"), call(orders, 13, 30, "route"), call(orders, 14, 30, "account"), call(orders, 15, 30, "choice")
	idle.Phone.To, outbound.Phone.Inbound = numbers[1], false
	wrongRoute.Phone.Route = callfacts.CallingPlan
	wrongAccount.Phone.ResourceAccount.ID = apps["Orders"].AccountID // The selected queue account is not the ingress owner.
	wrongChoice.Phone.VoiceApp.Queue.ID = apps["Unused"].ID
	missing, legacy := call(orders, 13, 20, "missing"), call(orders, 13, 20, "legacy")
	missing.Phone.ResourceAccount = callfacts.Identity{}
	legacy.Phone.Subscriber, legacy.Phone.ResourceAccount = legacy.Phone.ResourceAccount, callfacts.Identity{}
	wrongKind, both := call(orders, 13, 20, "kind"), call(orders, 13, 20, "both")
	wrongKind.Phone.ResourceAccount.Kind = "user"
	both.Phone.Subscriber = callfacts.Identity{ID: w.Users[0].ID, Kind: "user"}

	// A bounded fake source supplies the same prepared batch to the family. The
	// source chooses the menu entry and owns call bounds and leg keys.
	bridge := common.NewPrepared(func(_ context.Context, tick *common.Tick) (*callfacts.Batch, error) {
		switch tick.Now {
		case at:
			return &callfacts.Batch{Calls: []*callfacts.Call{idle, outbound, wrongRoute, wrongAccount, wrongChoice, missing, legacy, wrongKind, both, first, waiting, other}}, nil
		case at.Add(20 * time.Minute), at.Add(25 * time.Minute):
			return &callfacts.Batch{Versions: []callfacts.Version{{Call: first}, {Call: waiting}, {Call: other}}}, nil
		default:
			return &callfacts.Batch{}, nil
		}
	})
	family.Emit = bridge.Project(project)
	out := &voiceRecording{}
	tick := &common.Tick{World: w, Emitter: out}
	step := func(now time.Time, window *time.Time, want map[string]common.PollResult) []otlp.LogRecord {
		t.Helper()
		tick.Now, tick.Polls = now, &common.PollBatch{}
		prior := len(out.logs)
		if err := bridge.Prepare(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if err := family.Emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		polls := tick.Polls.Completed()
		if len(polls) != len(want) {
			t.Errorf("%s: completed polls = %+v, want %v", now, polls, want)
		}
		seen := make(map[string]bool)
		for _, poll := range polls {
			if seen[poll.Collector] || poll.Result != want[poll.Collector] || !poll.Finished.Equal(now) || poll.Duration != 0 || poll.Err != nil || poll.Panicked || poll.Cause != "" {
				t.Errorf("%s: unexpected completion: %+v", now, poll)
			}
			seen[poll.Collector] = true
			if poll.Collector == "teams.voice_apps" && window != nil {
				if poll.Watermark == nil || !poll.Watermark.Equal(*window) {
					t.Errorf("%s: watermark = %v, want drained VAAC window through %s", now, poll.Watermark, window)
				}
			} else if poll.Watermark != nil {
				t.Errorf("%s: unexpected watermark for %s: %s", now, poll.Collector, poll.Watermark)
			}
		}
		return out.logs[prior:]
	}
	admin := func(logs []otlp.LogRecord) map[string]map[string]any {
		t.Helper()
		twins := make(map[string]map[string]any)
		for _, log := range logs {
			if log.EventName != aaConfig && log.EventName != cqConfig {
				t.Errorf("unexpected event on admin poll: %s", log.EventName)
				continue
			}
			prefix := strings.TrimPrefix(log.EventName, "teams.") + "_"
			id, _ := log.Attrs[prefix+"id"].(string)
			if _, dup := twins[id]; dup || !log.Time.IsZero() {
				t.Errorf("duplicate app or invented source time: %+v", log)
			}
			twins[id] = log.Attrs
		}
		if len(twins) != len(apps) {
			t.Errorf("got %d snapshots for %d apps (including unnumbered apps)", len(twins), len(apps))
		}
		for name, app := range apps {
			a := twins[app.ID]
			if a["auto_attendant_application_instances"] != app.AccountID && a["call_queue_application_instances"] != app.AccountID {
				t.Errorf("%s missing its application instance %s: %v", name, app.AccountID, a)
			}
		}
		return twins
	}
	full := map[string]common.PollResult{"teams.voice_apps": common.PollEmpty, "teams.auto_attendants": common.PollSuccess, "teams.call_queues": common.PollSuccess}
	empty := map[string]common.PollResult{"teams.voice_apps": common.PollEmpty}
	populated := map[string]common.PollResult{"teams.voice_apps": common.PollSuccess}
	through := func(now time.Time) *time.Time { return new(now.Truncate(5 * time.Minute).Add(-15 * time.Minute)) }
	twins := admin(step(at, through(at), full))
	if logs := step(at.Add(time.Minute), nil, nil); len(logs) != 0 {
		t.Errorf("between polls: %+v", logs)
	}
	a := twins[apps["Main menu"].ID]
	if a["auto_attendant_menu_target_ids"] != apps["Orders"].AccountID+","+apps["Help"].AccountID ||
		a["auto_attendant_menu_option_target_types"] != "ApplicationEndpoint,ApplicationEndpoint,none" ||
		a["auto_attendant_menu_option_actions"] != "TransferCallToTarget,TransferCallToTarget,DisconnectCall" {
		t.Errorf("menu did not keep ordered queue account targets: %v", a)
	}
	ordersTwin, helpTwin := twins[orders.Queue.ID], twins[help.Queue.ID]
	if ordersTwin["call_queue_agent_ids"] != w.Users[2].ID+","+w.Users[1].ID || ordersTwin["call_queue_agent_opt_in_count"] != int64(1) ||
		helpTwin["call_queue_agent_ids"] != w.Users[0].ID || helpTwin["call_queue_agent_opt_in_count"] != int64(1) {
		t.Errorf("queue rosters did not come from the separate World users: %v, %v", ordersTwin, helpTwin)
	}
	if helpTwin["call_queue_routing_method"] != "unknown" || helpTwin["call_queue_routing_method_raw"] != nil || helpTwin["call_queue_timeout_threshold_seconds"] != nil {
		t.Errorf("omitted queue policy invented settings: %v", helpTwin)
	}
	for _, minute := range []int{5, 10} {
		now := at.Add(time.Duration(minute) * time.Minute)
		if logs := step(now, through(now), empty); len(logs) != 0 {
			t.Errorf("report before its delay elapsed: %+v", logs)
		}
	}
	aaAt, cqAt := at.Add(15*time.Minute), at.Add(20*time.Minute)
	aaLogs := step(aaAt, through(aaAt), populated)
	cqLogs := step(cqAt, through(cqAt), populated)
	for _, want := range []struct {
		call   *callfacts.Call
		agent  string
		result string
		wait   float64
	}{
		{first, w.Users[1].UPN, "agent_joined_conference", 2},
		{waiting, "", "disconnected", 11},
		{other, w.Users[0].UPN, "agent_joined_conference", 2},
	} {
		v := want.call.Phone.VoiceApp
		menuEnd := v.Start.Add(6 * time.Second)
		aa, cq := reportByKey(aaLogs, aaCall, "conference_id", v.ConferenceID), reportByKey(cqLogs, cqCall, "dialog_id", v.DialogID)
		if value, present := aa.Attrs["auto_attendant_call_flow"]; present {
			t.Errorf("attendant leg has an inferred VAAC call flow: %v", value)
		}
		if value, present := cq.Attrs["call_queue_final_state_action"]; present {
			t.Errorf("queue leg has an inferred VAAC final action: %v", value)
		}
		if !aa.Time.Equal(menuEnd) || aa.Attrs["auto_attendant"] != v.Attendant.ID || aa.Attrs["result"] != "transferred_to_cq" || aa.Attrs["auto_attendant_identity"] != ingress.Account.UPN {
			t.Errorf("missing or incorrect early attendant leg for %s: %+v", want.call.ID, aa)
		}
		if !cq.Time.Equal(v.End) || cq.Attrs["start_date_time"] != menuEnd.Format(time.RFC3339Nano) || cq.Attrs["conference_id"] != v.ConferenceID ||
			cq.Attrs["queue"] != v.Queue.ID || cq.Attrs["call_queue_identity"] != accounts[apps[v.Queue.DisplayName].AccountID] ||
			cq.Attrs["result"] != want.result || cq.Attrs["call_queue_duration_seconds"] != want.wait {
			t.Errorf("missing or incorrect delayed queue leg for %s: %+v", want.call.ID, cq)
		}
		if agent, _ := cq.Attrs["agent_name"].(string); agent != want.agent {
			t.Errorf("incorrect answering agent for %s: %q", want.call.ID, agent)
		}
	}
	if len(aaLogs) != 3 || len(cqLogs) != 5 {
		t.Errorf("expected three AA legs, three CQ legs and two CQ summaries, got %d AA-poll and %d CQ-poll records", len(aaLogs), len(cqLogs))
	}
	for i, log := range out.logs {
		want := common.TransportVAAC
		if log.EventName == aaConfig || log.EventName == cqConfig {
			want = common.TransportTeamsAdmin
		}
		if out.transports[i] != want {
			t.Errorf("wrong transport for %s: %s", log.EventName, out.transports[i])
		}
	}
	next := at.Add(25 * time.Minute)
	if logs := step(next, through(next), empty); len(logs) != 0 {
		t.Errorf("Graph revisions re-announced voice legs: %+v", logs)
	}
	// First export in the next calendar hour, not one hour since process start.
	nextHour := at.Add(56 * time.Minute)
	for id, a := range admin(step(nextHour, through(nextHour), full)) {
		if hash, _ := a["config_sha256"].(string); hash == "" || hash != twins[id]["config_sha256"] {
			t.Errorf("snapshot identity or hash changed for %s", id)
		}
	}
	// A jump beyond the overlap does not attest to the unscanned gap.
	admin(step(nextHour.Add(7*time.Hour), nil, full))
	if logs := step(nextHour.Add(7*time.Hour+5*time.Minute), nil, empty); len(logs) != 0 {
		t.Errorf("unexpected report legs after the jump: %+v", logs)
	}
}

func reportByKey(logs []otlp.LogRecord, event, attr, id string) otlp.LogRecord {
	for _, r := range logs {
		if r.EventName == event && r.Attrs[attr] == id {
			return r
		}
	}
	return otlp.LogRecord{}
}
