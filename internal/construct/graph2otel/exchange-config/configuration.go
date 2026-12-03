// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig

import (
	"strings"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Connector inventory uses one fictional partner distinct from the tenant domain.
func partnerDomain(domain string) string {
	if domain == "example.net" || strings.HasSuffix(domain, ".example.net") {
		return "partner.example.org"
	}
	return "partner.example.net"
}

const (
	// The pinned mapper fixture's custom verified domain is default, not initial.
	isDefault, isInitial = true, false
	domainType           = "Authoritative"
	dkimEnabled          = "true"
	dkimStatus           = "Valid"
	unifiedAuditEnabled  = true
	adminAuditEnabled    = true
)

func (s snapshot) domains() {
	domain := s.World.Domain
	accepted := attrs{
		"domain": domain, "name": domain, "domain_type": domainType,
		"is_default_domain": truth(isDefault), "is_initial_domain": truth(isInitial), "match_subdomains": "false",
		"smtp_dane_status": "Disabled", "authentication_type": "Managed", "externally_managed": "false",
		"pending_removal": "false", "pending_completion": "false", "outbound_only": "false", "email_only": "false",
		"address_book_enabled": "true", "sending_from_domain_disabled": "false", "sending_to_domain_disabled": "false",
		"is_coexistence_domain": "false", "distinguished_name": s.distinguishedName(domain),
	}
	domainFacts := s.facts.AcceptedDomains[domain]
	setText(accepted, "exchange_version", domainFacts.ExchangeVersion)
	setText(accepted, "federated_organization_link", domainFacts.FederatedOrganizationLink)
	s.exo("m365.exchange_accepted_domain", otlp.SeverityInfo, accepted, "accepted domain %q: type=Authoritative default=%t initial=%t", domain, isDefault, isInitial)

	// Selector targets and lengths only; the dates come from the source, not the tick.
	dkim := attrs{
		"domain": domain, "status": dkimStatus, "enabled": dkimEnabled, "is_default": "true", "is_valid": "true",
		"algorithm": "RsaSHA256", "header_canonicalization": "Relaxed", "body_canonicalization": "Relaxed",
		"selector1_cname":    "selector1._domainkey.signing." + domain,
		"selector2_cname":    "selector2._domainkey.signing." + domain,
		"selector1_key_size": float64(2048), "selector2_key_size": float64(2048),
	}
	dkimFacts := s.facts.DKIM[domain]
	setText(dkim, "key_creation_time", dkimFacts.KeyCreationTime)
	setText(dkim, "last_checked", dkimFacts.LastChecked)
	setText(dkim, "rotate_on_date", dkimFacts.RotateOnDate)
	s.exo("m365.exchange_dkim_config", otlp.SeverityInfo, dkim, "DKIM signing enabled for %s: status Valid", domain)
}

func (s snapshot) auditConfig() {
	a := attrs{
		"unified_audit_log_ingestion_enabled": truth(unifiedAuditEnabled), "admin_audit_log_enabled": truth(adminAuditEnabled),
		"test_cmdlet_logging_enabled": "false", "log_level": "None", "admin_audit_log_age_limit": "90.00:00:00",
	}
	setText(a, "unified_audit_log_first_opt_in_date", s.facts.AuditConfig.UnifiedAuditLogFirstOptInDate)
	s.exo("m365.exchange_audit_config", otlp.SeverityInfo, a, "exchange audit config: unified_audit_log_ingestion=true admin_audit_log=true")
}

// These settings are known for this estate. Null or unset settings are not
// turned into additional zero-valued time series.
var orgSettings = [...]struct{ key, value string }{
	{"oauth2_client_profile_enabled", "true"}, {"audit_disabled", "false"},
	{"customer_lockbox_enabled", "false"}, {"ews_enabled", "true"}, {"is_mixed_mode", "false"},
	{"is_dehydrated", "false"}, {"message_recall_enabled", "true"},
}

func (s snapshot) orgConfig() {
	name := s.World.Domain
	a := attrs{"name": name, "id": s.guid("org-config", name), "display_name": s.World.DisplayName,
		"public_folders_enabled": "Local", "activity_based_authentication_timeout_interval": "06:00:00"}
	for _, entry := range orgSettings {
		a[entry.key] = entry.value
	}
	s.exo("m365.exchange_org_config", otlp.SeverityInfo, a, "exchange org config %s: modern_auth=true audit_disabled=false", name)
}

func connectorIdentity(direction string) string { return "Fictional " + direction + " relay" }

// Two routing objects: TLS-protected inbound from the managed relay and a
// staged, disabled outbound connector scoped to the fictional partner.
var connectors = [...]struct {
	direction string
	enabled   bool
}{{"inbound", true}, {"outbound", false}}

func (s snapshot) connectors() {
	partnerDomain := partnerDomain(s.World.Domain)
	for _, connector := range connectors {
		direction := connector.direction
		name := connectorIdentity(direction)
		a := attrs{"name": name, "identity": name, "id": s.guid("connector", direction), "direction": direction,
			"enabled": truth(connector.enabled), "connector_type": "OnPremises", "connector_source": "AdminUI",
			"cloud_services_mail_enabled": "false", "is_valid": "true"}
		if direction == "inbound" {
			a["require_tls"], a["restrict_domains_to_ip_addresses"], a["restrict_domains_to_certificate"] = "true", "true", "false"
			a["sender_domains"], a["sender_ip_addresses"] = "smtp:"+partnerDomain+";1", "192.0.2.12"
			a["treat_messages_as_internal"], a["enhanced_filtering_test_mode"], a["enhanced_filtering_skip_last_ip"] = "false", "false", "false"
			facts := s.facts.InboundConnectors[name]
			facts.ConnectorFacts.project(a)
			setText(a, "tls_sender_certificate_name", facts.TLSSenderCertificateName)
			s.exo("m365.exchange_connector", otlp.SeverityWarn, a, "inbound connector %q is enabled (TLS required) — mail crossing it arrives pre-trusted", name)
		} else {
			a["tls_settings"], a["smart_hosts"], a["recipient_domains"] = "CertificateValidation", "relay."+partnerDomain, partnerDomain
			a["use_mx_record"], a["route_all_messages_via_on_premises"], a["is_transport_rule_scoped"] = "false", "false", "false"
			a["all_accepted_domains"], a["sender_rewriting_enabled"], a["test_mode"], a["is_validated"] = "false", "false", "false", "false"
			a["mta_sts_mode"], a["smtp_dane_mode"] = "Opportunistic", "Opportunistic"
			s.facts.OutboundConnectors[name].project(a)
			s.exo("m365.exchange_connector", otlp.SeverityWarn, a, "outbound connector %q is hand-created and disabled — one toggle from live", name)
		}
	}
}
