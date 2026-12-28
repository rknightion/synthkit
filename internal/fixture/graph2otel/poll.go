// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"context"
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
	polls   []CompletedPoll
	current *sourceRead
	reads   map[string]*sourceRead
	source  *Handoff
	gauges  map[string]*Handoff
}

// Logical input is observable even for a tenant without a process writer.
// Device batches can interleave observations from multiple source tables.
type sourceRead struct {
	populated bool
	newest    time.Time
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

// CompleteSource reports a finished source read using the logical rows counted
// by Rows, including interleaved reads of several sources. Call only on a due,
// completed poll, never for a cached export or a switch-on sample.
func (t *Tick) CompleteSource(ctx context.Context, name string, watermark *time.Time) {
	if t.Polls == nil || ctx.Err() != nil {
		return
	}
	read := t.Polls.reads[name]
	if read == nil {
		return
	}
	result := PollEmpty
	if read.populated {
		result = PollSuccess
	}
	// As for sign-ins, model one second per logical source read, even if empty.
	t.RecordCompletedPoll(CompletedPoll{Collector: name, Finished: t.Now, Duration: time.Second, Result: result, Watermark: watermark})
}

// EventRow counts one row and tracks the newest event of the current Graph window.
func (t *Tick) EventRow(at time.Time) {
	t.Rows(1)
	if b := t.Polls; b != nil && b.current != nil && at.After(b.current.newest) {
		b.current.newest = at
	}
}

// CompleteGraphWindow closes a Graph log scan. The pinned
// logpipeline.Poll applies DefaultSafetyLag after the scheduler's lag.
func (t *Tick) CompleteGraphWindow(ctx context.Context, name string, end time.Time) {
	if t.Polls == nil {
		return
	}
	if read := t.Polls.reads[name]; read != nil && !read.newest.IsZero() {
		end = read.newest
	}
	cursor := end.Add(-15 * time.Minute)
	t.CompleteSource(ctx, name, &cursor)
}
