// SPDX-License-Identifier: AGPL-3.0-only

package defenderoffice

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	blobInterval      = 15 * time.Minute
	emailEvent        = "defender.email"
	attachmentEvent   = "defender.email_attachment"
	postDeliveryEvent = "defender.email_post_delivery"
	emailURLEvent     = "defender.email_url"
	quarantineEvent   = "defender.quarantine"
)

// MailObservation is an already-selected synthetic source row. Supply Episode
// only for a known parent relationship. Record contains native metadata without
// content or pivot keys; the projection formats the body. Source presence is independent for the two keys. For
// quarantine, only the optional compound Identity supplies the network key.
type MailObservation struct {
	Record             otlp.LogRecord
	Episode            *messagefacts.Episode
	InternetIDPresent  bool
	NetworkIDPresent   bool
	QuarantineIdentity string
}

// BuildWithMail prepares only the supplied mail projection for an explicit
// caller. Build does not select it. No source or fallback scheduler is installed.
func (c Config) BuildWithMail(source *common.Prepared[[]MailObservation]) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	if source == nil {
		return common.Family{}, errors.New("defender office: shared mail requires a prepared source")
	}
	collectors := mailCollectors()
	var next time.Time
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit: source.Project(func(ctx context.Context, t *common.Tick, rows []MailObservation) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			// Configured intervals are published every tick, due or not.
			for _, collector := range collectors {
				t.Emitter.CollectorInterval(collector)
			}
			minute := t.Now.UTC().Truncate(time.Minute)
			if next.IsZero() {
				next = minute
			}
			if minute.Before(next) {
				return nil
			}
			// The existing startup-relative Office cadence projects just the latest due window.
			end := next.Add(minute.Sub(next) / blobInterval * blobInterval)
			if err := emitSuppliedMail(t, end, rows); err != nil {
				return err
			}
			next = end.Add(blobInterval)
			return nil
		}),
	}, nil
}

func emitSuppliedMail(t *common.Tick, end time.Time, rows []MailObservation) error {
	if len(rows) == 0 {
		return nil
	}
	from := end.Add(-blobInterval)
	projected := make([]otlp.LogRecord, len(rows))
	var held []otlp.NumberPoint
	groups := make(map[[3]string]int)
	for i, row := range rows {
		record, err := projectMail(t, from, end, row)
		if err != nil {
			return fmt.Errorf("defender office: supplied mail row %d: %w", i, err)
		}
		record.Body = mailBody(record)
		if record.EventName == postDeliveryEvent {
			record.Severity = postDeliverySeverity(record)
		}
		projected[i] = record
		if record.EventName == quarantineEvent {
			var group [3]string
			labels := map[string]any{}
			for i, key := range [...]string{"quarantine_type", "direction", "entity_type"} {
				if val, ok := record.Attrs[key].(string); ok && val != "" {
					group[i], labels[key] = val, val
				}
			}
			i, ok := groups[group]
			if !ok {
				i = len(held)
				groups[group] = i
				held = append(held, otlp.NumberPoint{Time: t.Now, Attrs: labels})
			}
			held[i].Value++
		}
	}
	for _, record := range projected {
		transport := common.TransportBlob
		if record.EventName == quarantineEvent {
			transport = common.TransportExchangeOnline
		}
		t.Emitter.Log(transport, record)
	}
	if len(held) != 0 {
		t.Emitter.Metric(otlp.Metric{Name: "defender.quarantine.held_messages.total", Unit: "1", Kind: otlp.MetricGauge, Numbers: held})
	}
	return nil
}

