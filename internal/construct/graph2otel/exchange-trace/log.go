// SPDX-License-Identifier: AGPL-3.0-only

package exchangetrace

import (
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type traceRow struct {
	traceID, messageID    string
	fromIP, toIP, subject string
	sender, recipient     string
	status                string
	received              time.Time
	receivedRaw           string
	size                  float64
	hasSize               bool
}

func (row traceRow) log() otlp.LogRecord {
	attrs := map[string]any{
		"message_trace_id":    row.traceID,
		"internet_message_id": row.messageID,
		"received_time":       row.receivedRaw,
		"sender_address":      row.sender,
		"recipient_address":   row.recipient,
	}
	if row.fromIP != "" {
		attrs["from_ip"] = row.fromIP
	}
	if row.toIP != "" {
		attrs["to_ip"] = row.toIP
	}
	if row.subject != "" {
		attrs["subject"] = row.subject
	}
	if row.status != "" {
		attrs["status"] = row.status
	}
	if row.hasSize {
		attrs["size"] = row.size
	}
	severity := otlp.SeverityInfo
	if row.status == "Failed" {
		severity = otlp.SeverityWarn
	}
	return otlp.LogRecord{
		EventName: traceEvent,
		Time:      row.received,
		Severity:  severity,
		Body:      fmt.Sprintf("mail %s -> %s: %s", row.sender, row.recipient, row.status),
		Attrs:     attrs,
	}
}
