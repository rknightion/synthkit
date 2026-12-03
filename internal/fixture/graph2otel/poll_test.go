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
