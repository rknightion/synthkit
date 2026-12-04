// SPDX-License-Identifier: AGPL-3.0-only

package teamspstn

import (
	"context"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
)

const (
	pstnCollector          = "teams.pstn_calls"
	directRoutingCollector = "teams.direct_routing_calls"
)

// NewReportFamily provides the two report collectors for an enabled tenant.
// Bind the callback to the tenant's existing prepared call batch before use.
// Config.Build remains the passive registration stub.
func NewReportFamily() (common.Family, func(context.Context, *common.Tick, *callfacts.Batch) error) {
	collectors := []common.Collector{
		{Name: pstnCollector, Transport: common.TransportGraph, Interval: pollInterval},
		{Name: directRoutingCollector, Transport: common.TransportGraph, Interval: pollInterval},
	}
	r := reportRuntime{collectors: collectors}
	return common.Family{Collectors: collectors, Signals: []core.SignalClass{core.OTLPLogs, core.OTLPMetrics}}, r.project
}

type reportRuntime struct {
	collectors []common.Collector
	projection *Projection
	pstn       reportWindow[PSTNRecord]
	direct     reportWindow[DirectRoutingRecord]
	input      reportInput
	lastTick   time.Time
}

func (r *reportRuntime) project(ctx context.Context, tick *common.Tick, batch *callfacts.Batch) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.projection == nil {
		r.projection = NewProjection(tick.Now)
	}
	var fresh ReportRows
	if tick.Now.After(r.lastTick) {
		r.lastTick = tick.Now
		if tick.AreaMode == common.AreaResumed && batch.Edge != nil {
			fresh = selectReadyEdgeReports(tick.Now, batch.Edge)
		}
	}
	for _, collector := range r.collectors {
		tick.Emitter.CollectorInterval(collector)
	}
	r.input.receive(batch.Source)
	rows := SelectReports(batch)
	r.pstn.pending = append(r.pstn.pending, rows.PSTN...)
	r.direct.pending = append(r.direct.pending, rows.DirectRouting...)
	count := tick.AreaMode != common.AreaMuted
	if accepted, scan := r.pstn.collect(tick.Now); !scan.to.IsZero() {
		r.projection.acceptPSTN(accepted, tick.Emitter, count)
		r.input.observe(tick, pstnCollector, scan, len(accepted))
	}
	var summaries, completePoll map[string]effectiveness
	if accepted, scan := r.direct.collect(tick.Now); !scan.to.IsZero() {
		summaries = r.projection.refreshDirectRouting(accepted, tick.Emitter, count)
		if r.input.observe(tick, directRoutingCollector, scan, len(accepted)) {
			completePoll = summaries
		}
	}
	r.projection.acceptPSTN(fresh.PSTN, tick.Emitter, true)
	if len(fresh.DirectRouting) != 0 {
		r.projection.acceptEdgeRouting(fresh.DirectRouting, completePoll, tick.Emitter)
		summaries = withEdge(summaries, r.projection.edge)
	}
	summarizeDirectRouting(tick.Now, summaries, tick.Emitter)
	// Standing snapshots can be exported between observations, never replayed as
	// fresh summaries. The muted tick's emitter discards output.
	r.projection.Export(tick.Now, tick.Emitter)
	return nil
}

func selectReadyEdgeReports(now time.Time, edge *callfacts.Cohort) ReportRows {
	rows := SelectReports(&callfacts.Batch{Calls: edge.Calls})
	poll := now.UTC().Truncate(pollInterval)
	oldest, cutoff := now.Add(-reportHorizon), poll.Add(-safetyLag)
	// The cohort is already publishable. Keep the report age and time guards,
	// but never enqueue or defer its rows to another window.
	unready := func(row windowRow) bool {
		return row.SourceTime().Before(oldest) || row.SourceTime().After(cutoff) || row.ReadyAt().After(poll)
	}
	rows.PSTN = slices.DeleteFunc(rows.PSTN, func(row PSTNRecord) bool { return unready(row) })
	rows.DirectRouting = slices.DeleteFunc(rows.DirectRouting, func(row DirectRoutingRecord) bool { return unready(row) })
	return rows
}

type reportInput struct{ through, gapThrough time.Time }

func (i *reportInput) receive(source callfacts.SourceBatch) {
	if source.Through.IsZero() {
		return
	}
	if i.through.IsZero() {
		i.through = source.Origin
	}
	if source.From.After(i.through) {
		// A bounded catch-up or an undelivered prepared batch broke the input
		// range. Only the latest missing boundary is needed for recovery.
		i.gapThrough = source.From
	}
	i.through = source.Through
}

func (i reportInput) observe(tick *common.Tick, collector string, scan reportScan, accepted int) bool {
	cursor := scan.to
	poll := common.CompletedPoll{
		Collector: collector, Finished: tick.Now, Result: common.PollEmpty, Watermark: &cursor,
	}
	if accepted > 0 {
		poll.Result = common.PollSuccess
	}
	// Finish a new segment only once the entire inclusive scan window is
	// past the missing input. Advancing the attempt clock is not backfill.
	complete := !i.through.Before(scan.to) && (i.gapThrough.IsZero() || scan.from.After(i.gapThrough))
	if !complete {
		cursor = time.Time{}
		poll.Result, poll.Cause = common.PollFailure, "accounting_mismatch"
		if accepted > 0 {
			poll.Result = common.PollPartial
		}
	}
	// This is a local source observation, not a durable checkpoint or sink ack.
	tick.RecordCompletedPoll(poll)
	return complete
}
