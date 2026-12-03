// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig

// Native names, units and gauge kinds from the graph2otel 752c2ae collector signal goldens.
var (
	acceptedDomains      = gaugeDescriptor{"m365.exchange.accepted_domains", "{domain}", "Accepted domains by domain type and default status."}
	auditConfigEnabled   = gaugeDescriptor{"m365.exchange.audit_config.enabled", "{setting}", "Unified and administrator audit log settings as 0 or 1."}
	connectorCounts      = gaugeDescriptor{"m365.exchange.connectors", "{connector}", "Mail-flow connectors by direction and enabled status."}
	connectorsWithoutTLS = gaugeDescriptor{"m365.exchange.connectors.without_tls", "{connector}", "Mail-flow connectors without a TLS requirement, by direction."}
	dkimSigning          = gaugeDescriptor{"m365.exchange.dkim.signing", "{domain}", "Accepted domains by DKIM signing and configuration status."}
	mailboxCounts        = gaugeDescriptor{"m365.exchange.mailboxes", "{mailbox}", "Mailboxes by recipient type, forwarding and audit setting."}
	mailboxSetting       = gaugeDescriptor{"m365.exchange.mailboxes.setting_enabled", "{mailbox}", "Number of mailboxes with each monitored setting enabled."}
	orgSetting           = gaugeDescriptor{"m365.exchange.org_config.setting_enabled", "{setting}", "Known Exchange organisation settings as 0 or 1."}
)
