// SPDX-License-Identifier: AGPL-3.0-only

package exchangetrace

import (
	"math"
	"time"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
)

// EpisodeObservation is a source report about a known recipient of an explicit
// mail episode. Received is the source RFC3339 string; Status is the raw source
// value. A nil or invalid Size means the size was not observed.
type EpisodeObservation struct {
	Episode               messagefacts.Episode
	Recipient             messagefacts.Member
	Received              string
	Status                string
	Size                  *float64
	FromIP, ToIP, Subject string
}

// EpisodeSource supplies already associated trace observations for a single
// tenant and due window (from, to]. It is an offline, in-process input, not a
// lookup or a mail client. The caller owns all episodes and their timing.
type EpisodeSource func(tenantID string, from, to time.Time) []EpisodeObservation

const traceOverlap = 30 * time.Minute // pinned source's trace-ID retention horizon

func (m *model) projectEpisodes(tenantID string, from, to time.Time, accept func(traceRow)) {
	for _, obs := range m.source(tenantID, from, to) {
		row, ok := obs.project(tenantID, from, to)
		if !ok {
			continue
		}
		if _, duplicate := m.seen[row.traceID]; duplicate {
			continue
		}
		m.seen[row.traceID] = row.received
		accept(row)
	}
	floor := to.Add(-traceOverlap)
	for id, received := range m.seen {
		if received.Before(floor) {
			delete(m.seen, id)
		}
	}
}

func (obs EpisodeObservation) project(tenantID string, from, to time.Time) (traceRow, bool) {
	// An explicit recipient must belong both to the active tenant and the
	// episode. No sender address, subject or timestamp is a join key.
	if obs.Recipient.TenantID != tenantID {
		return traceRow{}, false
	}
	delivery, ok := obs.Episode.Delivery(obs.Recipient)
	if !ok {
		return traceRow{}, false
	}
	received, err := time.Parse(time.RFC3339, obs.Received)
	if err != nil || received.IsZero() || !received.After(from) || received.After(to) {
		return traceRow{}, false
	}
	row := traceRow{
		traceID:     string(delivery.TraceID),
		messageID:   string(obs.Episode.InternetID()),
		sender:      obs.Episode.Sender().Address,
		recipient:   delivery.Recipient.Address,
		status:      obs.Status,
		received:    received.UTC(),
		receivedRaw: obs.Received,
		fromIP:      obs.FromIP, toIP: obs.ToIP, subject: obs.Subject,
	}
	if obs.Size != nil {
		size := *obs.Size
		if size >= 0 && !math.IsInf(size, 0) {
			row.size, row.hasSize = size, true
		}
	}
	return row, true
}
