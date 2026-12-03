// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/operationalerr"
	"github.com/rknightion/synthkit/internal/pushstatus"
)

func TestScheduledLogOutOfOrderWholeWrites(t *testing.T) {
	const allowance = 5 * time.Second
	start := time.Unix(1000, 0)
	s := &scheduledLogs{}
	s.arm(func() time.Time { return start })
	next := start.Add(time.Hour)
	tick := &logTick{state: s, key: "policy", next: func() time.Time { return next }}
	want := func(now time.Time, state pushstatus.LaneState) {
		t.Helper()
		if got, code := s.readiness(now, allowance); got != state {
			t.Errorf("state at %v = %s (%s), want %s", now.Sub(start), got, code, state)
		}
	}
	tick.receipt("policy")(nil)
	next = next.Add(time.Hour)
	older := tick.receipt("policy")
	next = next.Add(time.Hour)
	tick.receipt("policy")(nil)
	want(start.Add(2*time.Hour), pushstatus.LaneStaleSuccess) // older whole write is still pending
	next = next.Add(time.Hour)
	tick.receipt("policy")(operationalerr.New(operationalerr.CodeRejected))
	older(nil)
	want(start.Add(3*time.Hour), pushstatus.LaneError) // older success cannot clear a newer failure
	next = next.Add(time.Hour)
	tick.receipt("policy")(nil)
	want(start.Add(4*time.Hour), pushstatus.LaneSuccess)
}
