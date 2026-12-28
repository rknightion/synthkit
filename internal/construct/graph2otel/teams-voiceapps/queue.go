// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"slices"
	"time"
)

// routedCall is a single inbound call already admitted by the shared scheduler.
// Its IDs and time budget are source facts; this model never mints a new call.
type routedCall struct {
	attendant, attendantUPN, queue, queueUPN, conference, dialog string
	start, end                                                   time.Time
}

type queueState struct {
	waits []interval
	next  int
}

type queueArrival struct {
	call routedCall
	at   time.Time
}

type queuePlan struct {
	arrivals []queueArrival
}

type queueModel struct {
	talks  map[string][]interval
	queues map[string]*queueState
}

type interval struct {
	start, end time.Time
}

// Switch-on activity can arrive up to five minutes behind ordinary
// entries. Keep recent intervals so a later reservation does not hide
// earlier gaps. Retain the latest past release for longest-idle routing.
const resumeWindow = 5 * time.Minute

func (m *queueModel) available(id string, entry, end time.Time) time.Time {
	cutoff := entry.Add(-resumeWindow)
	var release, past time.Time
	for _, talk := range m.talks[id] {
		// An answer reserves the agent through the source call's end.
		// Reservations starting at or after that end cannot conflict.
		if talk.start.Before(end) && talk.end.After(release) {
			release = talk.end
		}
		if !talk.end.After(cutoff) && talk.end.After(past) {
			past = talk.end
		}
	}
	m.talks[id] = slices.DeleteFunc(m.talks[id], func(t interval) bool { return t.end.Before(past) })
	return release
}

func (m *queuePlan) add(call routedCall) []voiceLeg {
	if call.start.IsZero() || !call.end.After(call.start) {
		return nil
	}
	entry := call.start
	var out []voiceLeg
	if call.attendant != "" {
		// A short spoken greeting plus one keypad choice takes seconds,
		// not minutes. Its simulated budget is separate from queue wait/talk.
		entry = call.start.Add(6 * time.Second)
		result := "transferred_to_cq"
		if call.queue == "" || !entry.Before(call.end) {
			entry = minTime(entry, call.end)
			result = "service_terminated"
		}
		out = append(out, voiceLeg{app: call.attendant, identity: call.attendantUPN, conference: call.conference,
			start: call.start, end: entry, result: result, chainIndex: 1})
		if result != "transferred_to_cq" {
			return out
		}
	}
	if call.queue != "" {
		m.arrivals = append(m.arrivals, queueArrival{call, entry})
	}
	return out
}

func (m *queuePlan) drain(through time.Time, configs map[string]queueConfig, model *queueModel) []voiceLeg {
	slices.SortStableFunc(m.arrivals, func(a, b queueArrival) int { return a.at.Compare(b.at) })
	var out []voiceLeg
	n := 0
	for _, a := range m.arrivals {
		if a.at.After(through) {
			break
		}
		n++
		if cfg, ok := configs[a.call.queue]; ok {
			out = append(out, model.enter(a.call, cfg, a.at))
		}
	}
	m.arrivals = slices.Delete(m.arrivals, 0, n)
	return out
}

func (m *queueModel) enter(call routedCall, cfg queueConfig, entry time.Time) voiceLeg {
	if m.queues == nil {
		m.queues = make(map[string]*queueState)
		m.talks = make(map[string][]interval)
	}
	state := m.queues[cfg.id]
	if state == nil {
		state = &queueState{}
		m.queues[cfg.id] = state
	}
	cutoff := entry.Add(-resumeWindow)
	state.waits = slices.DeleteFunc(state.waits, func(wait interval) bool { return !wait.end.After(cutoff) })
	waiting := 0
	if cfg.overflow > 0 {
		for _, wait := range state.waits {
			if !wait.start.After(entry) && wait.end.After(entry) {
				waiting++
			}
		}
	}
	count, optedIn := len(cfg.agents), 0
	for _, a := range cfg.agents {
		if a.optedIn {
			optedIn++
		}
	}
	leg := voiceLeg{queue: true, app: call.queue, identity: call.queueUPN, conference: call.conference, dialog: call.dialog,
		start: entry, end: call.end, agents: &count, optedIn: &optedIn, target: "Disconnect"}
	if cfg.overflow > 0 && waiting >= cfg.overflow {
		leg.wait, leg.end, leg.result = new(float64), entry, "overflown"
		return leg
	}
	if cfg.timeout > 0 && !entry.Add(cfg.timeout).After(leg.end) {
		leg.end = entry.Add(cfg.timeout)
		leg.result = "timed_out"
	} else {
		leg.result = "disconnected"
	}
	// A free agent needs a moment for the invitation and connection. Once
	// answered, reserve that specific user until the admitted call ends; an
	// opted-out user contributes to roster size but never to capacity.
	firstAnswer := entry.Add(2 * time.Second)
	var answer, chosenRelease time.Time
	chosen := -1
	for offset := range cfg.agents {
		i := (state.next + offset) % len(cfg.agents)
		a := cfg.agents[i]
		if !a.optedIn {
			continue
		}
		available := m.available(a.id, entry, call.end)
		start := firstAnswer
		if available.After(start) {
			start = available
		}
		if !start.Before(leg.end) {
			continue
		}
		if chosen < 0 || start.Before(answer) || (cfg.routing != nil && *cfg.routing == 3 && start.Equal(answer) && available.Before(chosenRelease)) {
			answer, chosen, chosenRelease = start, i, available
		}
	}
	waitUntil := leg.end
	if chosen >= 0 {
		a := cfg.agents[chosen]
		leg.end, leg.result, leg.target = call.end, "agent_joined_conference", "User"
		leg.secondUPN, leg.firstIsCaller = a.upn, new(bool)
		m.talks[a.id] = append(m.talks[a.id], interval{answer, call.end})
		if cfg.routing != nil && *cfg.routing == 2 {
			state.next = (chosen + 1) % len(cfg.agents)
		}
		waitUntil = answer
	}
	if cfg.overflow > 0 {
		state.waits = append(state.waits, interval{entry, waitUntil})
	}
	wait := waitUntil.Sub(entry).Seconds()
	leg.wait = &wait
	return leg
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
