// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const auditCatalogueID = "catalogue/log/m365.audit"

// The two source collectors conflict in a single deployment. Exercise both
// configurations of one tenant independently, pooling only the catalogue union.
// Never expose the combined evidence to a dashboard query.
func auditCatalogueWitness(audit capture, fallback inputWitness) inputWitness {
	return func(r requirement) (bool, error) {
		if r.id == auditCatalogueID || r.id == "catalogue/metric/graph2otel.o365activity.http.client.request.duration" {
			return audit.catalogue.catalogueWitness(r)
		}
		return fallback(r)
	}
}

func registeredAudit(t *testing.T, count int, config string, polls ...time.Time) []otlp.LogResource {
	t.Helper()
	logs, _ := auditExport(t, count, config, polls...)
	return logs
}

func auditExport(t *testing.T, count int, config string, polls ...time.Time) ([]otlp.LogResource, []otlp.MetricResource) {
	t.Helper()
	const decl = `name: audit-proof
timezone: UTC
environments: [{name: prod}]
integrations:
  graph2otel:
    selfobs_collectors: {enabled: true}
    tenant:
      id: ` + fixtureTenant + `
      domain: tenant.example.com
      user_count: %d
      sites:
        - {name: office, country: GB, time_zone: UTC}
    m365_audit: {enabled: true, %s}
    selfobs_exporter: {enabled: true}
`
	reg := runner.Catalog()
	bp, err := blueprint.Load([]byte(fmt.Sprintf(decl, count, config)), reg)
	if err != nil {
		t.Fatal(err)
	}
	logs := otlp.NewLogs("", "", "", true)
	logs.Capture = true
	metrics := otlp.NewMetrics("", "", "", true)
	metrics.Capture = true
	run := runner.New(runner.Sinks{OTLPLogs: logs, OTLPMetrics: metrics}, reg,
		runner.Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	for _, poll := range polls {
		if err := run.RunOnce(t.Context(), poll); err != nil {
			t.Fatal(err)
		}
	}
	frames := logs.Captured()
	checkStartup(t, fixtureTenant, polls[0], frames)
	return withoutEvent(frames, "graph2otel.startup"), metrics.Captured()
}

func captureAuditCatalogue(t *testing.T, c catalogue) (capture, capture, capture) {
	t.Helper()
	day := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	query, queryMetrics := auditExport(t, 64, "transport: audit_query", day.Add(90*time.Minute))
	activity, metrics := auditExport(t, 64, "transport: o365_activity, activity_general: true, activity_directory: true",
		day.Add(10*time.Minute), day.Add(5*time.Hour+10*time.Minute))
	checkAuditFeed(t, query, "audit_query", 64)
	checkAuditFeed(t, activity, "o365_activity", 64)
	frames := slices.Concat(query, activity)
	out, err := observed(c, fixtureTenant, metrics, frames)
	if err != nil {
		t.Fatal(err)
	}
	req := requirement{id: auditCatalogueID, signal: c.logs["m365.audit"]}
	if yes, err := out.catalogue.catalogueWitness(req); !yes || err != nil {
		t.Fatalf("registered audit catalogue union: %t, %v", yes, err)
	}
	// Remove every catalogue key from every captured native record carrying
	// it, including fields supplied by several variants. Keep the other rows.
	for _, key := range req.signal.keys {
		without := slices.Clone(frames)
		for i, frame := range frames {
			without[i].Records = slices.Clone(frame.Records)
			for j, r := range frame.Records {
				if _, ok := r.Attrs[key]; ok {
					a := maps.Clone(r.Attrs)
					delete(a, key)
					without[i].Records[j].Attrs = a
				}
			}
		}
		removed, err := observed(c, fixtureTenant, nil, without)
		if err == nil {
			_, err = removed.catalogue.catalogueWitness(req)
		}
		if err == nil || !strings.Contains(err.Error(), "missing attribute "+key) &&
			(key != "ingest_transport" || !strings.Contains(err.Error(), "missing transport")) {
			t.Fatalf("removing audit %s did not fail for that key: %v", key, err)
		}
	}
	t.Logf("registered m365.audit witnessed %d catalogue keys with independent removals", len(req.signal.keys))
	queryInputs, err := observed(c, fixtureTenant, queryMetrics, query)
	if err != nil {
		t.Fatal(err)
	}
	activityInputs, err := observed(c, fixtureTenant, metrics, activity)
	if err != nil {
		t.Fatal(err)
	}
	return out, queryInputs, activityInputs
}

func checkAuditFeed(t *testing.T, frames []otlp.LogResource, transport string, count int) {
	t.Helper()
	interval, lag := 10*time.Minute, 5*time.Minute
	expected := map[string]string{
		"Add app role assignment to service principal.": "actor_ids azure_ad_event_type client_ip extended_property_names extended_property_values modified_property_names object_id result_status",
		"MemberAdded":                "team_guid team_name teams_communication_type teams_members_count teams_members_json",
		"TabAdded":                   "team_guid team_name channel_guid channel_name teams_addon_id teams_addon_name teams_addon_type_id teams_tab_type teams_communication_type",
		"MeetingDetail":              "teams_communication_type teams_communication_sub_type teams_meeting_start_time teams_meeting_end_time teams_meeting_url teams_modalities teams_organizer_object_id teams_organizer_organization_id teams_provider_types teams_rtmp_in_enabled teams_users_invited_during_meeting user_agent",
		"MeetingParticipantDetail":   "teams_meeting_detail_id teams_organizer_object_id teams_organizer_organization_id teams_join_time teams_leave_time teams_joined_from_lobby teams_device_id teams_device_information teams_attendees_count teams_attendees_json user_agent",
		"CallParticipantDetail":      "call_id teams_join_time teams_leave_time teams_participating_tenant_ids",
		"MessageReadReceiptReceived": "teams_communication_type teams_participating_tenant_ids teams_has_foreign_tenant_users teams_has_guest_users teams_has_other_guest_users teams_has_unauthenticated_users",
	}
	if transport == "audit_query" {
		interval, lag = 30*time.Minute, time.Hour
		expected = map[string]string{"QuarantineReleaseMessage": "network_message_id release_to request_type result_status"}
	}
	var meetingID, reference any
	for _, frame := range frames {
		for _, r := range frame.Records {
			a := r.Attrs
			end := r.ObservedTime.Add(-lag)
			if r.EventName != "m365.audit" || a["ingest_transport"] != transport || !r.Time.After(end.Add(-interval)) || r.Time.After(end) {
				t.Fatalf("wrong event, route or source clock for %s", transport)
			}
			op, _ := a["operation"].(string)
			extra, variant := expected[op]
			if !variant {
				switch op {
				case "FileAccessed", "TeamsUserSignedOut":
					extra = "result_status"
				case "MailItemsAccessed":
				default:
					t.Fatalf("unexpected or repeated audit operation %q", op)
				}
			}
			keys := strings.Fields("tenant_id ingest_transport id operation service workload record_type user_id user_key user_type " + extra)
			if transport == "o365_activity" {
				keys = append(keys, "organization_id", "user_type_id", "record_type_id")
				if variant {
					keys = append(keys, "version")
				}
			}
			switch op {
			case "QuarantineReleaseMessage":
				if a["request_type"] != float64(2) || a["user_id"] != "System release" || a["user_key"] != "Quarantine" || a["user_type"] != "System" {
					t.Fatal("incorrect quarantine principal or request type")
				}
			case "MeetingDetail":
				meetingID = a["id"]
			case "MeetingParticipantDetail", "MemberAdded":
				group := "members"
				if op == "MeetingParticipantDetail" {
					group, reference = "attendees", a["teams_meeting_detail_id"]
				}
				prefix := "teams_" + group
				raw, _ := a[prefix+"_json"].(string)
				var rows []map[string]any
				if json.Unmarshal([]byte(raw), &rows) != nil || len(raw) > 8192 || len(rows) == 0 || len(rows) > 50 ||
					a[prefix+"_count"] != fmt.Sprint(count) || len(rows) > count {
					t.Fatalf("invalid bounded %s list", group)
				}
				if count > 50 {
					keys = append(keys, prefix+"_truncated")
					if a[prefix+"_truncated"] != "true" {
						t.Fatalf("missing %s truncation", group)
					}
				} else if len(rows) != count {
					t.Fatalf("unexpected %s truncation", group)
				}
			}
			slices.Sort(keys)
			if !slices.Equal(keys, slices.Sorted(maps.Keys(a))) {
				t.Fatalf("%s: wrong audit keys, got %v, want %v", op, slices.Sorted(maps.Keys(a)), keys)
			}
			for key, value := range a {
				if key != "request_type" {
					if text, ok := value.(string); !ok || text == "" {
						t.Fatalf("%s: %s must be a non-empty string", op, key)
					}
				}
			}
			delete(expected, op)
		}
	}
	if len(expected) != 0 || meetingID != reference {
		t.Fatalf("missing operations %v or broken meeting link", slices.Sorted(maps.Keys(expected)))
	}
}

func TestRegisteredAuditVariants(t *testing.T) {
	captureAuditCatalogue(t, pinnedCatalogue(t))
	day := time.Date(2026, 12, 1, 10, 10, 0, 0, time.UTC)
	small := registeredAudit(t, 4, "transport: o365_activity, activity_general: true, activity_directory: true", day, day.Add(5*time.Hour))
	checkAuditFeed(t, small, "o365_activity", 4)
}