func projectMail(t *common.Tick, from, end time.Time, row MailObservation) (otlp.LogRecord, error) {
	r := row.Record
	quarantine := r.EventName == quarantineEvent
	switch r.EventName {
	case emailEvent, postDeliveryEvent, quarantineEvent:
	case attachmentEvent, emailURLEvent:
		if row.InternetIDPresent {
			return otlp.LogRecord{}, errors.New("Internet message ID is not native to mail children")
		}
	default:
		return otlp.LogRecord{}, errors.New("not a Defender mail event")
	}
	if quarantine {
		if !r.Time.Equal(t.Now) || row.NetworkIDPresent {
			return otlp.LogRecord{}, errors.New("quarantine requires poll time and derives its network key from Identity")
		}
		// The pinned quarantine twin reports held state, not an arrival event.
		// The exporter supplies the observation clock; received_time stays metadata.
		r.Time = time.Time{}
	} else if !r.Time.After(from) || r.Time.After(end) || row.QuarantineIdentity != "" {
		return otlp.LogRecord{}, errors.New("invalid blob window or quarantine identity on a blob row")
	}
	if r.TraceID != "" || r.SpanID != "" || r.Body != "" || r.BodyMap != nil {
		return otlp.LogRecord{}, errors.New("mail rows cannot carry payloads or trace context")
	}
	for key, value := range r.Attrs {
		if !mailMetadata(r.EventName, key, value) {
			return otlp.LogRecord{}, errors.New("attribute outside passive mail metadata")
		}
	}
	r.Attrs = maps.Clone(r.Attrs)
	var heldNetworkID string
	if quarantine {
		// Like the pinned mapper, no separator or an empty prefix means no key.
		// The opaque remainder is neither a key nor a recipient witness.
		if prefix, _, found := strings.Cut(row.QuarantineIdentity, `\`); found {
			heldNetworkID = prefix
		}
	}
	if row.Episode == nil {
		if row.InternetIDPresent || row.NetworkIDPresent || heldNetworkID != "" {
			return otlp.LogRecord{}, errors.New("mail identity supplied without a known episode")
		}
		return r, nil
	}
	network := row.Episode.NetworkID()
	if !row.Episode.MatchesNetwork(t.World.TenantID, network) {
		return otlp.LogRecord{}, errors.New("mail episode is not scoped to this tenant")
	}
	if (r.EventName == emailEvent || r.EventName == attachmentEvent) && (row.InternetIDPresent || row.NetworkIDPresent) {
		// Verify the native recipient against an already-known episode; never find
		// an episode by the address or fill in a recipient on a message-level row.
		address, _ := r.Attrs["recipient_email_address"].(string)
		if address == "" || !slices.ContainsFunc(row.Episode.Deliveries(), func(d messagefacts.Delivery) bool {
			return d.Recipient.Address == address
		}) {
			return otlp.LogRecord{}, errors.New("mail row recipient is not in the supplied episode")
		}
	}
	var networkID string
	if row.NetworkIDPresent {
		networkID = string(network)
	}
	if heldNetworkID != "" {
		if heldNetworkID != string(network) {
			return otlp.LogRecord{}, errors.New("quarantine Identity conflicts with the supplied mail episode")
		}
		networkID = heldNetworkID
	}
	if networkID == "" && !row.InternetIDPresent {
		return r, nil
	}
	if r.Attrs == nil {
		r.Attrs = map[string]any{}
	}
	if networkID != "" {
		r.Attrs["network_message_id"] = networkID
	}
	if row.InternetIDPresent {
		r.Attrs["internet_message_id"] = string(row.Episode.InternetID())
	}
	return r, nil
}

// postDeliverySeverity follows the pinned mapper: a remediation warns unless
// its result is Success or absent.
func postDeliverySeverity(r otlp.LogRecord) otlp.Severity {
	if result, _ := r.Attrs["action_result"].(string); result != "" && result != "Success" {
		return otlp.SeverityWarn
	}
	return otlp.SeverityInfo
}

// mailBody follows each pinned mapper's format. Columns the passive metadata
// does not admit (subject, file, hash, action and URL) leave empty slots.
func mailBody(r otlp.LogRecord) string {
	str := func(key string) string {
		s, _ := r.Attrs[key].(string)
		return s
	}
	switch r.EventName {
	case emailEvent:
		return fmt.Sprintf("%s from %s: %q", str("delivery_action"), str("sender_from_address"), "")
	case attachmentEvent:
		return fmt.Sprintf("attachment  () in message %s", str("network_message_id"))
	case postDeliveryEvent:
		return fmt.Sprintf(" () for : %s", str("action_result"))
	case emailURLEvent:
		return fmt.Sprintf("URL  in message %s", str("network_message_id"))
	default: // quarantine, the only other admitted event.
		kind := str("quarantine_type")
		if kind == "" {
			kind = "message"
		}
		return fmt.Sprintf("%s held from : %q", kind, "")
	}
}

// Admit just the native metadata needed by the offline identity witness.
// Even an EmailUrlInfo row carries only its join key, not URL information.
func mailMetadata(event, key string, value any) bool {
	switch value.(type) {
	case string:
		// The pinned exporter joins quarantine recipients into one string.
		switch event {
		case emailEvent:
			return key == "delivery_action" || key == "delivery_location" || key == "sender_from_address" || key == "recipient_email_address"
		case attachmentEvent:
			return key == "sender_from_address" || key == "recipient_email_address"
		case postDeliveryEvent:
			return key == "action_result" || key == "delivery_location"
		case quarantineEvent:
			return key == "received_time" || key == "quarantine_type" || key == "direction" || key == "entity_type" || key == "recipient_address"
		}
	case float64:
		return event == emailEvent && (key == "attachment_count" || key == "url_count") || event == quarantineEvent && key == "recipient_count"
	}
	return false
}

func mailCollectors() []common.Collector {
	collectors := make([]common.Collector, 0, 5)
	for _, name := range [...]string{emailEvent, attachmentEvent, postDeliveryEvent, emailURLEvent} {
		collectors = append(collectors, common.Collector{Name: name, Transport: common.TransportBlob, Interval: blobInterval})
	}
	return append(collectors, common.Collector{Name: quarantineEvent, Transport: common.TransportExchangeOnline, Interval: blobInterval})
}
