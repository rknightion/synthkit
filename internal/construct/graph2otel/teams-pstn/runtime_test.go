// SPDX-License-Identifier: AGPL-3.0-only

package teamspstn

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestPreparedPhoneReportsShareCallsAndKeepPollTimeSeparate(t *testing.T) {
	const pstn, direct = "teams.pstn_calls", "teams.direct_routing_calls"
	start := time.Date(2026, 1, 12, 14, 0, 0, 0, time.UTC)
	batch := &callfacts.Batch{Calls: []*callfacts.Call{
		{ID: "usage-call", Start: start, End: start.Add(90 * time.Second), Phone: &callfacts.PhoneCall{
			Route: callfacts.OperatorConnect, Inbound: true, ReportID: "usage-row",
		}},
		{ID: "direct-call", Start: start, End: start.Add(17 * time.Minute), Phone: &callfacts.PhoneCall{
			Route: callfacts.DirectRouting, ReportID: "direct-row", TrunkFQDN: "edge.example.test",
			RoutingCorrelationID: "direct-correlation", RoutingResult: &callfacts.RoutingResult{Successful: true, SIPCode: 200, Phrase: "OK"},
		}},
	}}
	// Later versions of an announced call are not new report rows.
	versions := &callfacts.Batch{Versions: []callfacts.Version{{Call: batch.Calls[0]}}}
	origin := start.Add(-time.Minute)
	through := origin
	bridge := common.NewPrepared(func(_ context.Context, tick *common.Tick) (*callfacts.Batch, error) {
		out := *batch
		batch = versions
		out.Source = callfacts.SourceBatch{Origin: origin, From: through, Through: tick.Now}
		through = tick.Now
		return &out, nil
	})
	family, project := NewReportFamily()
	if len(family.Collectors) != 2 || family.Collectors[0].Name != pstn || family.Collectors[1].Name != direct {
		t.Fatalf("report collector registration: %+v", family.Collectors)
	}
	emit := bridge.Project(project)
	at := func(minutes, cursorMinutes int, results ...common.PollResult) *reportCapture {
		t.Helper()
		capture := newReportCapture(t)
		now := start.Add(time.Duration(minutes) * time.Minute)
		tick := &common.Tick{Now: now, Emitter: &reportRuntimeCapture{capture}, Polls: &common.PollBatch{}}
		if err := bridge.Prepare(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if err := emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		got := tick.Polls.Completed()
		if len(got) != len(results) {
			t.Fatalf("at %s: got %d completions, want %d", now, len(got), len(results))
		}
		cursor := start.Add(time.Duration(cursorMinutes) * time.Minute)
		for i, result := range results {
			if p := got[i]; p.Collector != []string{pstn, direct}[i] || p.Result != result || !p.Finished.Equal(now) ||
				p.Watermark == nil || !p.Watermark.Equal(cursor) || p.Duration != 0 || p.Err != nil {
				t.Fatalf("at %s: unexpected completion: %+v; want %s at cursor %s", now, p, result, cursor)
			}
		}
		return capture
	}
	if r := at(0, -15, common.PollEmpty, common.PollEmpty); len(r.logs)+len(r.metrics) != 0 {
		t.Fatalf("published before source window: %+v", r)
	}
	p := at(15, 0, common.PollSuccess, common.PollEmpty)
	if len(p.logs) != 1 || p.logs[0].EventName != "teams.pstn_call" || !p.logs[0].Time.Equal(start) || p.logs[0].Attrs["call_id"] != "usage-call" {
		t.Fatalf("expected only the ready PSTN row at original time: %+v", p.logs)
	}
	p.point(t, "teams.pstn.calls", "{call}", 1, start, start.Add(15*time.Minute), map[string]any{"call_type": "user_in", "connectivity_type": "operator_connect"})
	p.point(t, "teams.pstn.minutes", "min", 1.5, start, start.Add(15*time.Minute), nil)
	if r := at(17, 0); len(r.logs) != 0 {
		t.Fatalf("publication readiness bypassed the poll grid: %+v", r.logs)
	}
	// The 20-minute grid tick was missed: finish at 21, drain to 5.
	d := at(21, 5, common.PollEmpty, common.PollSuccess)
	if len(d.logs) != 2 || d.logs[0].EventName != "teams.direct_routing_call" || !d.logs[0].Time.Equal(start) ||
		d.logs[0].Attrs["correlation_id"] != "direct-correlation" || d.logs[1].EventName != "teams.direct_routing_poll" || !d.logs[1].Time.Equal(start.Add(21*time.Minute)) {
		t.Fatalf("expected Direct Routing row and poll at their own times: %+v", d.logs)
	}
	assertAbsent(t, d.logs[0].Attrs, "call_id", "call_end_sub_reason")
	trunk := map[string]any{"trunk_fqdn": "edge.example.test"}
	attempt := map[string]any{"outcome": "answered", "sip_class": "2xx", "trunk_fqdn": "edge.example.test"}
	d.point(t, "teams.direct_routing.calls", "{call}", 1, start, start.Add(21*time.Minute), attempt)
	d.point(t, "teams.direct_routing.network_effectiveness_ratio", "1", 1, time.Time{}, start.Add(21*time.Minute), trunk)
	reexport := at(22, 0)
	if len(reexport.logs) != 0 {
		t.Fatalf("intervening export replayed reports: %+v", reexport.logs)
	}
	reexport.point(t, "teams.direct_routing.calls", "{call}", 1, start, start.Add(22*time.Minute), attempt)
	reexport.point(t, "teams.direct_routing.network_effectiveness_ratio", "1", 1, time.Time{}, start.Add(22*time.Minute), trunk)
	empty := at(25, 10, common.PollEmpty, common.PollEmpty)
	if _, present := empty.metrics["teams.direct_routing.network_effectiveness_ratio"]; len(empty.logs) != 0 || present {
		t.Fatalf("empty next poll retained effectiveness or replayed an observation: %+v", empty)
	}
	empty.point(t, "teams.direct_routing.calls", "{call}", 1, start, start.Add(25*time.Minute), attempt)
	empty.point(t, "teams.pstn.minutes", "min", 1.5, start, start.Add(25*time.Minute), nil)
}

func TestPreparedPhoneReportsDoNotCertifyCancelledTransfer(t *testing.T) {
	start := time.Date(2026, 1, 12, 14, 0, 0, 0, time.UTC)
	for _, warm := range []bool{false, true} {
		name := "cold"
		if warm {
			name = "after completed poll"
		}
		t.Run(name, func(t *testing.T) {
			origin := start.Add(-time.Minute)
			through := origin
			bridge := common.NewPrepared(func(_ context.Context, tick *common.Tick) (*callfacts.Batch, error) {
				b := &callfacts.Batch{Source: callfacts.SourceBatch{Origin: origin, From: through, Through: tick.Now}}
				through = tick.Now
				return b, nil
			})
			_, project := NewReportFamily()
			emit := bridge.Project(project)
			prepare := func(at time.Time) *common.Tick {
				t.Helper()
				tick := &common.Tick{Now: at, Emitter: &reportRuntimeCapture{newReportCapture(t)}, Polls: &common.PollBatch{}}
				if err := bridge.Prepare(t.Context(), tick); err != nil {
					t.Fatal(err)
				}
				return tick
			}
			if warm {
				tick := prepare(start)
				if err := emit(t.Context(), tick); err != nil {
					t.Fatal(err)
				}
				if got := tick.Polls.Completed(); len(got) != 2 || got[0].Result != common.PollEmpty || got[1].Result != common.PollEmpty {
					t.Fatalf("expected two initial empty polls, got %+v", got)
				}
			}
			// Preparation advanced, but neither report received the batch.
			lost := prepare(start.Add(5 * time.Minute))
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := emit(ctx, lost); err != context.Canceled || len(lost.Polls.Completed()) != 0 {
				t.Fatalf("cancelled projection: error %v, polls %+v", err, lost.Polls.Completed())
			}
			resumed := prepare(start.Add(20 * time.Minute))
			if err := emit(t.Context(), resumed); err != nil {
				t.Fatal(err)
			}
			got := resumed.Polls.Completed()
			if len(got) != 2 {
				t.Fatalf("resumed projection: expected two incomplete polls, got %+v", got)
			}
			for _, poll := range got {
				if poll.Result != common.PollFailure || poll.Cause != "accounting_mismatch" ||
					poll.Watermark == nil || !poll.Watermark.IsZero() || !poll.Finished.Equal(resumed.Now) {
					t.Fatalf("resumed projection certified missing input: %+v", poll)
				}
			}
		})
	}
}

func TestPreparedPhoneReportsKeepMutedWindowsWarmWithoutCounting(t *testing.T) {
	start := time.Date(2026, 1, 12, 14, 0, 0, 0, time.UTC)
	usage := func(id string, at time.Time, duration time.Duration, route callfacts.PhoneRoute) *callfacts.Call {
		return &callfacts.Call{ID: id, Start: at, End: at.Add(duration), Phone: &callfacts.PhoneCall{
			Route: route, Inbound: true, ReportID: id,
		}}
	}
	routing := func(id string, at time.Time, duration time.Duration, trunk string, success bool, sip int) *callfacts.Call {
		return &callfacts.Call{Start: at, End: at.Add(duration), Phone: &callfacts.PhoneCall{
			Route: callfacts.DirectRouting, ReportID: id, TrunkFQDN: trunk,
			RoutingResult: &callfacts.RoutingResult{Successful: success, SIPCode: sip},
		}}
	}
	const edge, sibling = "edge.example.test", "sibling.example.test"
	old := start.Add(-16 * time.Minute)
	pending := start.Add(-12 * time.Minute)
	visible := usage("visible-pstn", old, time.Minute, callfacts.OperatorConnect)
	origin := start.Add(-time.Hour)
	through := origin
	var batch callfacts.Batch
	bridge := common.NewPrepared(func(_ context.Context, tick *common.Tick) (*callfacts.Batch, error) {
		batch.Source = callfacts.SourceBatch{Origin: origin, From: through, Through: tick.Now}
		through = tick.Now
		return &batch, nil
	})
	_, project := NewReportFamily()
	emit := bridge.Project(project)
	at := func(minute int, mode common.AreaMode, results ...common.PollResult) *reportCapture {
		t.Helper()
		now := start.Add(time.Duration(minute) * time.Minute)
		capture := newReportCapture(t)
		var emitter common.Emitter = &reportRuntimeCapture{capture}
		if mode == common.AreaMuted {
			emitter = mutedReportEmitter{}
		}
		tick := &common.Tick{Now: now, Emitter: emitter, AreaMode: mode, Polls: &common.PollBatch{}}
		if err := bridge.Prepare(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if err := emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		batch = callfacts.Batch{}
		got := tick.Polls.Completed()
		if len(got) != len(results) {
			t.Fatalf("minute %d: got %d completions, want %d", minute, len(got), len(results))
		}
		for i, result := range results {
			p := got[i]
			if p.Collector != []string{pstnCollector, directRoutingCollector}[i] || p.Result != result || !p.Finished.Equal(now) ||
				p.Watermark == nil || !p.Watermark.Equal(now.Add(-15*time.Minute)) || p.Err != nil || p.Cause != "" {
				t.Fatalf("minute %d: unexpected completion %+v, want %s", minute, p, result)
			}
		}
		return capture
	}
	checkSums := func(t *testing.T, r *reportCapture, minute int, calls, minutes float64) {
		t.Helper()
		now := start.Add(time.Duration(minute) * time.Minute)
		r.point(t, "teams.pstn.calls", "{call}", calls, start, now, map[string]any{"call_type": "user_in", "connectivity_type": "operator_connect"})
		r.point(t, "teams.pstn.minutes", "min", minutes, start, now, nil)
		r.point(t, "teams.direct_routing.calls", "{call}", calls, start, now, map[string]any{"trunk_fqdn": edge, "outcome": "answered", "sip_class": "2xx"})
	}
	const ratio = "teams.direct_routing.network_effectiveness_ratio"
	batch.Calls = []*callfacts.Call{visible, routing("visible-dr", old, time.Second, edge, true, 200)}
	baseline := at(0, common.AreaNormal, common.PollSuccess, common.PollSuccess)
	checkSums(t, baseline, 0, 1, 1)
	baseline.point(t, ratio, "1", 1, time.Time{}, start, map[string]any{"trunk_fqdn": edge})

	batch.Calls = []*callfacts.Call{
		// Older source times do not make these visible: they first arrive during mute.
		usage("muted-pstn", old, 2*time.Minute, callfacts.OperatorConnect),
		usage("muted-plan", old, 3*time.Minute, callfacts.CallingPlan),
		routing("muted-dr", old, time.Second, edge, true, 200),
		routing("muted-dr-failed", old, time.Second, edge, false, 503),
		routing("muted-other-trunk", old, time.Second, sibling, false, 503),
		// These are in the muted input too, but only become eligible on the next active poll.
		usage("pending-pstn", pending, 19*time.Minute, callfacts.OperatorConnect),
		routing("pending-dr", pending, 19*time.Minute, edge, true, 200),
	}
	at(1, common.AreaMuted)
	at(5, common.AreaMuted, common.PollSuccess, common.PollSuccess)
	resumed := at(6, common.AreaResumed)
	if len(resumed.logs) != 0 {
		t.Errorf("resume replayed rows or a poll summary: %+v", resumed.logs)
	}
	t.Run("resume retains visible sums and starts", func(t *testing.T) {
		checkSums(t, resumed, 6, 1, 1)
	})
	t.Run("resume reads the muted snapshot", func(t *testing.T) {
		gauge := resumed.metrics[ratio]
		if len(gauge.Numbers) != 2 {
			t.Fatalf("expected two current trunks at resume: %+v", gauge)
		}
		for i, want := range []struct {
			trunk string
			value float64
		}{{edge, 0.5}, {sibling, 0}} {
			one := newReportCapture(t)
			point := gauge
			point.Numbers = gauge.Numbers[i : i+1]
			one.metrics[ratio] = point
			one.point(t, ratio, "1", want.value, time.Time{}, start.Add(6*time.Minute), map[string]any{"trunk_fqdn": want.trunk})
		}
	})

	batch.Versions = []callfacts.Version{{Call: visible}}
	active := at(10, common.AreaNormal, common.PollSuccess, common.PollSuccess)
	if len(active.logs) != 3 || active.logs[0].EventName != "teams.pstn_call" || active.logs[0].Attrs["id"] != "pending-pstn" ||
		!active.logs[0].Time.Equal(pending) || active.logs[1].EventName != "teams.direct_routing_call" ||
		active.logs[1].Attrs["id"] != "pending-dr" || !active.logs[1].Time.Equal(pending) ||
		active.logs[2].EventName != "teams.direct_routing_poll" || !active.logs[2].Time.Equal(start.Add(10*time.Minute)) ||
		active.logs[2].Attrs["poll_attempts"] != int64(1) || active.logs[2].Attrs["effective_attempts"] != int64(1) {
		t.Errorf("next active poll did not publish exactly the newly eligible rows: %+v", active.logs)
	}
	t.Run("active adds only the newly eligible rows", func(t *testing.T) {
		checkSums(t, active, 10, 2, 20)
		active.point(t, ratio, "1", 1, time.Time{}, start.Add(10*time.Minute), map[string]any{"trunk_fqdn": edge})
	})
	at(15, common.AreaMuted, common.PollEmpty, common.PollEmpty)
	empty := at(16, common.AreaResumed)
	if _, present := empty.metrics[ratio]; present || len(empty.logs) != 0 {
		t.Errorf("empty muted replacement left an old ratio or replay: %+v", empty)
	}
}

func TestPreparedPhoneReportsAcceptReadyResumeCohort(t *testing.T) {
	const trunk, sibling = "edge.example.test", "other.example.test"
	const ratioName = "teams.direct_routing.network_effectiveness_ratio"
	start := time.Date(2026, 1, 12, 14, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                            string
		minute                          int
		gap                             bool
		ordinary, edgeDR                bool
		attempts, effective, success4xx int64
	}{
		{"off-grid", 2, false, true, true, 1, 0, 0},
		{"due complete", 5, false, true, true, 3, 2, 1},
		{"due partial", 5, true, true, true, 1, 0, 0},
		{"due failure", 5, true, false, true, 1, 0, 0},
		{"due failure without an edge denominator", 5, true, false, false, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origin := start.Add(-time.Hour)
			through := origin
			var batch callfacts.Batch
			gap := false
			bridge := common.NewPrepared(func(_ context.Context, tick *common.Tick) (*callfacts.Batch, error) {
				out := batch
				from := through
				if gap {
					from = through.Add(time.Minute)
				}
				out.Source = callfacts.SourceBatch{Origin: origin, From: from, Through: tick.Now}
				through = tick.Now
				return &out, nil
			})
			_, project := NewReportFamily()
			emit := bridge.Project(project)
			run := func(at time.Time, mode common.AreaMode) (*reportCapture, []common.CompletedPoll) {
				t.Helper()
				capture := newReportCapture(t)
				var emitter common.Emitter = &reportRuntimeCapture{capture}
				if mode == common.AreaMuted {
					emitter = mutedReportEmitter{}
				}
				tick := &common.Tick{Now: at, AreaMode: mode, Emitter: emitter, Polls: &common.PollBatch{}}
				if err := bridge.Prepare(t.Context(), tick); err != nil {
					t.Fatal(err)
				}
				if err := emit(t.Context(), tick); err != nil {
					t.Fatal(err)
				}
				return capture, tick.Polls.Completed()
			}
			direct := func(id, trunk string, at time.Time, success bool, sip int) *callfacts.Call {
				return &callfacts.Call{Start: at, End: at.Add(3 * time.Second), Phone: &callfacts.PhoneCall{
					Route: callfacts.DirectRouting, TrunkFQDN: trunk, ReportID: id, RoutingCorrelationID: id + "-correlation",
					RoutingResult: &callfacts.RoutingResult{Successful: success, SIPCode: sip},
				}}
			}
			old := start.Add(-20 * time.Minute)
			batch.Calls = []*callfacts.Call{
				direct("muted-trunk", trunk, old, true, 200),
				direct("muted-sibling", sibling, old, true, 200),
			}
			queued := start.Add(-12 * time.Minute)
			if tc.ordinary {
				batch.Calls = append(batch.Calls,
					direct("normal-success", trunk, queued, true, 487),
					direct("normal-busy", trunk, queued, false, 486),
					direct("normal-sibling", sibling, queued, true, 200),
				)
			}
			run(start, common.AreaMuted)

			now := start.Add(time.Duration(tc.minute) * time.Minute)
			source := now.Add(-90 * time.Second) // completion exactly at T is ready
			if tc.minute == 2 {
				now = now.Add(17 * time.Second)
				source = start.Add(20 * time.Second) // start and end after G, before actual dispatch T
			}
			usage := &callfacts.Call{ID: "fresh-call", Start: source, End: source.Add(90 * time.Second), Phone: &callfacts.PhoneCall{
				Route: callfacts.CallingPlan, Inbound: true, ReportID: "fresh-usage",
			}}
			batch = callfacts.Batch{Edge: &callfacts.Cohort{Calls: []*callfacts.Call{usage}}}
			if tc.edgeDR {
				batch.Edge.Calls = append(batch.Edge.Calls, direct("fresh-attempt", " EDGE.example.test. ", source, false, 503))
			}
			if tc.minute == 2 {
				// The same source intervals on ordinary input still wait for G-15m.
				ordinaryUsage := *usage
				ordinaryPhone := *usage.Phone
				ordinaryUsage.ID, ordinaryPhone.ReportID = "ordinary-call", "ordinary-usage"
				ordinaryUsage.Phone = &ordinaryPhone
				batch.Calls = []*callfacts.Call{&ordinaryUsage, direct("ordinary-attempt", trunk, source, false, 503)}

				unfinished := direct("unfinished", trunk, source, true, 200)
				unfinished.End = now.Add(time.Nanosecond)
				missingStart := direct("missing-start", trunk, source, true, 200)
				missingStart.Start = time.Time{}
				missingEnd := direct("missing-end", trunk, source, false, 503)
				missingEnd.End = time.Time{}
				inverted := direct("inverted", trunk, source, true, 200)
				inverted.End = source.Add(-time.Second)
				zeroLength := direct("zero-length", trunk, source, false, 503)
				zeroLength.End = source
				invalidRoute := direct("invalid-route", trunk, source, true, 200)
				invalidRoute.Phone.Route = callfacts.PhoneRoute("invalid")
				missingResult := direct("missing-result", trunk, source, true, 200)
				missingResult.Phone.RoutingResult = nil
				batch.Edge.Calls = append(batch.Edge.Calls, unfinished, missingStart, missingEnd, inverted, zeroLength, invalidRoute, missingResult,
					direct("", trunk, source, true, 200),
					direct("future", trunk, now.Add(time.Second), false, 503),
					direct("too-old", trunk, now.Add(-166*time.Hour), true, 200),
				)
			}
			gap = tc.gap
			capture, polls := run(now, common.AreaResumed)
			gap = false
			if tc.minute == 2 {
				if len(polls) != 0 {
					t.Fatalf("edge minted ordinary poll completions: %+v", polls)
				}
			} else {
				drResult := common.PollSuccess
				if tc.gap {
					drResult = common.PollFailure
					if tc.ordinary {
						drResult = common.PollPartial
					}
				}
				assertEdgeTestPolls(t, now, polls, tc.gap, common.PollEmpty, drResult)
			}
			var gotRows []string
			summaries := map[string][3]int64{}
			for _, log := range capture.logs {
				switch log.EventName {
				case "teams.pstn_call":
					if !log.Time.Equal(source) || log.Attrs["call_id"] != "fresh-call" || log.Attrs["id"] != "fresh-usage" ||
						log.Attrs["duration_seconds"] != float64(90) || log.Attrs["end_time"] != usage.End.Format(time.RFC3339Nano) {
						t.Fatalf("fresh usage lost source time, duration or join: %+v", log)
					}
					gotRows = append(gotRows, "fresh-usage")
				case "teams.direct_routing_call":
					id, _ := log.Attrs["id"].(string)
					wantTime := queued
					if id == "fresh-attempt" {
						wantTime = source
						assertAbsent(t, log.Attrs, "call_id", "start_time", "end_time")
						if log.Attrs["failure_time"] != source.Add(3*time.Second).Format(time.RFC3339Nano) ||
							log.Attrs["invite_time"] != source.Format(time.RFC3339Nano) || log.Attrs["duration_seconds"] != float64(0) ||
							log.Attrs["successful_call"] != false || log.Attrs["final_sip_code"] != float64(503) {
							t.Fatalf("failed setup lost source facts: %+v", log)
						}
					}
					if !log.Time.Equal(wantTime) || log.Attrs["correlation_id"] != id+"-correlation" {
						t.Fatalf("Direct Routing attempt lost time or join: %+v", log)
					}
					gotRows = append(gotRows, id)
				case "teams.direct_routing_poll":
					key, _ := log.Attrs["trunk_fqdn"].(string)
					if _, exists := summaries[key]; exists || !log.Time.Equal(now) ||
						log.Body != fmt.Sprintf("Teams Direct Routing poll effectiveness (%x)", sha256.Sum256([]byte(key))) {
						t.Fatalf("duplicate or mis-timed/mis-keyed summary: %+v", log)
					}
					a, aOK := log.Attrs["poll_attempts"].(int64)
					e, eOK := log.Attrs["effective_attempts"].(int64)
					s, sOK := log.Attrs["source_success_sip_4xx"].(int64)
					if !aOK || !eOK || !sOK {
						t.Fatalf("summary did not carry all integer counts: %+v", log)
					}
					summaries[key] = [3]int64{a, e, s}
				default:
					t.Fatalf("unexpected log: %+v", log)
				}
			}
			normalDue := tc.ordinary && tc.minute == 5
			wantRows := []string{"fresh-usage"}
			if tc.edgeDR {
				wantRows = append(wantRows, "fresh-attempt")
			}
			wantSummaries := map[string][3]int64{}
			wantRatios := map[string]float64{}
			if tc.edgeDR {
				wantSummaries[trunk] = [3]int64{tc.attempts, tc.effective, tc.success4xx}
				wantRatios[trunk] = float64(tc.effective) / float64(tc.attempts)
			}
			if normalDue {
				wantRows = append(wantRows, "normal-success", "normal-busy", "normal-sibling")
				wantSummaries[sibling] = [3]int64{1, 1, 0}
			}
			if normalDue || tc.minute == 2 {
				wantRatios[sibling] = 1
			}
			slices.Sort(gotRows)
			slices.Sort(wantRows)
			if !slices.Equal(gotRows, wantRows) || !maps.Equal(summaries, wantSummaries) {
				t.Fatalf("resume rows and counts: got %v and %v, want %v and %v", gotRows, summaries, wantRows, wantSummaries)
			}
			assertEdgeTestRatios(t, capture, now, wantRatios)
			capture.point(t, "teams.pstn.calls", "{call}", 1, start, now, map[string]any{"call_type": "user_in", "connectivity_type": "calling_plan"})
			capture.point(t, "teams.pstn.minutes", "min", 1.5, start, now, nil)
			wantCalls := map[[3]string]float64{}
			if tc.edgeDR {
				wantCalls[[3]string{trunk, "failed", "5xx"}] = 1
			}
			if normalDue {
				wantCalls[[3]string{trunk, "answered", "4xx"}] = 1
				wantCalls[[3]string{trunk, "busy", "4xx"}] = 1
				wantCalls[[3]string{sibling, "answered", "2xx"}] = 1
			}
			checkSums := func(c *reportCapture, at time.Time) {
				t.Helper()
				got := c.metrics["teams.direct_routing.calls"].Numbers
				if len(got) != len(wantCalls) {
					t.Fatalf("routing sums: %+v; want %v", got, wantCalls)
				}
				for i, p := range got {
					key := [3]string{p.Attrs["trunk_fqdn"].(string), p.Attrs["outcome"].(string), p.Attrs["sip_class"].(string)}
					one := newReportCapture(t)
					m := c.metrics["teams.direct_routing.calls"]
					m.Numbers = got[i : i+1]
					one.metrics[m.Name] = m
					one.point(t, m.Name, "{call}", wantCalls[key], start, at, map[string]any{"trunk_fqdn": key[0], "outcome": key[1], "sip_class": key[2]})
				}
			}
			checkSums(capture, now)

			// A repeated callback and normal ticks must not accept the cohort again.
			// Leave only the Edge in the offered batch; ordinary input arrived once.
			batch.Calls = nil
			for _, tick := range []struct {
				at   time.Time
				mode common.AreaMode
			}{{now, common.AreaResumed}, {now.Add(time.Minute), common.AreaNormal}} {
				current, completed := run(tick.at, tick.mode)
				if len(current.logs) != 0 || len(completed) != 0 {
					t.Fatalf("re-export accepted rows or moved the poll grid: %+v %+v", current.logs, completed)
				}
				assertEdgeTestRatios(t, current, tick.at, wantRatios)
				checkSums(current, tick.at)
				current.point(t, "teams.pstn.minutes", "min", 1.5, start, tick.at, nil)
			}
			batch = callfacts.Batch{}
			nextAt := now.Truncate(5 * time.Minute).Add(5 * time.Minute)
			next, completed := run(nextAt, common.AreaNormal)
			nextResult := common.PollEmpty
			nextRatios := map[string]float64{}
			if tc.minute == 2 {
				nextResult = common.PollSuccess
				nextRatios[sibling], nextRatios[trunk] = 1, 1
			}
			if tc.gap {
				nextResult = common.PollFailure
			}
			assertEdgeTestPolls(t, nextAt, completed, tc.gap, common.PollEmpty, nextResult)
			assertEdgeTestRatios(t, next, nextAt, nextRatios)
			if tc.minute == 2 {
				var ids []string
				for _, row := range next.logs {
					if row.EventName == "teams.direct_routing_call" {
						ids = append(ids, row.Attrs["id"].(string))
					}
				}
				if !slices.Equal(ids, []string{"normal-success", "normal-busy", "normal-sibling"}) || len(next.logs) != 5 {
					t.Fatalf("off-grid edge changed next scan's rows: %+v", next.logs)
				}
				wantCalls[[3]string{trunk, "answered", "4xx"}] = 1
				wantCalls[[3]string{trunk, "busy", "4xx"}] = 1
				wantCalls[[3]string{sibling, "answered", "2xx"}] = 1
				for _, minute := range []int{10, 15} {
					at := start.Add(time.Duration(minute) * time.Minute)
					r, p := run(at, common.AreaNormal)
					assertEdgeTestPolls(t, at, p, false, common.PollEmpty, common.PollEmpty)
					assertEdgeTestRatios(t, r, at, nil)
					if len(r.logs) != 0 {
						t.Fatalf("ordinary input escaped its cutoff at %s: %+v", at, r.logs)
					}
					r.point(t, "teams.pstn.minutes", "min", 1.5, start, at, nil)
					checkSums(r, at)
				}
				due := start.Add(20 * time.Minute)
				r, p := run(due, common.AreaNormal)
				assertEdgeTestPolls(t, due, p, false, common.PollSuccess, common.PollSuccess)
				if len(r.logs) != 3 || r.logs[0].EventName != "teams.pstn_call" || !r.logs[0].Time.Equal(source) ||
					r.logs[0].Attrs["id"] != "ordinary-usage" || r.logs[0].Attrs["call_id"] != "ordinary-call" ||
					r.logs[1].EventName != "teams.direct_routing_call" || !r.logs[1].Time.Equal(source) ||
					r.logs[1].Attrs["id"] != "ordinary-attempt" || r.logs[1].Attrs["correlation_id"] != "ordinary-attempt-correlation" ||
					r.logs[2].EventName != "teams.direct_routing_poll" || !r.logs[2].Time.Equal(due) ||
					r.logs[2].Attrs["poll_attempts"] != int64(1) || r.logs[2].Attrs["effective_attempts"] != int64(0) ||
					r.logs[2].Attrs["source_success_sip_4xx"] != int64(0) {
					t.Fatalf("ordinary cutoff did not release the original rows and only their summary: %+v", r.logs)
				}
				assertEdgeTestRatios(t, r, due, map[string]float64{trunk: 0})
				wantCalls[[3]string{trunk, "failed", "5xx"}]++
				r.point(t, "teams.pstn.calls", "{call}", 2, start, due, map[string]any{"call_type": "user_in", "connectivity_type": "calling_plan"})
				r.point(t, "teams.pstn.minutes", "min", 3, start, due, nil)
				checkSums(r, due)

				batch.Edge = &callfacts.Cohort{}
				emptyAt := due.Add(time.Minute)
				empty, polls := run(emptyAt, common.AreaResumed)
				if len(empty.logs) != 0 || len(polls) != 0 {
					t.Fatalf("empty edge emitted logs or completed polls: %+v %+v", empty.logs, polls)
				}
				assertEdgeTestRatios(t, empty, emptyAt, map[string]float64{trunk: 0})
				empty.point(t, "teams.pstn.minutes", "min", 3, start, emptyAt, nil)
				checkSums(empty, emptyAt)
			} else if len(next.logs) != 0 {
				t.Fatalf("next poll replayed rows: %+v", next.logs)
			}
		})
	}
}

func assertEdgeTestRatios(t *testing.T, r *reportCapture, at time.Time, want map[string]float64) {
	t.Helper()
	const name = "teams.direct_routing.network_effectiveness_ratio"
	m, present := r.metrics[name]
	if present != (len(want) > 0) || len(m.Numbers) != len(want) {
		t.Fatalf("effectiveness at %s: got %+v, want %v", at, m, want)
	}
	seen := map[string]bool{}
	for i, p := range m.Numbers {
		key, _ := p.Attrs["trunk_fqdn"].(string)
		value, ok := want[key]
		if !ok || seen[key] {
			t.Fatalf("unexpected or duplicate effectiveness point: %+v", p)
		}
		seen[key] = true
		one := newReportCapture(t)
		point := m
		point.Numbers = m.Numbers[i : i+1]
		one.metrics[name] = point
		one.point(t, name, "1", value, time.Time{}, at, map[string]any{"trunk_fqdn": key})
	}
}

func assertEdgeTestPolls(t *testing.T, at time.Time, polls []common.CompletedPoll, gap bool, usageResult, directResult common.PollResult) {
	t.Helper()
	if len(polls) != 2 {
		t.Fatalf("expected exactly two normal completions at %s, got %+v", at, polls)
	}
	cursor, cause := at.Truncate(5*time.Minute).Add(-15*time.Minute), ""
	if gap {
		usageResult, cursor, cause = common.PollFailure, time.Time{}, "accounting_mismatch"
	}
	for i, poll := range polls {
		if poll.Collector != []string{pstnCollector, directRoutingCollector}[i] || poll.Result != []common.PollResult{usageResult, directResult}[i] ||
			!poll.Finished.Equal(at) || poll.Watermark == nil || !poll.Watermark.Equal(cursor) || poll.Cause != cause {
			t.Fatalf("completion at %s did not reflect ordinary source only: %+v", at, poll)
		}
	}
}

// The exporter supplies the discard port on muted dispatches. This test drives
// the producer callback with the same mode and port contract.
type mutedReportEmitter struct{ common.Emitter }

func (mutedReportEmitter) CollectorInterval(common.Collector)   {}
func (mutedReportEmitter) Log(common.Transport, otlp.LogRecord) {}
func (mutedReportEmitter) Metric(otlp.Metric)                   {}

type reportRuntimeCapture struct{ *reportCapture }

func (*reportRuntimeCapture) CollectorInterval(common.Collector) {}
