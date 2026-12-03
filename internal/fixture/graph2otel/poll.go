// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"slices"
	"time"
)

// PollResult is the reconciled result of a completed collector run.
type PollResult string

const (
	PollEmpty   PollResult = "empty"
	PollSuccess PollResult = "success"
	PollPartial PollResult = "partial"
	PollFailure PollResult = "failure"
)

// CompletedPoll is an observation from the owning synthetic poller. An empty
// export, a cancelled run or a repeated observable gauge is not a completion.
// A nil Watermark leaves the time cursor alone; a pointer to a zero time clears
// it. Snapshot and blob-offset pollers never supply a window watermark.
// Err classifies the run at the source, not an OTLP delivery error.
type CompletedPoll struct {
	Collector string
	Finished  time.Time
	Duration  time.Duration
	Result    PollResult
	Cause     string
	Err       error
	Panicked  bool
	Watermark *time.Time
}

// PollBatch is the current tick's observations, in producer order. Families
// report via Tick.RecordCompletedPoll; consumers validate and account for facts.
type PollBatch struct {
	polls []CompletedPoll
}

// RecordCompletedPoll reports an actual completion if the tick has a batch.
func (t *Tick) RecordCompletedPoll(poll CompletedPoll) {
	if t.Polls == nil {
		return
	}
	if poll.Watermark != nil {
		cursor := *poll.Watermark
		poll.Watermark = &cursor
	}
	t.Polls.polls = append(t.Polls.polls, poll)
}

// Completed returns the observed polls. The returned facts are read-only.
func (b *PollBatch) Completed() []CompletedPoll {
	if b == nil {
		return nil
	}
	return slices.Clone(b.polls)
}
