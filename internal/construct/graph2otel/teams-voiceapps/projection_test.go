// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type voiceRecording struct {
	common.Emitter // Unexpected calls to other ports fail.
	logs           []otlp.LogRecord
	transports     []common.Transport
	metrics        []otlp.Metric
}

func (r *voiceRecording) Log(transport common.Transport, log otlp.LogRecord) {
	r.logs = append(r.logs, log)
	r.transports = append(r.transports, transport)
}
func (r *voiceRecording) Metric(m otlp.Metric) { r.metrics = append(r.metrics, m) }

func TestProjectOnlyRoutesInboundAssignedCallsAndJoinsTwins(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	w := voiceWorld(t)
	site, numbers := w.Sites[0].ID, w.PhoneRanges[0].Numbers
	inv := buildInventory(t, w, voicefacts.Spec{
		Numbers:    []voicefacts.NumberSpec{{E164: numbers[0], Route: callfacts.CallingPlan, AppKey: "menu"}},
		Attendants: []voicefacts.AttendantSpec{{Key: "menu", Name: "Front Desk", SiteID: site, MenuQueueKeys: []string{"support"}}},
		Queues:     []voicefacts.QueueSpec{{Key: "support", Name: "Support", SiteID: site, Agents: []voicefacts.AgentSpec{{UserID: w.Users[0].ID, OptedIn: true}}}},
	})
	ingress := inv.ServiceNumbers()[0]
	selected := ingress.Routes[0]
	queueAccount := inv.Queues()[0].App.AccountID
	family, project := NewProjection(inv, map[string]QueuePolicy{selected.Queue.ID: {RoutingMethod: 3, Timeout: time.Minute}}, nil)
	if len(family.Collectors) != 3 {
		t.Fatalf("wrong collector registry: %v", family.Collectors)
	}
	out := &voiceRecording{}
	tick := &common.Tick{World: w, Now: at, Emitter: out}
	call := serviceCall(ingress, selected, at, at.Add(25*time.Second), "joined")
	badCall := serviceCall(ingress, selected, call.Start, call.End, "outbound")
	badCall.Phone.Inbound = false
	wrongNumber := serviceCall(ingress, selected, call.Start, call.End, "wrong-number")
	wrongNumber.Phone.To = numbers[1]
	step := func(now time.Time, batch *callfacts.Batch) {
		t.Helper()
		tick.Now = now
		if err := project(t.Context(), tick, batch); err != nil {
			t.Fatal(err)
		}
	}
	step(at, &callfacts.Batch{Calls: []*callfacts.Call{badCall, wrongNumber, call}})
	if len(out.logs) != 2 || out.logs[0].EventName != aaConfig || out.logs[1].EventName != cqConfig || out.transports[0] != common.TransportTeamsAdmin || out.logs[0].Attrs["auto_attendant_application_instances"] != ingress.Account.ID || out.logs[0].Attrs["auto_attendant_menu_target_ids"] != queueAccount {
		t.Fatalf("missing or misrouted config join: %+v", out.logs)
	}
	step(at.Add(20*time.Minute), &callfacts.Batch{Versions: []callfacts.Version{{Call: call}}})
	if len(out.logs) != 5 || out.logs[2].EventName != aaCall || out.logs[3].EventName != cqCall || out.logs[4].EventName != cqBatch || out.transports[2] != common.TransportVAAC || out.transports[3] != common.TransportVAAC {
		t.Fatalf("missing or orphan report legs: %+v", out.logs)
	}
	aa, cq := out.logs[2], out.logs[3]
	if aa.Attrs["auto_attendant"] != out.logs[0].Attrs["auto_attendant_id"] || cq.Attrs["queue"] != out.logs[1].Attrs["call_queue_id"] || aa.Attrs["conference_id"] != "conference-joined" || cq.Attrs["dialog_id"] != "dialog-joined" || cq.Attrs["agent_name"] != w.Users[0].UPN || aa.Time.Equal(cq.Time) || !cq.Time.Equal(call.End) {
		t.Fatalf("mismatched call IDs, leg clocks or source joins: %+v, %+v", aa, cq)
	}
}

