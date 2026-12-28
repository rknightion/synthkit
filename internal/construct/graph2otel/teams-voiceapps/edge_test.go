// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"maps"
	"slices"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestVoiceResumeProjectsReadyCalls(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	w := voiceWorld(t)
	site := w.Sites[0].ID
	inv := buildInventory(t, w, voicefacts.Spec{
		Numbers:    []voicefacts.NumberSpec{{E164: w.PhoneRanges[0].Numbers[0], Route: callfacts.CallingPlan, AppKey: "menu"}},
		Attendants: []voicefacts.AttendantSpec{{Key: "menu", Name: "Front Desk", SiteID: site, MenuQueueKeys: []string{"support"}}},
		Queues: []voicefacts.QueueSpec{{Key: "support", Name: "Support", SiteID: site, Agents: []voicefacts.AgentSpec{
			{UserID: w.Users[0].ID}, {UserID: w.Users[1].ID, OptedIn: true}, {UserID: w.Users[2].ID, OptedIn: true},
		}}},
	})
	ingress := inv.ServiceNumbers()[0]
	route := ingress.Routes[0]
	call := func(id string, start, length time.Duration) *callfacts.Call {
		return serviceCall(ingress, route, at.Add(start), at.Add(start+length), id)
	}
	_, project := NewProjection(inv, map[string]QueuePolicy{route.Queue.ID: {RoutingMethod: 2}}, nil)
	step := func(offset time.Duration, mode common.AreaMode, batch *callfacts.Batch) (*voiceRecording, []common.CompletedPoll) {
		t.Helper()
		out, polls := &voiceRecording{}, &common.PollBatch{}
		tick := &common.Tick{World: w, Now: at.Add(offset), AreaMode: mode, Emitter: out, Polls: polls}
		if err := project(t.Context(), tick, batch); err != nil {
			t.Fatal(err)
		}
		return out, polls.Completed()
	}
	baseline, _ := step(0, common.AreaNormal, &callfacts.Batch{Calls: []*callfacts.Call{call("baseline", -50*time.Minute, time.Minute)}})
	// Warm traffic rotates through both opted-in agents. Its later legs
	// are still held behind the ordinary scan cutoff.
	pending := call("pending", -4*time.Minute, time.Minute)
	later := call("later", -2*time.Minute, time.Minute)
	step(time.Minute, common.AreaMuted, &callfacts.Batch{Calls: []*callfacts.Call{
		call("hidden-first", -40*time.Minute, time.Minute),
		call("hidden-busy", -37*time.Minute, 3*time.Minute), pending, later,
	}})
	step(5*time.Minute, common.AreaMuted, nil)
	const resumedAt = 6*time.Minute + 59*time.Second
	now := at.Add(resumedAt)
	const recentStart = 5*time.Minute + 58*time.Second
	fresh := call("fresh", recentStart, time.Minute)
	ordinary := call("ordinary", recentStart, time.Minute)
	ignored := call("version-only", recentStart, time.Minute)
	unassigned := call("unassigned", recentStart, time.Minute)
	unassigned.Phone.To = w.PhoneRanges[0].Numbers[1]
	unfinished := call("unfinished", -11*time.Minute, time.Second)
	unfinished.End = now.Add(time.Second) // The app itself terminated before the ordinary cutoff.
	future := call("future", resumedAt-time.Second, time.Minute)
	edge := &callfacts.Batch{Edge: &callfacts.Cohort{
		Calls: []*callfacts.Call{fresh, unassigned, unfinished, future}, Versions: []callfacts.Version{{Call: ignored}},
	}}
	// Presence of a cohort cannot activate it on normal or muted dispatch.
	for offset, mode := range []common.AreaMode{common.AreaMuted, common.AreaNormal} {
		out, polls := step(5*time.Minute+time.Duration(offset+1)*time.Second, mode, edge)
		if len(out.logs) != 0 || len(polls) != 0 {
			t.Fatalf("non-resumed cohort produced logs or completions: %+v, %+v", out.logs, polls)
		}
	}
	shared := slices.Clone(edge.Edge.Calls)
	resumed, polls := step(resumedAt, common.AreaResumed, &callfacts.Batch{Calls: []*callfacts.Call{ordinary}, Edge: edge.Edge})
	if !slices.Equal(edge.Edge.Calls, shared) {
		t.Fatal("projection changed the shared edge cohort")
	}
	if len(polls) != 0 || len(resumed.logs) != 5 {
		t.Errorf("want two Admin twins, two fresh legs and one batch, no poll: logs=%+v polls=%+v", resumed.logs, polls)
	}
	if leg := reportByKey(resumed.logs, aaCall, "conference_id", unfinished.Phone.VoiceApp.ConferenceID); !leg.Time.IsZero() {
		t.Errorf("ended app leg leaked from unfinished parent: %+v", leg)
	}
	for _, name := range []string{aaConfig, cqConfig} {
		before, after := voiceEvents(baseline, name), voiceEvents(resumed, name)
		if len(before) != 1 || len(after) != 1 || before[0].Body != after[0].Body || !maps.Equal(before[0].Attrs, after[0].Attrs) {
			t.Fatalf("Admin census changed on resume: %+v, %+v", before, after)
		}
	}
	aaEnd := fresh.Start.Add(6 * time.Second)
	aa := reportByKey(resumed.logs, aaCall, "conference_id", "conference-fresh")
	cq := reportByKey(resumed.logs, cqCall, "dialog_id", "dialog-fresh")
	if !aa.Time.Equal(aaEnd) || aa.Attrs["auto_attendant"] != route.Attendant.ID || aa.Attrs["result"] != "transferred_to_cq" ||
		aa.Attrs["start_date_time"] != fresh.Start.Format(time.RFC3339Nano) || aa.Attrs["call_duration"] != float64(6) ||
		!cq.Time.Equal(fresh.End) || cq.Attrs["start_date_time"] != aaEnd.Format(time.RFC3339Nano) || cq.Attrs["call_duration"] != float64(54) ||
		cq.Attrs["conference_id"] != aa.Attrs["conference_id"] || cq.Attrs["first_is_caller"] != false ||
		cq.Attrs["queue"] != route.Queue.ID || cq.Attrs["agent_name"] != w.Users[2].UPN || cq.Attrs["call_queue_agent_opt_in_count"] != int64(2) ||
		cq.Attrs["result"] != "agent_joined_conference" || cq.Attrs["call_queue_duration_seconds"] != float64(2) {
		t.Fatalf("wrong switch-on raw legs: AA=%+v CQ=%+v", aa, cq)
	}
	want := knownVoiceBatch(1, 0)
	want["queue"] = route.Queue.ID
	assertVoiceBatch(t, resumed, now, want)
	assertAreaRates(t, resumed, now, route.Queue.ID, 1, 0)
	s := areaMetric(t, resumed, "teams.auto_attendant.calls").Numbers
	h := areaMetric(t, resumed, "teams.call_queue.wait_time").Histograms
	if len(s) != 1 || s[0].Value != 2 || !s[0].Start.Equal(at) || !s[0].Time.Equal(now) || len(h) != 1 || h[0].Count != 2 || h[0].Sum != 4 ||
		!h[0].HasMinMax || h[0].Min != 2 || h[0].Max != 2 || !slices.Equal(h[0].BucketCounts, []uint64{0, 2, 0, 0, 0, 0, 0, 0, 0, 0}) || !h[0].Start.Equal(at) || !h[0].Time.Equal(now) {
		t.Fatalf("lifetime included something other than the active baseline and fresh legs: %+v, %+v", s, h)
	}
	duplicate, polls := step(resumedAt, common.AreaResumed, edge)
	if len(duplicate.logs) != 0 || len(duplicate.metrics) != 0 || len(polls) != 0 {
		t.Fatalf("repeated dispatch re-observed the cohort: %+v, %+v", duplicate, polls)
	}
	// Both ordinary queue entries fall after the 10:06 source minute.
	// Dropping the ordinary minute boundary would assign the later one
	// first on resume, ahead of this earlier entry supplied on the next tick.
	earlier := call("earlier", recentStart-time.Second, time.Minute)
	standing, polls := step(7*time.Minute, common.AreaNormal, &callfacts.Batch{Calls: []*callfacts.Call{earlier}, Edge: edge.Edge})
	assertAreaRates(t, standing, at.Add(7*time.Minute), route.Queue.ID, 1, 0)
	if len(standing.logs) != 0 || len(polls) != 0 {
		t.Fatalf("standing read replayed the edge: %+v, %+v", standing.logs, polls)
	}
	cleared, polls := step(10*time.Minute, common.AreaNormal, nil)
	if len(polls) != 1 || polls[0].Result != common.PollEmpty || polls[0].Watermark == nil || !polls[0].Watermark.Equal(at.Add(-5*time.Minute)) || len(cleared.logs) != 0 {
		t.Fatalf("normal empty refresh moved cadence or replayed legs: %+v, %+v", cleared.logs, polls)
	}
	for _, m := range cleared.metrics {
		if m.Name == "teams.call_queue.answer_rate" || m.Name == "teams.call_queue.abandon_rate" {
			t.Fatalf("empty refresh retained a standing ratio: %+v", m)
		}
	}
	next, polls := step(15*time.Minute, common.AreaNormal, nil)
	if len(polls) != 1 || polls[0].Result != common.PollSuccess || len(next.logs) != 5 {
		t.Fatalf("edge disturbed the warm pending state: %+v, %+v", next.logs, polls)
	}
	for i, call := range []*callfacts.Call{pending, later} {
		v := call.Phone.VoiceApp
		leg := reportByKey(next.logs, cqCall, "dialog_id", v.DialogID)
		if !leg.Time.Equal(v.End) || leg.Attrs["call_queue_duration_seconds"] != float64(2) || leg.Attrs["agent_name"] != w.Users[2-i].UPN {
			t.Fatalf("edge disturbed the warm round-robin assignment: %+v", leg)
		}
	}
	held, polls := step(20*time.Minute, common.AreaNormal, nil)
	if len(held.logs) != 0 || len(polls) != 1 || polls[0].Result != common.PollEmpty || polls[0].Watermark == nil || !polls[0].Watermark.Equal(at.Add(5*time.Minute)) {
		t.Fatalf("same-period ordinary calls escaped the lag: %+v, %+v", held.logs, polls)
	}
	released, polls := step(25*time.Minute, common.AreaNormal, nil)
	if len(released.logs) != 5 || len(polls) != 1 || polls[0].Result != common.PollSuccess || polls[0].Watermark == nil || !polls[0].Watermark.Equal(at.Add(10*time.Minute)) {
		t.Fatalf("ordinary queue did not release on its own cadence: %+v, %+v", released.logs, polls)
	}
	// The switch-on call holds the second agent through ordinary.End.
	// The first agent can take the earlier call, then the final second
	// of the ordinary call once that earlier reservation expires.
	for i, c := range []*callfacts.Call{earlier, ordinary} {
		leg := reportByKey(released.logs, cqCall, "dialog_id", c.Phone.VoiceApp.DialogID)
		if !leg.Time.Equal(c.End) || leg.Attrs["result"] != "agent_joined_conference" || leg.Attrs["call_queue_duration_seconds"] != []float64{2, 53}[i] || leg.Attrs["agent_name"] != w.Users[1].UPN {
			t.Fatalf("not assigned in ordinary source order: %+v", leg)
		}
	}
}

