// SPDX-License-Identifier: AGPL-3.0-only

package defenderoffice

import (
	"fmt"
	"slices"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type mailbox struct {
	held []EpisodeObservation
}

func (m *mailbox) emit(t *common.Tick, from, to time.Time, rows []EpisodeObservation) error {
	seen := make(map[messagefacts.NetworkMessageID]bool)
	var attachments, urls, post bool
	for _, row := range rows {
		e := row.Episode
		id := e.NetworkID()
		if !row.Received.After(from) || row.Received.After(to) || !e.MatchesNetwork(t.World.TenantID, id) || seen[id] {
			continue
		}
		action, location := "Delivered", "Inbox/folder"
		switch row.Status {
		case "Quarantined":
			if e.Sender().UserID != "" {
				continue
			}
			action, location = "Blocked", "Quarantine"
			m.held = append(m.held, row)
		case "Delivered":
		default:
			continue // No observed mailbox action for a failed trace.
		}
		seen[id] = true
		emit := func(event string, at time.Time, attrs map[string]any) {
			attrs["network_message_id"] = string(id)
			attrs["report_id"] = ledger.NewEventGUID()
			r := otlp.LogRecord{Time: at, EventName: event, Severity: otlp.SeverityInfo, Attrs: attrs}
			r.Body = mailBody(r)
			switch event {
			case emailURLEvent:
				r.Body = fmt.Sprintf("URL %s in message %s", attrs["url"], id)
			case postDeliveryEvent:
				r.Body = "Reprocessed (Redelivery) for : Success"
			}
			t.Source(event)
			t.Rows(1)
			t.Emitter.Log(common.TransportBlob, r)
		}
		// Use the source's uniform subsecond placement to sample a short
		// office note with a link (one in three), a file (one in five), or
		// occasional inbox reprocessing (one in a hundred). Only reports have new IDs.
		sample := row.Received.Nanosecond()
		_, domain, _ := strings.Cut(e.Sender().Address, "@")
		attrs := map[string]any{"sender_from_domain": domain, "internet_message_id": string(e.InternetID()), "sender_from_address": e.Sender().Address,
			"delivery_action": action, "delivery_location": location, "attachment_count": 0.0, "url_count": 0.0}
		if sample%5 == 0 {
			attrs["attachment_count"] = 1.0
		}
		if sample%3 == 0 {
			attrs["url_count"] = 1.0
		}
		emit(emailEvent, row.Received, attrs)
		if sample%5 == 0 {
			emit(attachmentEvent, row.Received, map[string]any{"sender_from_address": e.Sender().Address})
			attachments = true
		}
		if sample%3 == 0 {
			emit(emailURLEvent, row.Received, map[string]any{"url": "https://example.org/reference", "url_domain": "example.org", "url_chain_position": 0.0, "url_location": "Body"})
			urls = true
		}
		if at := row.Received.Add(time.Minute); row.Status == "Delivered" && sample%100 == 0 && !at.After(to) {
			emit(postDeliveryEvent, at, map[string]any{"internet_message_id": string(e.InternetID()), "action": "Reprocessed", "action_trigger": "SpecialAction", "action_type": "Redelivery", "sender_from_address": e.Sender().Address, "action_result": "Success", "delivery_location": "Inbox"})
			post = true
		}
	}
	// Model a daily review of the held queue. Re-observations retain the
	// original received time, even across quiet overnight windows.
	m.held = slices.DeleteFunc(m.held, func(row EpisodeObservation) bool { return !row.Received.After(to.Add(-24 * time.Hour)) })
	stock := make([]MailObservation, 0, len(m.held))
	for i := range m.held {
		row := &m.held[i]
		stock = append(stock, MailObservation{
			Episode: &row.Episode, InternetIDPresent: true, QuarantineIdentity: string(row.Episode.NetworkID()) + "\\held",
			Record: otlp.LogRecord{EventName: quarantineEvent, Time: t.Now, Severity: otlp.SeverityInfo, Attrs: map[string]any{
				"recipient_count": 1.0, "received_time": row.Received.UTC().Format(time.RFC3339Nano), "direction": "Inbound", "entity_type": "Email", "quarantine_type": "Spam"}},
		})
	}
	t.Source(quarantineEvent)
	t.Rows(len(stock))
	if err := emitSuppliedMail(t, to, stock); err != nil {
		return err
	}
	complete(t, emailEvent, len(seen) > 0)
	complete(t, attachmentEvent, attachments)
	complete(t, emailURLEvent, urls)
	complete(t, postDeliveryEvent, post)
	complete(t, quarantineEvent, len(stock) > 0)
	return nil
}
