// SPDX-License-Identifier: AGPL-3.0-only

package m365health

import (
	"fmt"
	"strconv"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const day = 24 * time.Hour

// Announcements change on a days-to-weeks release cycle. This small Teams
// subset publishes approximately weekly and retains a month's active notices;
// the exporter can see hundreds across the whole M365 estate.
const messageEvery = 7 * day
const messageLifetime = 28 * day

var messageTemplates = [...]struct {
	category, title, body string
	major                 bool
}{
	{"stayInformed", "Meeting controls are changing", "<p>Updated meeting controls will reach users in stages.</p>", false},
	{"planForChange", "Default meeting options are changing", "<p>Review default meeting options before rollout.</p>", true},
	{"preventOrFixIssue", "Review room device readiness", "<p>Check room device versions before the maintenance window.</p>", false},
}

// messageSnapshot projects active notices and their roll-up, following the
// graph2otel 752c2ae m365/servicemessage mapper. The emitter owns observation time.
func messageSnapshot(seed uint64, now time.Time) ([]otlp.LogRecord, otlp.Metric) {
	const severity = "normal"
	metric := gauge("m365.service_messages.total", "{message}", "Count of active M365 message-center posts by category and severity.")
	var records []otlp.LogRecord
	var counts [len(messageTemplates)]float64
	for start := latestSlot(seed, now, messageEvery); now.Before(start.Add(messageLifetime)); start = start.Add(-messageEvery) {
		kind := int(uint64(start.Unix()/int64(messageEvery/time.Second)) % uint64(len(messageTemplates)))
		m := messageTemplates[kind]
		counts[kind]++
		id := fmt.Sprintf("MC-SYNTH-%x-%s", seed, start.Format("20060102"))
		attrs := map[string]any{
			"id": id, "title": m.title, "category": m.category, "severity": severity,
			"is_major_change": strconv.FormatBool(m.major), "has_attachments": "false",
			// graph2otel's logKV joins service names into one string; these notices affect only Teams.
			"services":        teams,
			"start_date_time": timestamp(start), "end_date_time": timestamp(start.Add(messageLifetime)),
			"last_modified_date_time": timestamp(start), "message_body": m.body,
		}
		if m.category == "preventOrFixIssue" {
			attrs["action_required_by_date_time"] = timestamp(start.Add(14 * day))
		}
		level := otlp.SeverityInfo
		if m.major {
			level = otlp.SeverityWarn
		}
		records = append(records, otlp.LogRecord{EventName: "m365.service_message", Severity: level, Body: fmt.Sprintf("%s [%s]: %s", id, m.category, m.title), Attrs: attrs})
	}
	for i, n := range counts {
		if n > 0 {
			metric.Numbers = append(metric.Numbers, point(now, n, map[string]any{"category": messageTemplates[i].category, "severity": severity}))
		}
	}
	return records, metric
}

func latestSlot(seed uint64, now time.Time, interval time.Duration) time.Time {
	phase := time.Duration(seed%uint64(interval/time.Minute)) * time.Minute
	return now.UTC().Add(-phase).Truncate(interval).Add(phase)
}
