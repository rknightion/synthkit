// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig

import (
	"fmt"
	"strconv"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// The migration account retains a single audit exception. The default
// connection filter permits one partner relay and blocks a small deny feed.
// The pinned mapper truncates each array at 100, retaining its actual size.
const blockCount = 120

func (s snapshot) policyLogs() {
	date := func(days int) string {
		return commissioningDate(s.World).AddDate(0, 0, days).Format("2006-01-02T15:04:05.0000000Z")
	}
	changed := date(14)
	object := func(kind, name string) attrs {
		id := s.guid(kind, name)
		return attrs{"name": name, "identity": name, "id": name, "guid": id, "exchange_object_id": id,
			"organization_id": s.World.TenantID, "is_valid": "true", "distinguished_name": s.distinguishedName(name), "when_changed_utc": changed}
	}
	if len(s.World.Users) > 0 {
		u := s.World.Users[0]
		a := object("audit-bypass", u.UPN)
		a["guid"], a["exchange_object_id"] = s.guid("mailbox", u.ID), u.ID
		a["object_class"] = []string{"top", "person", "organizationalPerson", "user"}
		a["when_changed_utc"] = date(28)
		s.exo("m365.exchange_audit_bypass", otlp.SeverityWarn, a, "mailbox audit bypass ENABLED for %q (identity=%s): this mailbox produces no mailbox audit records", u.UPN, u.UPN)
	}
	filter := object("connection-filter", "Default")
	filter["admin_display_name"], filter["directory_based_edge_block_mode"] = "Partner relay", "Default"
	filter["is_default"], filter["enable_safe_list"] = "true", "false"
	filter["ip_allow_list"], filter["ip_allow_list_count"] = []string{"192.0.2.10"}, "1"
	blocked := make([]string, 100)
	for i := range blocked {
		blocked[i] = fmt.Sprintf("198.51.100.%d", i+1)
	}
	filter["ip_block_list"], filter["ip_block_list_count"], filter["arrays_truncated"] = blocked, strconv.Itoa(blockCount), true
	s.exo("m365.exchange_connection_filter_policy", otlp.SeverityInfo, filter, "connection filter policy %q: default=true allow=1 block=%d safe_list=false", "Default", blockCount)

	spam := object("outbound-spam", "Default")
	spam["admin_display_name"], spam["config_type"] = "Outbound notifications", "HostedOutboundSpamFilterPolicy"
	spam["is_default"], spam["enabled"], spam["recommended_policy_type"] = "true", "true", "Custom"
	spam["action_when_threshold_reached"], spam["auto_forwarding_mode"] = "BlockUserForToday", "Off"
	spam["bcc_suspicious_outbound_mail"], spam["notify_outbound_spam"] = "true", "true"
	spam["bcc_suspicious_outbound_additional_recipients"] = []string{"archive@" + s.World.Domain}
	spam["notify_outbound_spam_recipients"] = []string{"operations@" + s.World.Domain}
	for _, limit := range limits {
		spam["recipient_limit_"+limit.key] = float64(limit.value)
	}
	s.exo("m365.exchange_outbound_spam_policy", otlp.SeverityInfo, spam, "outbound spam policy %q: default=true enabled=true auto_forwarding=Off", "Default")

	remote := attrs{"name": "Default", "domain": "*", "id": s.guid("remote-domain", "*"), "auto_forward_enabled": "false",
		"auto_reply_enabled": "true", "allowed_oof_type": "External", "is_internal": "false", "target_delivery_domain": "false",
		"delivery_report_enabled": "true", "ndr_enabled": "true", "ndr_diagnostic_info_enabled": "true", "meeting_forward_notification_enabled": "false",
		"trusted_mail_inbound_enabled": "false", "trusted_mail_outbound_enabled": "false", "display_sender_name": "true", "use_simple_display_name": "false",
		"content_type": "MimeHtmlText", "character_set": "iso-8859-1", "non_mime_character_set": "iso-8859-1", "line_wrap_size": "Unlimited",
		"is_valid": "true", "tnef_enabled": "false", "when_changed": changed, "when_created": date(1)}
	s.exo("m365.exchange_remote_domain", otlp.SeverityInfo, remote, "remote domain %q: auto_forward=false oof=External", "*")
	s.transportRules(changed)
}

// Default thresholds model the limits of the pin's restricted outbound policy.
var limits = []struct {
	key   string
	value int
}{{"external_per_hour", 500}, {"internal_per_hour", 1000}, {"per_day", 2000}}

// An external subject tag is live. Two internal delivery changes are staged.
func (s snapshot) transportRules(changed string) {
	for i, name := range []string{"Mark external mail", "Archive copy", "Route to review"} {
		actor := "operations@" + s.World.Domain
		a := attrs{"id": s.guid("transport-rule", name), "name": name, "priority": float64(i), "description": name,
			"created_by": actor, "last_modified_by": actor, "manually_modified": "false", "when_changed": changed,
			"rule_mode": "Enforce", "rule_error_action": "Ignore", "sender_address_location": "HeaderOrEnvelope",
			"condition_types": "FromScopePredicate", "from_scope": "NotInOrganization", "is_valid": "true", "delete_message": "false",
			"quarantine": "false", "stop_rule_processing": "false", "redirects_mail": truth(i != 0)}
		if i == 0 {
			a["state"], a["prepend_subject"], a["set_audit_severity"] = "Enabled", "EXTERNAL: ", "Medium"
			a["action_types"] = "PrependSubjectAction,SetAuditSeverityAction"
			s.exo("m365.exchange_transport_rule", otlp.SeverityInfo, a, "transport rule %q: state=Enabled mode=Enforce", name)
			continue
		}
		a["state"] = "Disabled"
		target := "archive@" + s.World.Domain
		if i == 1 {
			a["blind_copy_to"] = target
		} else {
			target = "review@" + s.World.Domain
			a["redirect_message_to"], a["apply_rights_protection_template"] = target, "Encrypt"
			a["action_types"] = "RightsProtectMessageAction"
		}
		s.exo("m365.exchange_transport_rule", otlp.SeverityWarn, a, "transport rule %q (disabled) diverts mail to %s", name, target)
	}
}
