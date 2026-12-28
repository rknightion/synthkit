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
// report via Tick.RecordCompletedPoll, and only the after-poll phase reads it.
type PollBatch struct {
	polls  []CompletedPoll
	source *Handoff
	gauges map[string]*Handoff
}

// RecordCompletedPoll reports an actual completion if health is opted in.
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

// ExporterProcess models one exporter per declaration. CanonicalConfig, when
// provided by the composition root, is the credential-free typed declaration
// in canonical JSON. Families must not modify these bytes.
type ExporterProcess struct {
	Started          time.Time
	CanonicalConfig  []byte
	PublishBuildInfo bool
}
