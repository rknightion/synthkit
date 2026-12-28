// SPDX-License-Identifier: AGPL-3.0-only

package defenderoffice

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	teamsEvent    = "defender.teams_message"
	teamsURLEvent = "defender.teams_message_url"
)

func emitTeams(t *common.Tick, to time.Time, active bool) (bool, bool) {
	if !active || len(t.World.Users) == 0 || len(t.World.Sites) == 0 {
		return false, false
	}
	// The lowest directory ID at each site belongs to its first workspace.
	// Use the same inventory identity as the Teams census for its General channel.
	site := t.World.Sites[0]
	local := to.In(site.Location)
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday || local.Hour() < 8 || local.Hour() >= 18 {
		return false, false
	}
	if local.Minute() != 0 {
		return false, false
	}
	var user common.User
	for _, u := range t.World.Users {
		if u.SiteID == site.ID && (user.ID == "" || u.ID < user.ID) {
			user = u
		}
	}
	if user.ID == "" {
		return false, false
	}
	d := sha256.Sum256([]byte(t.World.TenantID + "\x00team/" + site.ID + "/0"))
	if d[16]%23 == 0 {
		return false, false
	} // archived
	d[6] = d[6]&0x0f | 0x80
	d[8] = d[8]&0x3f | 0x80
	group := fmt.Sprintf("%x-%x-%x-%x-%x", d[:4], d[4:6], d[6:8], d[8:10], d[10:16])
	channel := sha256.Sum256([]byte(group + "\x00channel/General"))
	thread := fmt.Sprintf("19:%x@thread.tacv2", channel[:16])
	// One departmental update each working hour, with a reference link
	// on alternate updates. No per-user fanout for channel messages.
	at := to.Add(-4 * time.Minute)
	id := strconv.FormatInt(at.UnixMilli(), 10)
	key := "/teams/" + group + "/channels/" + thread + "/messages/" + id
	t.Source(teamsEvent)
	t.Rows(1)
	t.Emitter.Log(common.TransportBlob, otlp.LogRecord{EventName: teamsEvent, Time: at, Severity: otlp.SeverityInfo,
		Body: "Teams Delivered from " + user.UPN + " in space", Attrs: map[string]any{
			"thread_sub_type": "None", "message_type": "RichText", "message_subtype": "Html", "message_version": id,
			"parent_message_id": id, "thread_name": "General", "last_edited_time": at.UTC().Format(time.RFC3339Nano),
			"teams_message_id": key, "message_id": id, "group_id": group, "thread_id": thread, "thread_type": "space",
			"sender_object_id": user.ID, "sender_email_address": user.UPN, "sender_type": "User", "delivery_action": "Delivered",
			"delivery_location": "Teams", "is_owned_thread": "true", "is_external_thread": "false", "report_id": ledger.NewEventGUID(),
		}})
	if local.Hour()%2 != 0 {
		return true, false
	}
	const url = "https://example.org/reference"
	t.Source(teamsURLEvent)
	t.Rows(1)
	t.Emitter.Log(common.TransportBlob, otlp.LogRecord{EventName: teamsURLEvent, Time: at, Severity: otlp.SeverityInfo,
		Body: "URL " + url + " in Teams message " + key, Attrs: map[string]any{"teams_message_id": key, "url": url, "url_domain": "example.org", "report_id": ledger.NewEventGUID()}})
	return true, true
}
