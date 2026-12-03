// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig

import (
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type mailbox struct {
	common.User
	ordinal int
}

func (s snapshot) mailbox(i int) mailbox { return mailbox{s.World.Users[i], i + 1} }

// This staffed cloud estate has one enterprise user mailbox per directory
// member. A minority use online archive (one in five) or hold (one in 50).
// Internal forwarding is rare and describes standing configuration, not an action.
func (m mailbox) archive() bool  { return m.ordinal%5 == 0 }
func (m mailbox) hold() bool     { return m.ordinal%50 == 0 }
func (m mailbox) forwards() bool { return m.ordinal%103 == 0 }

func (s snapshot) colleague(m mailbox) common.User {
	return s.World.Users[m.ordinal%len(s.World.Users)]
}

func (s snapshot) mailboxes() {
	census, settings := buckets("recipient_type_details", "forwarding_configured", "audit_enabled"), buckets("setting")
	flags := []string{"audit_enabled", "single_item_recovery", "litigation_hold", "retention_hold", "compliance_tag_hold",
		"hidden_from_address_lists", "forwarding_configured", "deliver_and_forward", "archive_enabled",
		"message_copy_sent_as", "inactive_mailbox", "account_disabled"}
	for _, flag := range flags {
		settings.add(0, flag)
	}
	for i := range s.World.Users {
		m := s.mailbox(i)
		census.add(1, "UserMailbox", truth(m.forwards()), "true")
		settings.add(1, "audit_enabled")
		settings.add(1, "single_item_recovery")
		settings.add(bit(m.hold()), "litigation_hold")
		settings.add(bit(m.archive()), "archive_enabled")
		settings.add(bit(m.forwards()), "forwarding_configured")
		settings.add(bit(m.forwards()), "deliver_and_forward")
		s.mailboxTwin(m)
	}
	s.gauge(mailboxCounts, census.points()...)
	s.gauge(mailboxSetting, settings.points()...)
}

func (s snapshot) mailboxTwin(m mailbox) {
	a := attrs{
		"user_principal_name": m.UPN, "primary_smtp_address": m.UPN, "display_name": m.DisplayName,
		"recipient_type_details": "UserMailbox", "id": m.UPN, "exchange_guid": s.guid("mailbox", m.ID),
		"external_directory_object_id": m.ID, "email_addresses": "SMTP:" + m.UPN,
		"deliver_to_mailbox_and_forward": truth(m.forwards()), "audit_enabled": "true", "audit_log_age_limit": "90.00:00:00",
		"single_item_recovery_enabled": "true", "retain_deleted_items_for": "14.00:00:00", "litigation_hold_enabled": truth(m.hold()),
		"litigation_hold_duration": "Unlimited", "retention_hold_enabled": "false", "compliance_tag_hold_applied": "false",
		"archive_status": "None", "archive_state": "None", "archive_guid": "00000000-0000-0000-0000-000000000000",
		"hidden_from_address_lists": "false", "is_mailbox_enabled": "true", "account_disabled": "false", "is_dir_synced": "false",
		"is_shared": "false", "is_resource": "false", "is_inactive_mailbox": "false", "message_copy_for_sent_as_enabled": "false",
		"message_copy_for_send_on_behalf_enabled": "false",
	}
	facts := s.facts.Mailboxes[m.ID]
	setText(a, "issue_warning_quota", facts.IssueWarningQuota)
	setText(a, "mailbox_plan", facts.MailboxPlan)
	setText(a, "prohibit_send_quota", facts.ProhibitSendQuota)
	setText(a, "prohibit_send_receive_quota", facts.ProhibitSendReceiveQuota)
	setText(a, "when_mailbox_created", facts.WhenMailboxCreated)
	if m.archive() {
		a["archive_status"], a["archive_state"], a["archive_guid"] = "Active", "Local", s.guid("archive", m.ID)
	}
	if m.forwards() {
		target := s.colleague(m).UPN
		a["forwarding_address"] = target
		s.exo("m365.exchange_mailbox", otlp.SeverityWarn, a, "mailbox %s forwards mail to %s", m.UPN, target)
		return
	}
	s.exo("m365.exchange_mailbox", otlp.SeverityInfo, a, "mailbox %s: type=UserMailbox audit=true", m.UPN)
}