func TestVoiceResumeDueCollisionUsesOnlyCompleteOrdinaryCounts(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	w := voiceWorld(t)
	inv := buildInventory(t, w, voicefacts.Spec{
		Numbers: []voicefacts.NumberSpec{{E164: w.PhoneRanges[0].Numbers[0], Route: callfacts.CallingPlan, AppKey: "support"}},
		Queues: []voicefacts.QueueSpec{{Key: "support", Name: "Support", SiteID: w.Sites[0].ID, Agents: []voicefacts.AgentSpec{
			{UserID: w.Users[0].ID, OptedIn: true},
		}}},
	})
	ingress := inv.ServiceNumbers()[0]
	route := ingress.Routes[0]
	call := func(id string, start, length time.Duration) *callfacts.Call {
		return serviceCall(ingress, route, at.Add(start), at.Add(start+length), id)
	}
	for _, tc := range []struct {
		name        string
		missing     time.Duration
		wantResult  common.PollResult
		wantKnown   int64
		wantAbandon int64
	}{
		{"complete", 0, common.PollSuccess, 3, 2},
		{"partial", time.Minute, common.PollPartial, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, project := NewProjection(inv, nil, nil)
			start := &common.Tick{World: w, Now: at, AreaMode: common.AreaMuted, Emitter: &voiceRecording{}}
			origin := at.Add(-time.Minute)
			if err := project(t.Context(), start, &callfacts.Batch{Source: callfacts.SourceBatch{Origin: origin, From: origin, Through: at}}); err != nil {
				t.Fatal(err)
			}
			now := at.Add(20 * time.Minute)
			out, polls := &voiceRecording{}, &common.PollBatch{}
			tick := &common.Tick{World: w, Now: now, AreaMode: common.AreaResumed, Emitter: out, Polls: polls}
			first := call("normal-first", 2*time.Minute, time.Second)
			second := call("normal-second", 3*time.Minute, time.Second)
			fresh := call("fresh", -21*time.Minute, time.Minute)
			batch := &callfacts.Batch{
				Calls: []*callfacts.Call{first, second}, Edge: &callfacts.Cohort{Calls: []*callfacts.Call{fresh}},
				Source: callfacts.SourceBatch{Origin: origin, From: at.Add(tc.missing), Through: now},
			}
			if err := project(t.Context(), tick, batch); err != nil {
				t.Fatal(err)
			}
			answer, abandon := 1/float64(tc.wantKnown), float64(tc.wantAbandon)/float64(tc.wantKnown)
			assertVoiceBatch(t, out, now, map[string]any{"queue": route.Queue.ID, "known_result_legs": tc.wantKnown,
				"answered_legs": int64(1), "abandoned_legs": tc.wantAbandon, "answer_share": answer, "abandon_share": abandon})
			assertAreaRates(t, out, now, route.Queue.ID, answer, abandon)
			completed := polls.Completed()
			if len(completed) != 1 || completed[0].Collector != voiceCollector || !completed[0].Finished.Equal(now) || completed[0].Result != tc.wantResult {
				t.Fatalf("edge modified the real poll completion: %+v", completed)
			}
			if wm := completed[0].Watermark; tc.missing == 0 && (wm == nil || !wm.Equal(at.Add(5*time.Minute))) || tc.missing != 0 && wm != nil {
				t.Fatalf("wrong coverage watermark: %v", wm)
			}
			if len(voiceEvents(out, cqCall)) != 3 {
				t.Fatalf("ordinary partial or fresh raw legs lost: %+v", out.logs)
			}
			for _, c := range []*callfacts.Call{first, second, fresh} {
				if l := reportByKey(out.logs, cqCall, "dialog_id", c.Phone.VoiceApp.DialogID); !l.Time.Equal(c.End) {
					t.Fatalf("lost or retimed source leg %s: %+v", c.ID, l)
				}
			}
			h := areaMetric(t, out, "teams.call_queue.wait_time").Histograms
			if len(h) != 1 || h[0].Count != 3 || h[0].Sum != 4 || h[0].Min != 1 || h[0].Max != 2 || !h[0].HasMinMax ||
				!slices.Equal(h[0].BucketCounts, []uint64{2, 1, 0, 0, 0, 0, 0, 0, 0, 0}) || !h[0].Start.Equal(at) || !h[0].Time.Equal(now) {
				t.Fatalf("active waits were lost or counted twice: %+v", h)
			}
			if tc.missing == 0 {
				return
			}
			// A failed ordinary read with no eligible rows is not made
			// successful by the independent ready cohort.
			failedAt := now.Add(5 * time.Minute)
			freshAgain := call("fresh-after-partial", -16*time.Minute, time.Minute)
			tick.Now, tick.Emitter, tick.Polls = failedAt, &voiceRecording{}, &common.PollBatch{}
			if err := project(t.Context(), tick, &callfacts.Batch{
				Source: callfacts.SourceBatch{Origin: origin, From: now, Through: failedAt},
				Edge:   &callfacts.Cohort{Calls: []*callfacts.Call{freshAgain}},
			}); err != nil {
				t.Fatal(err)
			}
			completed = tick.Polls.Completed()
			if len(completed) != 1 || completed[0].Result != common.PollFailure || completed[0].Watermark != nil || completed[0].Cause != "accounting_mismatch" {
				t.Fatalf("edge repaired an incomplete ordinary window: %+v", completed)
			}
			want := knownVoiceBatch(1, 0)
			want["queue"] = route.Queue.ID
			assertVoiceBatch(t, tick.Emitter.(*voiceRecording), failedAt, want)

			// Missing starts can still imply missing leg ends for an hour.
			spillAt := now.Add(6 * time.Hour)
			tick.Now, tick.Emitter, tick.Polls, tick.AreaMode = spillAt, &voiceRecording{}, &common.PollBatch{}, common.AreaNormal
			if err := project(t.Context(), tick, &callfacts.Batch{Source: callfacts.SourceBatch{Origin: origin, From: failedAt, Through: spillAt}}); err != nil {
				t.Fatal(err)
			}
			completed = slices.DeleteFunc(tick.Polls.Completed(), func(p common.CompletedPoll) bool { return p.Collector != voiceCollector })
			if len(completed) != 1 || completed[0].Result != common.PollFailure || completed[0].Watermark != nil {
				t.Fatalf("missing starts can still affect this end-time window: %+v", completed)
			}
			// Once the possible leg ends age out, a fully observed current
			// window can publish rates without claiming historical continuity.
			recoveredAt := now.Add(7 * time.Hour)
			regular := call("recovered", 7*time.Hour+2*time.Minute, time.Minute)
			tick.Now, tick.Emitter, tick.Polls = recoveredAt, &voiceRecording{}, &common.PollBatch{}
			if err := project(t.Context(), tick, &callfacts.Batch{
				Source: callfacts.SourceBatch{Origin: origin, From: spillAt, Through: recoveredAt},
				Calls:  []*callfacts.Call{regular},
			}); err != nil {
				t.Fatal(err)
			}
			completed = slices.DeleteFunc(tick.Polls.Completed(), func(p common.CompletedPoll) bool { return p.Collector != voiceCollector })
			if len(completed) != 1 || completed[0].Result != common.PollSuccess || completed[0].Watermark != nil {
				t.Fatalf("recovery did not distinguish current and continuous coverage: %+v", completed)
			}
			assertAreaRates(t, tick.Emitter.(*voiceRecording), recoveredAt, route.Queue.ID, 1, 0)
		})
	}
}

