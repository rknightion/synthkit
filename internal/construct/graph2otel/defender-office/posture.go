// SPDX-License-Identifier: AGPL-3.0-only

package defenderoffice

import (
	"fmt"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type attributes = map[string]any

func gauge(t *common.Tick, name, unit string, points []otlp.NumberPoint) {
	for i := range points {
		points[i].Time = t.Now
	}
	t.Emitter.Metric(otlp.Metric{Name: name, Unit: unit, Kind: otlp.MetricGauge, Numbers: points})
}

func count(attrs attributes, present bool) otlp.NumberPoint {
	p := otlp.NumberPoint{Attrs: attrs}
	if present {
		p.Value = 1
	}
	return p
}

func twin(t *common.Tick, event string, attrs attributes, body string, severity otlp.Severity) {
	t.Emitter.Log(common.TransportExchangeOnline, otlp.LogRecord{EventName: event, Attrs: attrs, Body: body, Severity: severity})
}

func emitPolicies(t *common.Tick) {
	// Model one baseline per policy type. A staged attachment policy has
	// a disabled rule, and the organisation-wide ATP settings have no rule.
	policies := officePolicies()
	var totals, protections, unreferenced, states, conditions, unscoped []otlp.NumberPoint
	// The pinned mapper seeds both states and unscoped counts for every
	// successful rule fetch, including families with no configured rule.
	addState := func(family, state string, wholeTenant bool) {
		for _, label := range []string{"Enabled", "Disabled"} {
			states = append(states, count(attributes{"rule_family": family, "state": label}, state == label))
		}
		unscoped = append(unscoped, count(attributes{"rule_family": family}, wholeTenant))
	}
	for _, family := range []string{"atp_protection", "eop_protection", "atp_built_in", "hosted_outbound_spam"} {
		addState(family, "", false)
	}
	for _, p := range policies {
		t.Source("defender.mdo_policies")
		t.Rows(1)
		p.fields["policy_type"] = p.kind
		p.fields["policy_name"] = p.name
		recommended, _ := p.fields["recommended_policy_type"].(string)
		twin(t, "defender.mdo_policy", p.fields, fmt.Sprintf("mdo %s policy %q (recommended=%s)", p.kind, p.name, recommended), otlp.SeverityInfo)
		totals = append(totals, count(attributes{"policy_type": p.kind}, true))
		for _, key := range p.protections {
			protections = append(protections, count(attributes{"policy_type": p.kind, "protection": key}, true))
		}
		enabled := p.rule != "" && p.rule != "safe_attachment"
		// mdorules independently fetches every policy for the join.
		// Referenced policies are filtered, only unreferenced ones emit.
		t.Source("defender.mdo_rules")
		unreferenced = append(unreferenced, count(attributes{"policy_type": p.kind}, !enabled))
		if !enabled {
			t.Rows(1)
			twin(t, "defender.mdo_unreferenced_policy", attributes{"policy_type": p.kind, "policy_name": p.name},
				fmt.Sprintf("mdo %s policy %q is not referenced by any enabled rule", p.kind, p.name), otlp.SeverityWarn)
		} else if h := t.Polls.Offered(); h != nil {
			h.Filtered++
		}
		if p.rule == "" {
			continue
		}
		state, severity := "Enabled", otlp.SeverityInfo
		if !enabled {
			state, severity = "Disabled", otlp.SeverityWarn
		}
		name := p.name + " rule"
		attrs := attributes{"rule_family": p.rule, "rule_name": name, "policy_name": p.name, "referenced_policies": p.name, "is_valid": "true", "rule_identity": name, "description": "Applies " + p.name, "priority": 0.0, "state": state}
		scoped := p.rule != "teams_protection"
		if scoped {
			attrs["recipient_domain_is"] = t.World.Domain
			conditions = append(conditions, count(attributes{"rule_family": p.rule, "condition": "recipient_domain_is"}, true))
		}
		addState(p.rule, state, enabled && !scoped)
		t.Rows(1)
		twin(t, "defender.mdo_rule", attrs, fmt.Sprintf("mdo %s rule %q: state=%s priority=0", p.rule, name, state), severity)
	}
	gauge(t, "defender.mdo.policies", "{policy}", totals)
	gauge(t, "defender.mdo.protection_enabled", "{policy}", protections)
	gauge(t, "defender.mdo.rules", "{rule}", states)
	gauge(t, "defender.mdo.rules.conditions", "{rule}", conditions)
	gauge(t, "defender.mdo.rules.unscoped", "{rule}", unscoped)
	gauge(t, "defender.mdo.unreferenced_policies", "{policy}", unreferenced)
}

const listEvent = "defender.allow_block_list"

func emitList(t *common.Tick) {
	// A small manually managed tenant list. Keep a standing sender
	// exception, an external spoof block and a weekly rotating IP block.
	const sender = "notices.example.org"
	t.Source(listEvent)
	t.Rows(3)
	twin(t, listEvent, attributes{"list_type": "Sender", "action": "Allow", "list_subtype": "Tenant", "entry_value": sender, "sys_managed": "false", "expiry_bucket": "never"},
		fmt.Sprintf("Sender allow entry %q never expires — a permanent bypass of mail security", sender), otlp.SeverityError)
	twin(t, listEvent, attributes{"list_type": "Spoof", "action": "Block", "spoof_type": "External", "spoofed_user": "example.org", "sending_infrastructure": "example.net"},
		"spoof block: example.org via example.net", otlp.SeverityInfo)
	const week = 7 * 24 * time.Hour
	expiry := t.Now.UTC().Truncate(week).Add(week)
	ip := fmt.Sprintf("192.0.2.%d", 1+(expiry.Unix()/604800%200+200)%200)
	bucket := "lt_7d"
	if expiry.Sub(t.Now) == week {
		bucket = "lt_30d"
	}
	twin(t, listEvent, attributes{"list_type": "IP", "action": "Block", "list_subtype": "Tenant", "entry_value": ip, "sys_managed": "false", "expiry_bucket": bucket, "expiration_date_time": expiry.Format(time.RFC3339)},
		fmt.Sprintf("IP block entry %q: expiry=%s", ip, bucket), otlp.SeverityInfo)
	var entries, permanent, soon, spoof []otlp.NumberPoint
	for _, kind := range []string{"Sender", "Url", "FileHash", "IP"} {
		permanent = append(permanent, count(attributes{"list_type": kind}, kind == "Sender"))
		for _, action := range []string{"Allow", "Block"} {
			blocked := kind == "IP" && action == "Block"
			entries = append(entries, count(attributes{"list_type": kind, "action": action, "list_subtype": "Tenant"}, blocked || kind == "Sender" && action == "Allow"))
			soon = append(soon, count(attributes{"list_type": kind, "action": action}, blocked))
		}
	}
	for _, kind := range []string{"External", "Internal"} {
		for _, action := range []string{"Allow", "Block"} {
			spoof = append(spoof, count(attributes{"spoof_type": kind, "action": action}, kind == "External" && action == "Block"))
		}
	}
	gauge(t, "defender.allow_block_list.entries", "{entry}", entries)
	gauge(t, "defender.allow_block_list.non_expiring_allow", "{entry}", permanent)
	gauge(t, "defender.allow_block_list.expiring_soon", "{entry}", soon)
	gauge(t, "defender.allow_block_list.spoof_entries", "{entry}", spoof)
}

type policy struct {
	kind, name, rule string
	protections      []string
	fields           attributes
}

func officePolicies() []policy {
	return []policy{
		{"hosted_content", "Content baseline", "hosted_content", []string{"zap", "spam_zap", "phish_zap"}, attributes{
			"zap_enabled": "true", "phish_zap_enabled": "true", "spam_zap_enabled": "true", "spam_action": "MoveToJmf",
			"high_confidence_spam_action": "Quarantine", "high_confidence_phish_action": "Quarantine", "phish_spam_action": "Quarantine",
			"bulk_spam_action": "MoveToJmf", "bulk_threshold": 6.0, "quarantine_retention_period": 30.0, "recommended_policy_type": "Standard"}},
		{"malware", "File baseline", "malware", []string{"file_filter", "zap"}, attributes{"file_filter_enabled": "true", "zap_enabled": "true", "file_type_action": "Reject", "is_default": "false"}},
		{"anti_phish", "Sender baseline", "anti_phish", []string{"spoof_intelligence", "mailbox_intelligence"}, attributes{
			"enabled": "true", "spoof_intelligence_enabled": "true", "mailbox_intelligence_enabled": "true", "authentication_fail_action": "MoveToJmf",
			"dmarc_quarantine_action": "Quarantine", "dmarc_reject_action": "Reject", "honor_dmarc_policy": "true", "phish_threshold_level": 3.0,
			"mailbox_intelligence_protection_action": "MoveToJmf", "enable_targeted_domains_protection": "true", "enable_targeted_user_protection": "true",
			"targeted_domain_protection_action": "Quarantine", "targeted_user_protection_action": "Quarantine"}},
		{"safe_links", "Link baseline", "safe_links", []string{"safe_links_email", "safe_links_teams", "scan_urls"}, attributes{
			"safe_links_email_enabled": "true", "safe_links_office_enabled": "true", "safe_links_teams_enabled": "true", "scan_urls_enabled": "true",
			"allow_click_through": "false", "enable_for_internal_senders": "true", "deliver_message_after_scan": "true"}},
		{"safe_attachments", "Attachment pilot", "safe_attachment", []string{"safe_attachments"}, attributes{"safe_attachments_enabled": "true", "safe_attachment_action": "Block"}},
		{"atp_o365", "Document baseline", "", []string{"safe_docs"}, attributes{"safe_docs_enabled": "true", "allow_safe_docs_open": "false", "enable_atp_for_spo_teams_odb": "true"}},
		{"teams_protection", "Channel baseline", "teams_protection", []string{"zap"}, attributes{"zap_enabled": "true"}},
	}
}
