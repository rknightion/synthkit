// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"context"
	"testing"
	"time"
)

func TestCompletedPollFacts(t *testing.T) {
	finished := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	cursor := finished.Add(-time.Minute)
	wantCursor := cursor
	empty := CompletedPoll{Collector: "window", Finished: finished, Duration: time.Second, Result: PollEmpty, Watermark: &cursor}
	failure := CompletedPoll{Collector: "snapshot", Finished: finished, Duration: 2 * time.Second, Result: PollFailure, Cause: "timeout", Err: context.DeadlineExceeded}
	registered := []Collector{
		{Name: "window", Transport: TransportGraph, Interval: time.Minute},
		{Name: "snapshot", Transport: TransportGraph, Interval: time.Minute},
	}

	disabled := Tick{Collectors: registered}
	disabled.RecordCompletedPoll(empty)
	if got := disabled.Polls.Completed(); len(got) != 0 {
		t.Fatalf("disabled tick recorded facts: %+v", got)
	}

	tick := Tick{Polls: &PollBatch{}, Collectors: registered}
	if got := tick.Polls.Completed(); len(got) != 0 {
		t.Fatalf("registration created poll facts: %+v", got)
	}
	tick.RecordCompletedPoll(empty)
	cursor = time.Time{}
	tick.RecordCompletedPoll(failure)
	cleared := empty
	cleared.Finished = finished.Add(time.Minute)
	tick.RecordCompletedPoll(cleared) // Explicit zero cursor is different from no cursor.

	got := tick.Polls.Completed()
	if len(got) != 3 {
		t.Fatalf("got %+v, want three explicit facts in producer order", got)
	}
	empty.Watermark = nil
	cleared.Watermark = nil
	first, last := got[0], got[2]
	firstCursor, lastCursor := first.Watermark, last.Watermark
	first.Watermark, last.Watermark = nil, nil
	if first != empty || firstCursor == nil || !firstCursor.Equal(wantCursor) {
		t.Fatalf("first fact: %+v, want empty poll with cursor %s", got[0], wantCursor)
	}
	if got[1] != failure {
		t.Fatalf("second fact: %+v, want failure %+v without a cursor", got[1], failure)
	}
	if last != cleared || lastCursor == nil || !lastCursor.IsZero() {
		t.Fatalf("last fact: %+v, want empty poll with explicit zero cursor", got[2])
	}
	got[0] = CompletedPoll{}
	if again := tick.Polls.Completed(); again[0].Collector != empty.Collector {
		t.Fatalf("replacing a returned fact changed the batch: %+v", again)
	}
	if next := (&PollBatch{}).Completed(); len(next) != 0 {
		t.Fatalf("fresh batch retained prior facts: %+v", next)
	}
}

func TestSourcePollAccounting(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for _, observe := range []bool{false, true} {
		tick := Tick{Now: now, Polls: &PollBatch{}}
		if observe {
			tick.Handoffs = map[string]*Handoff{}
		}
		tick.CompleteSource(t.Context(), "unopened", nil)
		tick.Source("first")
		tick.Rows(2)
		tick.Source("second")
		tick.Rows(0)
		tick.Source("first")
		tick.Rows(1)
		tick.CompleteSource(t.Context(), "first", nil)
		tick.CompleteSource(t.Context(), "second", nil)
		tick.Source("window")
		tick.EventRow(now.Add(-time.Minute))
		tick.EventRow(now.Add(-2 * time.Minute))
		tick.Source("empty")
		tick.CompleteGraphWindow(t.Context(), "window", now)
		tick.CompleteGraphWindow(t.Context(), "empty", now)
		tick.Source("aborted")
		tick.Rows(1)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		tick.CompleteSource(ctx, "aborted", nil)
		tick.Source("resume")
		tick.Rows(1)
		got := tick.Polls.Completed()
		if len(got) != 4 || got[0].Collector != "first" || got[0].Result != PollSuccess || got[0].Watermark != nil || got[1].Collector != "second" || got[1].Result != PollEmpty || got[1].Watermark != nil ||
			got[2].Result != PollSuccess || got[2].Watermark == nil || !got[2].Watermark.Equal(now.Add(-16*time.Minute)) || got[3].Result != PollEmpty || got[3].Watermark == nil || !got[3].Watermark.Equal(now.Add(-15*time.Minute)) {
			t.Fatalf("observer %t: unexpected scheduled completions %+v", observe, got)
		}
		if observe && (tick.Handoffs["first"].Rows != 3 || tick.Handoffs["second"].Rows != 0 || tick.Handoffs["window"].Rows != 2) {
			t.Fatal("health accounting changed logical source volume")
		}
	}
}