func TestQueueTimeoutTwinMatchesTimedOutLeg(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	w := voiceWorld(t)
	inv := buildInventory(t, w, voicefacts.Spec{
		Numbers: []voicefacts.NumberSpec{{E164: w.PhoneRanges[0].Numbers[0], Route: callfacts.CallingPlan, AppKey: "support"}},
		Queues:  []voicefacts.QueueSpec{{Key: "support", Name: "Support", SiteID: w.Sites[0].ID}},
	})
	ingress := inv.ServiceNumbers()[0]
	route := ingress.Routes[0]
	callLength := 4 * time.Second
	for _, tc := range []struct {
		name      string
		timeout   *time.Duration
		threshold any
		wait      float64
		end       time.Duration
		result    string
	}{
		{"absent", nil, nil, 4, callLength, "disconnected"},
		{"unset", new(time.Duration(0)), nil, 4, callLength, "disconnected"},
		{"one second", new(time.Second), int64(1), 1, time.Second, "timed_out"},
		{"one and a half seconds", new(1500 * time.Millisecond), 1.5, 1.5, 1500 * time.Millisecond, "timed_out"},
		{"two seconds", new(2 * time.Second), int64(2), 2, 2 * time.Second, "timed_out"},
		{"subsecond", new(500 * time.Millisecond), 0.5, 0.5, 500 * time.Millisecond, "timed_out"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var policies map[string]QueuePolicy
			if tc.timeout != nil {
				policies = map[string]QueuePolicy{route.Queue.ID: {Timeout: *tc.timeout}}
			}
			_, project := NewProjection(inv, policies, nil)
			out := &voiceRecording{}
			tick := &common.Tick{World: w, Now: at, Emitter: out}
			call := serviceCall(ingress, route, at, at.Add(callLength), "timeout-check")
			if err := project(t.Context(), tick, &callfacts.Batch{Calls: []*callfacts.Call{call}}); err != nil {
				t.Fatal(err)
			}
			tick.Now = at.Add(20 * time.Minute)
			if err := project(t.Context(), tick, nil); err != nil {
				t.Fatal(err)
			}

			var twin, leg otlp.LogRecord
			for _, log := range out.logs {
				switch log.EventName {
				case cqConfig:
					twin = log
				case cqCall:
					leg = log
				}
			}
			if twin.Attrs["call_queue_id"] != route.Queue.ID || leg.Attrs["queue"] != route.Queue.ID {
				t.Fatalf("missing joined queue snapshot or leg: twin=%+v leg=%+v", twin, leg)
			}
			if leg.Attrs["result"] != tc.result || !leg.Time.Equal(at.Add(tc.end)) || leg.Attrs["call_queue_duration_seconds"] != tc.wait {
				t.Fatalf("wrong queue result, end or wait: %+v", leg)
			}
			got, present := twin.Attrs["call_queue_timeout_threshold_seconds"]
			if present != (tc.threshold != nil) || got != tc.threshold {
				t.Fatalf("admin timeout = %v (%T, present=%t), want %v (%T); VAAC wait = %v", got, got, present, tc.threshold, tc.threshold, leg.Attrs["call_queue_duration_seconds"])
			}
		})
	}
}

func TestDirectQueueArrivalCanPrecedeEarlierAttendantCall(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	w := voiceWorld(t)
	site, numbers := w.Sites[0].ID, w.PhoneRanges[0].Numbers
	inv := buildInventory(t, w, voicefacts.Spec{
		Numbers: []voicefacts.NumberSpec{
			{E164: numbers[0], Route: callfacts.CallingPlan, AppKey: "menu"},
			{E164: numbers[1], Route: callfacts.CallingPlan, AppKey: "support"},
		},
		Attendants: []voicefacts.AttendantSpec{{Key: "menu", Name: "Front Desk", SiteID: site, MenuQueueKeys: []string{"support"}}},
		Queues:     []voicefacts.QueueSpec{{Key: "support", Name: "Support", SiteID: site, Agents: []voicefacts.AgentSpec{{UserID: w.Users[0].ID, OptedIn: true}}}},
	})
	_, project := NewProjection(inv, nil, nil)
	out := &voiceRecording{}
	tick := &common.Tick{World: w, Now: at, Emitter: out}
	var viaAA, direct voicefacts.ServiceNumber
	for _, service := range inv.ServiceNumbers() {
		if service.Number.E164 == numbers[0] {
			viaAA = service
		} else {
			direct = service
		}
	}
	call := func(service voicefacts.ServiceNumber, start time.Time, id string) *callfacts.Call {
		return serviceCall(service, service.Routes[0], start, start.Add(time.Minute), id)
	}
	if err := project(t.Context(), tick, &callfacts.Batch{Calls: []*callfacts.Call{call(viaAA, at.Add(-time.Second), "via-attendant")}}); err != nil {
		t.Fatal(err)
	}
	tick.Now = at.Add(time.Minute)
	if err := project(t.Context(), tick, &callfacts.Batch{Calls: []*callfacts.Call{call(direct, at.Add(time.Second), "direct")}}); err != nil {
		t.Fatal(err)
	}
	tick.Now = at.Add(20 * time.Minute)
	if err := project(t.Context(), tick, nil); err != nil {
		t.Fatal(err)
	}
	got := make(map[string]any)
	for _, r := range out.logs {
		if r.EventName == cqCall {
			got[r.Attrs["dialog_id"].(string)] = r.Attrs["result"]
		}
	}
	if got["dialog-direct"] != "agent_joined_conference" || got["dialog-via-attendant"] != "disconnected" {
		t.Fatalf("agent priority followed the phone start rather than the CQ entry: %v", got)
	}
}