func TestVoiceResumeZeroDenominatorMasksOnlyObservedQueue(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	for _, result := range []string{"", "timed_out"} {
		t.Run("result="+result, func(t *testing.T) {
			var p voicePoll
			step := func(now time.Time, mode common.AreaMode, input voiceInput) (*voiceRecording, []common.CompletedPoll) {
				t.Helper()
				out := &voiceRecording{}
				var polls []common.CompletedPoll
				p.poll(now, mode, "test-tenant", input, func(name string, l otlp.LogRecord) {
					l.EventName = name
					out.Log(common.TransportVAAC, l)
				}, out.Metric, func(p common.CompletedPoll) { polls = append(polls, p) })
				return out, polls
			}
			other := "00000000-0000-4000-8000-000000000001"
			end := at.Add(-15 * time.Minute)
			step(at, common.AreaMuted, voiceInput{ordinary: []voiceLeg{
				{queue: true, app: testCQ, dialog: "hidden", end: end, result: "agent_joined_conference"},
				{queue: true, app: other, dialog: "other", end: end, result: "disconnected"},
			}})
			now := at.Add(time.Minute)
			fresh := voiceLeg{queue: true, app: testCQ, dialog: "fresh", start: now, end: now, result: result, wait: new(float64)}
			unkeyed, future, aged, alreadySeen := fresh, fresh, fresh, fresh
			unkeyed.dialog = ""
			future.dialog, future.start, future.end = "future", now, now.Add(time.Nanosecond)
			agedTime := end.Add(-voiceOverlap - time.Nanosecond)
			aged.dialog, aged.start, aged.end = "aged", agedTime, agedTime
			alreadySeen.dialog = "hidden"
			seen, grid, watermark := maps.Clone(p.seen), p.last, p.watermark
			out, polls := step(now, common.AreaResumed, voiceInput{edge: []voiceLeg{fresh, fresh, unkeyed, future, aged, alreadySeen}})
			if !maps.Equal(p.seen, seen) || !p.last.Equal(grid) || !p.watermark.Equal(watermark) || len(p.pending) != 0 {
				t.Fatal("edge changed the ordinary scan state")
			}
			b := map[string]any{"queue": testCQ, "known_result_legs": int64(0), "answered_legs": int64(0), "abandoned_legs": int64(0)}
			wantAnswer, wantAbandon := map[string]float64{other: 0}, map[string]float64{other: 1}
			if result != "" {
				b["known_result_legs"], b["answer_share"], b["abandon_share"] = int64(1), float64(0), float64(0)
				wantAnswer[testCQ], wantAbandon[testCQ] = 0, 0
			}
			assertVoiceBatch(t, out, now, b)
			legs := voiceEvents(out, cqCall)
			if len(legs) != 1 || !legs[0].Time.Equal(now) || legs[0].Attrs["dialog_id"] != fresh.dialog || legs[0].Attrs["call_duration"] != float64(0) || len(polls) != 0 {
				t.Fatalf("duplicate, unkeyed or ineligible legs affected the edge: %+v, %+v", legs, polls)
			}
			h := areaMetric(t, out, "teams.call_queue.wait_time").Histograms
			if len(h) != 1 || h[0].Count != 1 || h[0].Sum != 0 || h[0].Min != 0 || h[0].Max != 0 || !h[0].HasMinMax || h[0].BucketCounts[0] != 1 {
				t.Fatalf("measured zero wait was lost or counted twice: %+v", h)
			}
			assertRates := func(out *voiceRecording, now time.Time) {
				t.Helper()
				for name, want := range map[string]map[string]float64{"teams.call_queue.answer_rate": wantAnswer, "teams.call_queue.abandon_rate": wantAbandon} {
					got := make(map[string]float64)
					for _, p := range areaMetric(t, out, name).Numbers {
						id := p.Attrs["queue"].(string)
						if _, duplicate := got[id]; duplicate || !p.Time.Equal(now) {
							t.Fatalf("duplicate or stale standing point: %+v", p)
						}
						got[id] = p.Value
					}
					if !maps.Equal(got, want) {
						t.Fatalf("%s: got %v, want %v", name, got, want)
					}
				}
			}
			assertRates(out, now)
			later, polls := step(now.Add(time.Minute), common.AreaNormal, voiceInput{})
			assertRates(later, now.Add(time.Minute))
			if len(later.logs) != 0 || len(polls) != 0 {
				t.Fatalf("standing observation replayed the batch: %+v, %+v", later.logs, polls)
			}
		})
	}
}

