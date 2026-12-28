// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"testing"
	"time"
)

func TestOneOptedInAgentCannotAnswerConcurrentCalls(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	const active = "support@example.net"
	policy := queueConfig{id: testCQ, routing: new(3), timeout: 45 * time.Second, overflow: 5,
		agents: []queueAgent{{id: "off", upn: "offline@example.net"}, {id: "on", upn: active, optedIn: true}}}
	var q queuePlan
	var model queueModel
	step := func(start time.Time, budget time.Duration, suffix string) (voiceLeg, voiceLeg) {
		f := routedCall{attendant: testAA, queue: testCQ, conference: "conference-" + suffix, dialog: "dialog-" + suffix, start: start, end: start.Add(budget)}
		legs := q.add(f)
		legs = append(legs, q.drain(f.end, map[string]queueConfig{testCQ: policy}, &model)...)
		if len(legs) != 2 || legs[0].queue || !legs[1].queue || !legs[0].start.Equal(start) || !legs[0].end.Equal(legs[1].start) || legs[1].end.After(f.end) || legs[1].end.Before(legs[1].start) || legs[0].conference != f.conference || legs[1].dialog != f.dialog {
			t.Fatalf("legs left routed call budget/keys: %+v", legs)
		}
		return legs[0], legs[1]
	}
	firstAA, first := step(at, 20*time.Second, "one")
	_, second := step(at, time.Minute, "two")
	_, third := step(at, 12*time.Second, "three")
	_, quiet := step(at.Add(2*time.Minute), 20*time.Second, "four")
	if firstAA.result != "transferred_to_cq" || first.result != "agent_joined_conference" || *first.agents != 2 || *first.optedIn != 1 || first.secondUPN != active {
		t.Fatalf("first call did not use the available opted-in agent: %+v", first)
	}
	if second.result != "agent_joined_conference" || second.secondUPN != active || *second.wait <= *first.wait || second.start.Add(time.Duration(*second.wait*float64(time.Second))).Before(first.end) {
		t.Fatalf("busy agent answered too early or did not report contention: %+v", second)
	}
	if third.result != "disconnected" || third.target != "Disconnect" || third.secondUPN != "" || *third.wait <= *first.wait {
		t.Fatalf("caller with exhausted time budget must abandon without an agent: %+v", third)
	}
	if quiet.result != "agent_joined_conference" || *quiet.wait != *first.wait {
		t.Fatalf("queue did not recover after the burst: %+v", quiet)
	}
}
