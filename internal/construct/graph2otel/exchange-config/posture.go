// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig

import (
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func postureGauges(world *common.World, covered []mailbox) []otlp.Metric {
	var metrics gaugeSet
	add := metrics.add
	total := len(world.Users)
	add(gaugeDescriptor{"m365.exchange.audit_bypass.enabled_count", "{association}", "Enabled mailbox audit bypass associations."}, pt(bit(total > 0), nil))
	add(gaugeDescriptor{"m365.exchange.audit_bypass.examined", "{association}", "Classified mailbox audit bypass associations."}, pt(total, nil))
	add(gaugeDescriptor{"m365.exchange.connection_filter.policies", "{policy}", "Connection filters by default and safe list status."}, pt(1, attrs{"is_default": "true", "enable_safe_list": "false"}))
	add(gaugeDescriptor{"m365.exchange.connection_filter.ip_allow_list_length", "{ip}", "Default filter IP allow list size."}, pt(1, nil))
	add(gaugeDescriptor{"m365.exchange.connection_filter.ip_block_list_length", "{ip}", "Default filter IP block list size."}, pt(blockCount, nil))
	add(gaugeDescriptor{"m365.exchange.outbound_spam.policies", "{policy}", "Outbound spam policies by default and enabled status."}, pt(1, attrs{"is_default": "true", "enabled": "true"}))
	var thresholds []otlp.NumberPoint
	for _, limit := range limits {
		thresholds = append(thresholds, pt(limit.value, attrs{"limit": limit.key}))
	}
	add(gaugeDescriptor{"m365.exchange.outbound_spam.recipient_limit", "{recipient}", "Default outbound spam policy recipient limits."}, thresholds...)
	add(gaugeDescriptor{"m365.exchange.remote_domains", "{domain}", "Remote domains by automatic forwarding status."}, pt(1, attrs{"auto_forward_enabled": "false"}), pt(0, attrs{"auto_forward_enabled": "true"}))
	rules, redirects := buckets("state", "rule_mode"), buckets("state")
	for _, state := range []string{"Enabled", "Disabled"} {
		rules.add(0, state, "Audit")
		rules.add(0, state, "AuditAndNotify")
		rules.add(0, state, "Enforce")
		redirects.add(0, state)
	}
	rules.add(1, "Enabled", "Enforce")
	rules.add(2, "Disabled", "Enforce")
	redirects.add(2, "Disabled")
	add(gaugeDescriptor{"m365.exchange.transport_rules", "{rule}", "Transport rules by state and mode."}, rules.points()...)
	add(gaugeDescriptor{"m365.exchange.transport_rules.redirecting", "{rule}", "Transport rules diverting mail by state."}, redirects.points()...)

	for _, prefix := range []string{"m365.inbox_rules", "m365.mailbox.delegation"} {
		add(gaugeDescriptor{prefix + ".mailboxes_total", "{mailbox}", "Total Exchange mailbox population."}, pt(total, nil))
		add(gaugeDescriptor{prefix + ".mailboxes_covered", "{mailbox}", "Mailboxes polled this cycle."}, pt(len(covered), nil))
	}
	assignments := buckets("kind", "trustee_kind", "is_inherited")
	inbox := buckets("enabled", "has_forwarding", "delete_message")
	for i := range covered {
		if hasRule(i) {
			inbox.add(1, "true", truth(routesNotices(i, len(covered))), "false")
		}
		// SendAs rows omit IsInherited. Both implicit self grants count but produce no twin.
		assignments.add(1, "full_access", "self", "false")
		assignments.add(1, "send_as", "self", "unknown")
		if hasDeputy(i, len(covered)) {
			assignments.add(1, "full_access", "delegated", "false")
			assignments.add(1, "send_as", "delegated", "unknown")
		}
	}
	add(gaugeDescriptor{"m365.inbox_rules.rules", "{rule}", "Inbox rules by enabled, forwarding and deletion settings."}, inbox.points()...)
	add(gaugeDescriptor{"m365.mailbox.delegation.assignments", "{assignment}", "Mailbox permissions by kind, trustee and inheritance."}, assignments.points()...)

	if total > 0 {
		quota := buckets("quota_state")
		for _, state := range []string{"under_limit", "warning_issued", "send_prohibited", "send_receive_prohibited", "indeterminate"} {
			quota.add(0, state)
		}
		var bytes int64
		for i, u := range world.Users {
			used, state := storage(mailbox{u, i + 1})
			bytes += used
			quota.add(1, state)
		}
		add(gaugeDescriptor{"m365.mailbox_usage.quota_status.mailboxes", "{mailbox}", "Mailboxes by quota status."}, quota.points()...)
		add(gaugeDescriptor{"m365.mailbox_usage.storage_used_bytes", "By", "Tenant-wide Exchange mailbox storage used, in bytes."}, otlp.NumberPoint{Value: float64(bytes)})
	}
	return metrics
}
