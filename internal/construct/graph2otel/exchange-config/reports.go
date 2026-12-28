// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// exofanout.Enumerate sorts by primary address before applying the default
// cap. Preserve the world ordinal for archive status and trustee identity.
func coveredMailboxes(world *common.World) []mailbox {
	boxes := make([]mailbox, len(world.Users))
	for i, u := range world.Users {
		boxes[i] = mailbox{u, i + 1}
	}
	slices.SortFunc(boxes, func(a, b mailbox) int { return strings.Compare(a.UPN, b.UPN) })
	return slices.Clone(boxes[:min(250, len(boxes))])
}

// One in four staff file recurring notices, with a small group routing them
// to a colleague. About one in twenty share both access and sending rights
// with a deputy. A sole user cannot delegate or forward to another user.
func hasRule(i int) bool                { return i%4 == 0 }
func routesNotices(i, covered int) bool { return covered > 1 && i%80 == 0 }
func hasDeputy(i, covered int) bool     { return covered > 1 && i%20 == 0 }

func (s snapshot) reportLogs(boxes []mailbox, at time.Time) {
	for i, m := range boxes {
		if hasRule(i) {
			s.inboxRule(m, routesNotices(i, len(boxes)))
		}
		if hasDeputy(i, len(boxes)) {
			s.delegations(m)
		}
	}
	for i, u := range s.World.Users {
		s.usageTwin(mailbox{u, i + 1}, at)
	}
}

func (s snapshot) inboxRule(m mailbox, forwards bool) {
	id := strconv.Itoa(1000000 + m.ordinal)
	name := "File notices"
	a := attrs{"primary_smtp_address": m.UPN, "identity": m.ID + "\\" + id, "rule_identity": id, "mailbox_owner_id": m.ID,
		"subject_contains_words": []string{"Notice"}, "enabled": "true", "error_type": "None", "is_valid": "true",
		"object_state": "Unchanged", "supported_by_task": "true", "priority": float64(1)}
	severity := otlp.SeverityInfo
	if forwards {
		name = "Share notices"
		severity = otlp.SeverityWarn
		target := s.colleague(m)
		a["forward_to"] = []string{fmt.Sprintf("%q [EX:/o=ExchangeLabs/ou=Exchange Administrative Group/cn=Recipients/cn=%s]", target.DisplayName, strings.ReplaceAll(target.ID, "-", ""))}
		a["forward_to_display_names"] = []string{target.DisplayName}
	}
	a["name"], a["description"] = name, name
	s.exo("m365.inbox_rule", severity, a, "inbox rule %q on %s (id=%s): forwarding=%v", name, m.UPN, id, forwards)
}

func (s snapshot) delegations(m mailbox) {
	target := s.colleague(m)
	// Same synthetic domain SID and directory ordinal as device activity.
	h := sha256.Sum256([]byte(s.World.TenantID))
	sid := fmt.Sprintf("S-1-5-21-%d-%d-%d-%d", binary.BigEndian.Uint32(h[:4]), binary.BigEndian.Uint32(h[4:8]), binary.BigEndian.Uint32(h[8:12]), 1000+2*(m.ordinal%len(s.World.Users)))
	for _, kind := range []string{"full_access", "send_as"} {
		a := attrs{"mailbox": m.UPN, "kind": kind, "trustee": target.UPN, "trustee_kind": "delegated", "trustee_sid": sid}
		right := "FullAccess"
		if kind == "send_as" {
			right = "SendAs"
			a["access_control_type"] = "Allow"
		} else {
			a["deny"] = "false"
		}
		a["rights"] = []string{right}
		s.exo("m365.mailbox_delegation", otlp.SeverityInfo, a, "mailbox delegation: %q granted %s on %q (rights=%s)", target.UPN, kind, m.UPN, right)
	}
}

const gib = 1 << 30

// Model ordinary correspondence at 128 KiB per item, mostly well under
// quota. One in a hundred large mailboxes is in the 48 to 49 GiB warning band.
func storage(m mailbox) (int64, string) {
	if m.ordinal%100 == 0 {
		return 48*gib + gib/2, "warning_issued"
	}
	h := sha256.Sum256([]byte(m.ID + "/exchange/storage"))
	return (1 + int64(h[0])%36) * gib, "under_limit"
}

func (s snapshot) usageTwin(m mailbox, at time.Time) {
	used, _ := storage(m)
	items := used / (128 << 10)
	// Daily D7 detail is delayed by at least a day. The mapper computes
	// fractional days since midnight at poll time, even on a resume replay.
	last := at.UTC().Truncate(24*time.Hour).AddDate(0, 0, -1-m.ordinal%6)
	a := attrs{"user_principal_name": m.UPN, "display_name": m.DisplayName, "is_deleted": "false", "names_concealed": "false",
		"created_date": strings.SplitN(s.facts.Mailboxes[m.ID].WhenMailboxCreated, "T", 2)[0], "last_activity_date": last.Format(time.DateOnly), "days_inactive": at.Sub(last).Hours() / 24,
		"has_archive": truth(m.archive()), "storage_used_bytes": float64(used), "item_count": float64(items),
		"issue_warning_quota": float64(48 * gib), "prohibit_send_quota": float64(49 * gib), "prohibit_send_receive_quota": float64(52 * gib),
		"deleted_item_count": float64(items / 100), "deleted_item_size_bytes": float64((items / 100) * (128 << 10)), "deleted_item_quota_bytes": float64(30 * gib)}
	s.FreshSource("m365.mailbox_usage")
	s.Rows(1)
	s.Emitter.Log(common.TransportGraph, otlp.LogRecord{EventName: "m365.mailbox_usage", Severity: otlp.SeverityInfo, Attrs: a, Body: "mailbox usage: " + m.UPN})
}
