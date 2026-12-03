// SPDX-License-Identifier: AGPL-3.0-only

package m365health

import (
	"reflect"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestCollaborationReportRowsAndGauges(t *testing.T) {
	now := time.Date(2026, 10, 28, 8, 0, 0, 0, time.UTC)
	for _, workload := range []string{"teams", "sharepoint", "onedrive"} {
		t.Run(workload, func(t *testing.T) {
			report := newActivityReport(workload, now)
			later := newActivityReport(workload, now.Add(6*time.Hour))
			rollup := map[string]float64{}
			for _, user := range []struct{ id, upn string }{{"user-test-1", "user-001@example.com"}, {"user-test-2", "user-002@example.com"}} {
				r := report.addUser(83, user.id, user.upn)
				if !reflect.DeepEqual(r, later.addUser(83, user.id, user.upn)) {
					t.Fatal("polls on the same report date did not repeat report facts")
				}
				if !r.Time.IsZero() || !r.ObservedTime.IsZero() || r.EventName != "m365.collaboration_activity_user" || r.Severity != otlp.SeverityInfo || r.Attrs["workload"] != workload || r.Attrs["user_principal_name"] != user.upn || r.Attrs["report_period"] != "7" || r.Attrs["report_refresh_date"] != "2026-10-26" || r.Attrs["is_deleted"] != "false" || r.Body != workload+" collaboration activity: "+user.upn {
					t.Fatalf("invalid report row %+v", r)
				}
				if workload == "teams" {
					if r.Attrs["user_id"] != user.id || r.Attrs["files_shared_externally_count"] != nil || r.Attrs["files_shared_internally_count"] != nil || r.Attrs["meeting_count"] != nil {
						t.Fatalf("invalid Teams attributes: %v", r.Attrs)
					}
					for action, key := range map[string]string{"calls": "call_count", "team_chat_messages": "team_chat_message_count", "private_chat_messages": "private_chat_message_count", "meetings_organized": "meetings_organized_count", "meetings_attended": "meetings_attended_count"} {
						rollup[action] += r.Attrs[key].(float64)
					}
				} else if _, ok := r.Attrs["files_shared_externally_count"].(float64); !ok || r.Attrs["user_id"] != nil || r.Attrs["team_chat_message_count"] != nil {
					t.Fatalf("invalid file-workload attributes: %v", r.Attrs)
				}
			}
			for _, m := range report.metrics(now) {
				if m.Kind != otlp.MetricGauge || m.Numbers[0].Time != now || m.Numbers[0].Attrs["workload"] != workload {
					t.Fatalf("invalid gauge: %+v", m)
				}
				switch m.Name {
				case "m365.collaboration_activity.actions":
					for _, p := range m.Numbers {
						if action := p.Attrs["action"].(string); workload == "teams" && p.Value != rollup[action] {
							t.Fatalf("rollup %s = %g, want %g", action, p.Value, rollup[action])
						}
					}
				case "m365.collaboration_activity.users":
					var total float64
					for _, p := range m.Numbers {
						total += p.Value
					}
					if total != 2 || len(m.Numbers) != 3 {
						t.Fatalf("invalid state grid: %+v", m.Numbers)
					}
				case "m365.collaboration_activity.users.deleted":
					if m.Numbers[0].Value != 0 {
						t.Fatal("shared roster unexpectedly contains deleted users")
					}
				case "m365.collaboration_activity.shared_externally":
					if workload == "teams" {
						t.Fatal("Teams has no external-sharing column")
					}
				default:
					t.Fatalf("unexpected metric %s", m.Name)
				}
			}
		})
	}
}