func TestVoicePartialScanKeepsOrdinaryStandingOutsideEdge(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	w := voiceWorld(t)
	site, numbers := w.Sites[0].ID, w.PhoneRanges[0].Numbers
	inv := buildInventory(t, w, voicefacts.Spec{
		Numbers: []voicefacts.NumberSpec{
			{E164: numbers[0], Route: callfacts.CallingPlan, AppKey: "first"},
			{E164: numbers[1], Route: callfacts.CallingPlan, AppKey: "second"},
		},
		Queues: []voicefacts.QueueSpec{
			{Key: "first", Name: "First", SiteID: site, Agents: []voicefacts.AgentSpec{{UserID: w.Users[0].ID, OptedIn: true}}},
			{Key: "second", Name: "Second", SiteID: site},
		},
	})
	var first, second voicefacts.ServiceNumber
	for _, ingress := range inv.ServiceNumbers() {
		if ingress.Number.E164 == numbers[0] {
			first = ingress
		} else {
			second = ingress
		}
	}
	firstID, secondID := first.Routes[0].Queue.ID, second.Routes[0].Queue.ID
	short := func(ingress voicefacts.ServiceNumber, id string) *callfacts.Call {
		return serviceCall(ingress, ingress.Routes[0], at.Add(2*time.Minute), at.Add(2*time.Minute+time.Second), id)
	}
	firstRow, secondRow := short(first, "ordinary-first"), short(second, "ordinary-second")
	fresh := serviceCall(first, first.Routes[0], at.Add(-21*time.Minute), at.Add(-20*time.Minute), "fresh-answer")
	for _, tc := range []struct {
		name string
		edge bool
	}{
		{"normal due without edge", false},
		{"overlapping edge and untouched ordinary queue", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, project := NewProjection(inv, nil, nil)
			step := func(now time.Time, mode common.AreaMode, batch *callfacts.Batch) (*voiceRecording, []common.CompletedPoll) {
				t.Helper()
				out, polls := &voiceRecording{}, &common.PollBatch{}
				tick := &common.Tick{World: w, Now: now, AreaMode: mode, Emitter: out, Polls: polls}
				if err := project(t.Context(), tick, batch); err != nil {
					t.Fatal(err)
				}
				return out, polls.Completed()
			}
			origin := at.Add(-time.Minute)
			step(at, common.AreaNormal, &callfacts.Batch{Source: callfacts.SourceBatch{Origin: origin, From: origin, Through: at}})
			now := at.Add(20 * time.Minute)
			batch := &callfacts.Batch{
				Calls:  []*callfacts.Call{firstRow, secondRow},
				Source: callfacts.SourceBatch{Origin: origin, From: at.Add(time.Minute), Through: now},
			}
			mode := common.AreaNormal
			wantRows := []*callfacts.Call{firstRow, secondRow}
			var firstAnswer int64
			if tc.edge {
				mode = common.AreaResumed
				batch.Edge = &callfacts.Cohort{Calls: []*callfacts.Call{fresh}}
				wantRows = append(wantRows, fresh)
				firstAnswer = 1
			}
			out, polls := step(now, mode, batch)
			if len(polls) != 1 || polls[0].Collector != voiceCollector || !polls[0].Finished.Equal(now) || polls[0].Result != common.PollPartial ||
				polls[0].Cause != "accounting_mismatch" || polls[0].Watermark != nil {
				t.Fatalf("ordinary completion lost its partial coverage: %+v", polls)
			}
			if legs := voiceEvents(out, cqCall); len(legs) != len(wantRows) {
				t.Fatalf("wrong raw leg count: %+v", legs)
			}
			for _, call := range wantRows {
				id := call.Phone.VoiceApp.DialogID
				if row := reportByKey(out.logs, cqCall, "dialog_id", id); !row.Time.Equal(call.End) {
					t.Fatalf("lost or retimed raw leg %s: %+v", id, row)
				}
			}
			if summaries := voiceEvents(out, cqBatch); len(summaries) != 2 {
				t.Fatalf("want one summary per queue: %+v", summaries)
			}
			for id, answered := range map[string]int64{firstID: firstAnswer, secondID: 0} {
				want := knownVoiceBatch(answered, 1-answered)
				want["queue"] = id
				row := reportByKey(out.logs, cqBatch, "queue", id)
				if !row.Time.Equal(now) || !maps.Equal(row.Attrs, want) {
					t.Fatalf("wrong partial/edge counts for %s: %+v; want %v", id, row, want)
				}
			}
			assertStanding := func(at time.Time, out *voiceRecording) {
				t.Helper()
				for name, want := range map[string]map[string]float64{
					"teams.call_queue.answer_rate":  {firstID: float64(firstAnswer), secondID: 0},
					"teams.call_queue.abandon_rate": {firstID: float64(1 - firstAnswer), secondID: 1},
				} {
					m := areaMetric(t, out, name)
					got := make(map[string]float64)
					for _, p := range m.Numbers {
						got[p.Attrs["queue"].(string)] = p.Value
						if !p.Time.Equal(at) {
							t.Fatalf("wrong standing observation clock: %+v", p)
						}
					}
					if len(m.Numbers) != 2 || !maps.Equal(got, want) {
						t.Fatalf("%s: got %v, want %v", name, got, want)
					}
				}
			}
			assertStanding(now, out)
			later := now.Add(time.Minute)
			standing, polls := step(later, common.AreaNormal, nil)
			assertStanding(later, standing)
			if len(standing.logs) != 0 || len(polls) != 0 {
				t.Fatalf("off-grid standing observation replayed logs or moved cadence: %+v, %+v", standing.logs, polls)
			}
		})
	}
}

