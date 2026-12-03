// SPDX-License-Identifier: AGPL-3.0-only

package teamspstn

import (
	"context"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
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

type reportRuntimeCapture struct{ *reportCapture }

func (*reportRuntimeCapture) CollectorInterval(common.Collector) {}
