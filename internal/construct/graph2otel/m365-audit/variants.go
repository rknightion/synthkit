// SPDX-License-Identifier: AGPL-3.0-only

package m365audit

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Model one monthly project induction and one monthly quarantine review.
// The first Tuesday in the lead office gives these rare events a stable phase
// independent of poll frequency. Activity creation can trail the meeting itself.
func (c Config) variants(w *common.World, from, to time.Time) ([]otlp.LogRecord, error) {
	if len(w.Sites) == 0 {
		return nil, nil
	}
	local := to.In(w.Sites[0].Location)
	if local.Weekday() != time.Tuesday || local.Day() > 7 {
		return nil, nil
	}
	at := time.Date(local.Year(), local.Month(), local.Day(), 10, 1, 0, 0, local.Location()).UTC()
	if c.Transport != common.TransportO365Activity {
		if at.After(from) && !at.After(to) {
			return release(w, at)
		}
		return nil, nil
	}
	var records []otlp.LogRecord
	if at.After(from) && !at.After(to) && (c.ActivityDirectory || c.ActivityGeneral) {
		apps, err := directoryfacts.NewApplicationInventory(w)
		if err != nil {
			return nil, err
		}
		app := apps.Applications[0]
		if c.ActivityDirectory {
			r := auditRecord(w.TenantID, common.TransportO365Activity, w.Users[0], action{
				"AzureActiveDirectory", "Add app role assignment to service principal.", "AzureActiveDirectory", "8", "Success",
			}, at)
			a := r.Attrs
			a["user_type"], a["user_type_id"] = "System", "4"
			a["object_id"], a["actor_ids"] = string(app.Principal.ObjectID), w.Users[0].ID
			a["client_ip"] = identity.New(w.Seed).DocumentationIPv4(0).String()
			a["version"], a["azure_ad_event_type"] = "1", "1"
			a["modified_property_names"] = "AppRole.Value"
			a["extended_property_names"], a["extended_property_values"] = "extendedAuditEventCategory", "ServicePrincipal"
			records = append(records, r)
		}
		if c.ActivityGeneral {
			records = append(records, provisionTeam(w, app, at)...)
		}
	}
	created := at.Add(5 * time.Hour)
	if c.ActivityGeneral && len(w.Users) >= 2 && created.After(from) && !created.After(to) {
		records = append(records, meetingRecords(w, created)...)
	}
	return records, nil
}

func release(w *common.World, at time.Time) ([]otlp.LogRecord, error) {
	recipient := w.Users[0]
	episode, err := messagefacts.New(w, ledger.NewEventGUID(), nil, messagefacts.Member{TenantID: w.TenantID, UserID: recipient.ID})
	if err != nil {
		return nil, err
	}
	r := auditRecord(w.TenantID, common.TransportAuditQuery, common.User{ID: "Quarantine", UPN: "System release"},
		action{"Quarantine", "QuarantineReleaseMessage", "Quarantine", "", "Successful"}, at)
	r.Attrs["user_type"], r.Attrs["release_to"], r.Attrs["request_type"] = "System", recipient.UPN, float64(2)
	return []otlp.LogRecord{WithMessageAttribution(r, w.TenantID, common.TransportAuditQuery, episode.NetworkID(), episode)}, nil
}

func teamsRecord(w *common.World, actor common.User, operation string, at time.Time) otlp.LogRecord {
	r := auditRecord(w.TenantID, common.TransportO365Activity, actor, action{"MicrosoftTeams", operation, "MicrosoftTeams", "25", ""}, at)
	r.Attrs["version"] = "1"
	return r
}

func provisionTeam(w *common.World, app directoryfacts.ApplicationPair, at time.Time) []otlp.LogRecord {
	actor := common.User{ID: string(app.Principal.ObjectID), UPN: string(app.App.AppID)}
	member := teamsRecord(w, actor, "MemberAdded", at)
	tab := teamsRecord(w, actor, "TabAdded", at.Add(10*time.Second))
	team := ledger.NewEventGUID()
	for _, r := range []otlp.LogRecord{member, tab} {
		r.Attrs["user_type"], r.Attrs["user_type_id"] = "Application", "5"
		r.Attrs["team_guid"], r.Attrs["team_name"] = team, "Project induction"
	}
	member.Attrs["teams_communication_type"] = "Team"
	addRows(member.Attrs, w, false)
	a := tab.Attrs
	a["channel_guid"], a["channel_name"] = ledger.NewEventGUID(), "Welcome"
	a["teams_communication_type"], a["teams_tab_type"] = "Channel", "extension"
	a["teams_addon_id"], a["teams_addon_type_id"], a["teams_addon_name"] = string(app.App.AppID), "3", app.App.DisplayName
	return []otlp.LogRecord{member, tab}
}