func voiceEvents(out *voiceRecording, name string) []otlp.LogRecord {
	var got []otlp.LogRecord
	for _, l := range out.logs {
		if l.EventName == name {
			got = append(got, l)
		}
	}
	return got
}

func assertVoiceBatch(t *testing.T, out *voiceRecording, now time.Time, want map[string]any) {
	t.Helper()
	got := voiceEvents(out, cqBatch)
	if len(got) != 1 || !got[0].Time.Equal(now) || !maps.Equal(got[0].Attrs, want) {
		t.Fatalf("queue batch at %s: got %+v, want %v", now, got, want)
	}
}

func TestVoiceResumeAgentTalkIntervals(t *testing.T) {
	now := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	w := voiceWorld(t)
	inv := buildInventory(t, w, voicefacts.Spec{
		Numbers: []voicefacts.NumberSpec{{E164: w.PhoneRanges[0].Numbers[0], Route: callfacts.CallingPlan, AppKey: "support"}},
		Queues: []voicefacts.QueueSpec{{Key: "support", Name: "Support", SiteID: w.Sites[0].ID, Agents: []voicefacts.AgentSpec{
			{UserID: w.Users[0].ID, OptedIn: true},
		}}},
	})
	ingress := inv.ServiceNumbers()[0]
	call := func(id string, start, end time.Duration) *callfacts.Call {
		return serviceCall(ingress, ingress.Routes[0], now.Add(start), now.Add(end), id)
	}
	// An immediate observation fits between two ordinary calls, but only
	// after the first agent reservation ends. All three publish out of order.
	first := call("first", -4*time.Minute, -3*time.Minute)
	last := call("last", -time.Minute, -time.Second)
	fresh := call("fresh", -210*time.Second, -2*time.Minute)
	_, project := NewProjection(inv, nil, nil)
	out := &voiceRecording{}
	tick := &common.Tick{World: w, Now: now.Add(-time.Minute), AreaMode: common.AreaMuted, Emitter: out}
	if err := project(t.Context(), tick, &callfacts.Batch{Calls: []*callfacts.Call{first, last}}); err != nil {
		t.Fatal(err)
	}
	tick.Now, tick.AreaMode = now, common.AreaResumed
	if err := project(t.Context(), tick, &callfacts.Batch{Edge: &callfacts.Cohort{Calls: []*callfacts.Call{fresh}}}); err != nil {
		t.Fatal(err)
	}
	if legs := voiceEvents(out, cqCall); len(legs) != 1 || legs[0].Attrs["dialog_id"] != "dialog-fresh" {
		t.Fatalf("expected only the switch-on leg immediately, got %+v", legs)
	}
	tick.Now, tick.AreaMode = now.Add(15*time.Minute), common.AreaNormal
	if err := project(t.Context(), tick, nil); err != nil {
		t.Fatal(err)
	}
	var previousEnd time.Time
	for _, c := range []*callfacts.Call{first, fresh, last} {
		leg := reportByKey(out.logs, cqCall, "dialog_id", c.Phone.VoiceApp.DialogID)
		if leg.Attrs["agent_name"] != w.Users[0].UPN || leg.Attrs["result"] != "agent_joined_conference" || !leg.Time.Equal(c.End) {
			t.Fatalf("missing answer in available slot for %s: %+v", c.ID, leg)
		}
		start, err := time.Parse(time.RFC3339Nano, leg.Attrs["start_date_time"].(string))
		if err != nil {
			t.Fatal(err)
		}
		answer := start.Add(time.Duration(leg.Attrs["call_queue_duration_seconds"].(float64) * float64(time.Second)))
		if answer.Before(previousEnd) {
			t.Fatalf("overlapping agent talk intervals: answer %v before previous end %v", answer, previousEnd)
		}
		if !answer.Before(leg.Time) || c == fresh && !answer.Equal(first.End) {
			t.Fatalf("unexpected talk interval for %s: [%v, %v)", c.ID, answer, leg.Time)
		}
		previousEnd = leg.Time
	}
}
