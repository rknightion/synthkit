// SPDX-License-Identifier: AGPL-3.0-only

package teamspstn

import "time"

// Graph2otel's phonewindow defaults, not measured delivery times.
const (
	pollInterval  = 5 * time.Minute
	safetyLag     = 15 * time.Minute
	reportOverlap = 24 * time.Hour
	reportHorizon = 165 * time.Hour
)

type windowRow interface {
	SourceTime() time.Time
	ReadyAt() time.Time
}

type reportWindow[T windowRow] struct {
	pending   []T
	scannedTo time.Time
}

type reportScan struct{ from, to time.Time }

// Consume each eligible row once. The scan cursor schedules attempts even when
// the source has gaps; only a complete scan can publish a watermark.
func (w *reportWindow[T]) collect(now time.Time) ([]T, reportScan) {
	poll := now.UTC().Truncate(pollInterval)
	to := poll.Add(-safetyLag)
	if !to.After(w.scannedTo) {
		return nil, reportScan{}
	}
	cursor := w.scannedTo
	if cursor.IsZero() {
		cursor = to
	}
	from := cursor.Add(-reportOverlap)
	if oldest := now.Add(-reportHorizon); oldest.After(from) {
		from = oldest
	}
	w.scannedTo = to

	var rows []T
	waiting := w.pending[:0]
	for _, row := range w.pending {
		event := row.SourceTime()
		if event.IsZero() || event.Before(from) {
			continue
		}
		if event.After(to) || row.ReadyAt().After(poll) {
			waiting = append(waiting, row)
		} else {
			rows = append(rows, row)
		}
	}
	clear(w.pending[len(waiting):])
	w.pending = waiting
	return rows, reportScan{from, to}
}