func meetingRecords(w *common.World, created time.Time) []otlp.LogRecord {
	host, participant := w.Users[0], w.Users[1]
	detail := teamsRecord(w, host, "MeetingDetail", created)
	joined := teamsRecord(w, participant, "MeetingParticipantDetail", created)
	call := teamsRecord(w, participant, "CallParticipantDetail", created)
	read := teamsRecord(w, participant, "MessageReadReceiptReceived", created)
	start := created.Add(-4 * time.Hour)
	end := start.Add(30 * time.Minute)
	for _, r := range []otlp.LogRecord{detail, joined} {
		r.Attrs["teams_organizer_object_id"], r.Attrs["teams_organizer_organization_id"] = host.ID, w.TenantID
		r.Attrs["user_agent"] = "Example meeting client"
	}
	d := detail.Attrs
	d["teams_communication_type"], d["teams_communication_sub_type"] = "Meeting", "AdHocMeeting, ChannelMeeting"
	d["teams_modalities"], d["teams_provider_types"] = "Audio", "Teams"
	d["teams_meeting_start_time"], d["teams_meeting_end_time"] = start.Format(time.RFC3339), end.Format(time.RFC3339)
	d["teams_meeting_url"] = "meet." + w.Domain + "/" + d["id"].(string)
	d["teams_users_invited_during_meeting"], d["teams_rtmp_in_enabled"] = "false", "false"
	j := joined.Attrs
	j["teams_meeting_detail_id"], j["teams_joined_from_lobby"] = d["id"], "false"
	j["teams_join_time"], j["teams_leave_time"] = start.Add(time.Minute).Format(time.RFC3339), end.Format(time.RFC3339)
	j["teams_device_id"], j["teams_device_information"] = ledger.NewEventGUID(), "Desktop"
	addRows(j, w, true)
	call.Attrs["call_id"], call.Attrs["teams_participating_tenant_ids"] = ledger.NewEventGUID(), w.TenantID
	call.Attrs["teams_join_time"], call.Attrs["teams_leave_time"] = end.Format(time.RFC3339), end.Add(5*time.Minute).Format(time.RFC3339)
	a := read.Attrs
	a["teams_communication_type"], a["teams_participating_tenant_ids"] = "GroupChat", w.TenantID
	a["teams_has_foreign_tenant_users"], a["teams_has_guest_users"] = "false", "false"
	a["teams_has_other_guest_users"], a["teams_has_unauthenticated_users"] = "false", "false"
	return []otlp.LogRecord{detail, joined, call, read}
}

// Mirror activity/teams.go's row and byte budgets. Count the whole induction
// group (one class of up to 64 staff), even when its JSON preview is shorter.
func addRows(attrs map[string]any, w *common.World, attendees bool) {
	users := w.Users[:min(len(w.Users), 64)]
	count, rows, truncated := "teams_members_count", "teams_members_json", "teams_members_truncated"
	if attendees {
		count, rows, truncated = "teams_attendees_count", "teams_attendees_json", "teams_attendees_truncated"
	}
	attrs[count] = strconv.Itoa(len(users))
	var list strings.Builder
	list.WriteByte('[')
	for i, u := range users {
		row := map[string]any{"display_name": u.DisplayName, "organization_id": w.TenantID, "role": 2, "upn": u.UPN}
		if attendees {
			row["recipient_type"], row["user_object_id"], row["role"] = "InternalFederated", u.ID, 1
		}
		b, _ := json.Marshal(row) // Only string and integer fields.
		if i == 50 || list.Len()+len(b)+2 > 8*1024 {
			attrs[truncated] = "true"
			break
		}
		if i > 0 {
			list.WriteByte(',')
		}
		list.Write(b)
	}
	list.WriteByte(']')
	attrs[rows] = list.String()
}
