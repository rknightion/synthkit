// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// These precise source columns are absent in the fictional tenant. Each
// incomplete event remains uncovered, even when all of its other keys appear.
var officeCatalogueGaps = map[string][]string{
	"defender.allow_block_list":    {"created_date_time", "entry_value_hash", "id", "last_modified_date_time", "modified_by", "notes", "object_state", "remove_after_days", "submission_id"},
	"defender.email":               {"authentication_details", "email_cluster_id", "email_direction", "email_language", "email_size", "is_first_contact", "recipient_domain", "recipient_email_address", "recipient_object_id", "sender_display_name", "sender_ipv4", "sender_mail_from_address", "sender_mail_from_domain", "subject", "to"},
	"defender.email_attachment":    {"file_extension", "file_name", "file_size", "file_type", "recipient_email_address", "sender_display_name", "sender_object_id", "sha256"},
	"defender.email_post_delivery": {"recipient_email_address"},
	"defender.mdo_rule":            {"except_if_recipient_domain_is", "except_if_sent_to", "except_if_sent_to_member_of", "guid", "rule_version", "sent_to", "sent_to_member_of", "when_changed"},
	"defender.quarantine":          {"expires", "override_reason", "permission_to_allow_sender", "permission_to_block_sender", "permission_to_delete", "permission_to_download", "permission_to_preview", "permission_to_release", "permission_to_request_release", "permission_to_view_header", "policy_name", "policy_type", "recipient_address", "recipient_tag", "release_status", "released", "released_count", "reported", "sender_address", "size", "subject", "system_released", "tag_name"},
	"defender.teams_message":       {"group_name", "recipient_details", "sender_display_name", "subject"},
}

func TestCaptureOfficeLogClocks(t *testing.T) {
	now := time.Date(2026, 12, 21, 10, 15, 0, 0, time.UTC)
	for name, spec := range pinnedCatalogue(t).logs {
		if spec.family != "defender-office" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			clock, transport, at := "event", "blob", now.Add(-time.Minute)
			switch name {
			case "defender.allow_block_list", "defender.mdo_policy", "defender.mdo_rule", "defender.mdo_unreferenced_policy", "defender.quarantine":
				clock, transport, at = "collection", "exchange_online", time.Time{}
			}
			r := otlp.LogRecord{EventName: name, Time: at, ObservedTime: now, Attrs: map[string]any{"ingest_transport": transport}}
			if _, got, err := logObservationTime(r); err != nil || got != clock {
				t.Fatalf("clock %q, err %v", got, err)
			}
			r.Attrs["ingest_transport"] = "graph"
			if _, _, err := logObservationTime(r); err == nil {
				t.Fatal("accepted wrong transport")
			}
			r.Attrs["ingest_transport"] = transport
			r.Time = time.Time{}
			if clock == "collection" {
				r.Time = now
			}
			if _, _, err := logObservationTime(r); err == nil {
				t.Fatal("accepted wrong clock")
			}
		})
	}
}

func checkOffice(t *testing.T, c catalogue, reqs []requirement, metrics []otlp.MetricResource, logs []otlp.LogResource) {
	t.Helper()
	traces := map[any]otlp.LogRecord{}
	messages := map[any]otlp.LogRecord{}
	teams := map[any]time.Time{}
	var officeLogs []otlp.LogResource
	for _, frame := range logs {
		var records []otlp.LogRecord
		for _, r := range frame.Records {
			a := r.Attrs
			if r.EventName == "m365.message_trace" {
				traces[a["internet_message_id"]] = r
				continue
			}
			if c.logs[r.EventName].family != "defender-office" {
				continue
			}
			records = append(records, r)
			switch r.EventName {
			case "defender.email":
				id := a["network_message_id"]
				if id == nil || messages[id].EventName != "" {
					t.Fatal("missing or duplicate network message")
				}
				messages[id] = r
			case "defender.teams_message":
				id := a["teams_message_id"]
				if id == nil || !teams[id].IsZero() {
					t.Fatal("missing or duplicate Teams message")
				}
				teams[id] = r.Time
			}
		}
		if len(records) > 0 {
			frame.Records = records
			officeLogs = append(officeLogs, frame)
		}
	}
	for _, m := range messages {
		trace := traces[m.Attrs["internet_message_id"]]
		if !trace.Time.Equal(m.Time) || trace.Attrs["sender_address"] != m.Attrs["sender_from_address"] || (trace.Attrs["status"] == "Quarantined") != (m.Attrs["delivery_location"] == "Quarantine") {
			t.Fatal("Exchange and Office source facts diverged")
		}
	}
	for _, frame := range officeLogs {
		for _, r := range frame.Records {
			a := r.Attrs
			switch r.EventName {
			case "defender.teams_message_url":
				if !teams[a["teams_message_id"]].Equal(r.Time) {
					t.Fatal("Teams URL lost its parent")
				}
			case "defender.email_attachment", "defender.email_url", "defender.email_post_delivery", "defender.quarantine":
				parent := messages[a["network_message_id"]]
				if parent.EventName == "" || a["internet_message_id"] != nil && a["internet_message_id"] != parent.Attrs["internet_message_id"] {
					t.Fatalf("orphan %s", r.EventName)
				}
				if r.EventName == "defender.quarantine" && parent.Attrs["delivery_location"] != "Quarantine" {
					t.Fatal("held stock without a held delivery")
				}
			}
		}
	}
	// Retain one complete observation of each gauge for removal controls.
	// A repeated sample contributes no new grouping keys.
	kept := map[string]bool{}
	var officeMetrics []otlp.MetricResource
	for _, frame := range metrics {
		var items []otlp.Metric
		for _, m := range frame.Metrics {
			if c.metrics[m.Name].family == "defender-office" && !kept[m.Name] {
				kept[m.Name] = true
				items = append(items, m)
			}
		}
		if len(items) > 0 {
			frame.Metrics = items
			officeMetrics = append(officeMetrics, frame)
		}
	}
	in, err := observed(c, fixtureTenant, officeMetrics, officeLogs)
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range reqs {
		if req.signal.family != "defender-office" || req.expr != nil {
			continue
		}
		t.Run("remove/"+req.id, func(t *testing.T) {
			name := req.signal.name
			// A partial event must be present even though it cannot certify
			// the union of columns in the upstream catalogue.
			if req.signal.kind == "log" && len(in.records[name]) == 0 {
				t.Fatal("missing event")
			}
			_, partial := officeCatalogueGaps[name]
			if yes, err := in.witness(req); err != nil || yes == partial {
				t.Fatalf("witness %v partial %v: %v", yes, partial, err)
			}
			var removed capture
			var err error
			if req.signal.kind == "log" {
				removed, err = observed(c, fixtureTenant, nil, withoutEvent(officeLogs, name))
			} else {
				removed, err = observed(c, fixtureTenant, withoutMetric(officeMetrics, name), nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			if yes, err := removed.witness(req); yes || err != nil || len(removed.records[name]) != 0 {
				t.Fatalf("removal left a witness: %v", err)
			}
		})
	}
}
