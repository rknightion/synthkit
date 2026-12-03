// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig

import (
	"strings"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// InventoryFacts holds optional Exchange Online details owned by source rows for
// one tenant. It only enriches existing rows. The caller supplies the facts;
// a zero value is unobserved, not a claim that a setting or action is absent.
// Date and quota strings retain their source form, not the projection clock.
// AcceptedDomains and DKIM use the domain, connectors use their source Identity,
// and Mailboxes uses Get-Mailbox's ExternalDirectoryObjectId. AuditConfig is
// the tenant singleton from Get-AdminAuditLogConfig.
type InventoryFacts struct {
	TenantID           string
	AcceptedDomains    map[string]AcceptedDomainFacts
	DKIM               map[string]DKIMFacts
	AuditConfig        AuditConfigFacts
	InboundConnectors  map[string]InboundConnectorFacts
	OutboundConnectors map[string]OutboundConnectorFacts
	Mailboxes          map[string]MailboxFacts
}

// AcceptedDomainFacts holds optional properties of one accepted domain.
type AcceptedDomainFacts struct {
	ExchangeVersion           string
	FederatedOrganizationLink string
}

// DKIMFacts holds date properties of one domain's signing configuration.
type DKIMFacts struct {
	KeyCreationTime string
	LastChecked     string
	RotateOnDate    string
}

// AuditConfigFacts describes audit configuration, not an audit event.
type AuditConfigFacts struct {
	UnifiedAuditLogFirstOptInDate string
}

// ConnectorFacts holds properties shared by inbound and outbound connector rows.
type ConnectorFacts struct {
	Comment        string
	WhenChangedUTC string
	WhenCreatedUTC string
}

// InboundConnectorFacts comes from Get-InboundConnector, keyed by Identity.
type InboundConnectorFacts struct {
	ConnectorFacts
	TLSSenderCertificateName string
}

// OutboundConnectorFacts comes from Get-OutboundConnector, keyed by Identity.
type OutboundConnectorFacts struct {
	ConnectorFacts
	LastValidationTimestamp string
	ValidationRecipients    []string
}

// MailboxFacts holds assigned plan, formatted quotas and creation metadata of a mailbox.
type MailboxFacts struct {
	IssueWarningQuota        string
	MailboxPlan              string
	ProhibitSendQuota        string
	ProhibitSendReceiveQuota string
	WhenMailboxCreated       string
}

// ProjectInventoryWithFacts projects the existing inventory with a matching
// tenant's supplied Exchange details. It never registers or schedules collectors.
func ProjectInventoryWithFacts(tick *common.Tick, facts InventoryFacts) {
	projectInventoryLogs(tick, facts)
	observeInventory(tick, inventoryGauges(tick.World))
}

func projectInventoryLogs(tick *common.Tick, facts InventoryFacts) {
	if facts.TenantID == "" || facts.TenantID != tick.World.TenantID {
		facts = InventoryFacts{}
	}
	s := snapshot{Tick: tick, facts: facts}
	s.domains()
	s.auditConfig()
	s.connectors()
	s.orgConfig()
	for i, user := range s.World.Users {
		s.mailboxTwin(mailbox{user, i + 1})
	}
}

func setText(a attrs, key, value string) {
	if value != "" {
		a[key] = value
	}
}

func (f ConnectorFacts) project(a attrs) {
	setText(a, "comment", f.Comment)
	setText(a, "when_changed", f.WhenChangedUTC)
	setText(a, "when_created", f.WhenCreatedUTC)
}

func (f OutboundConnectorFacts) project(a attrs) {
	f.ConnectorFacts.project(a)
	setText(a, "last_validation_timestamp", f.LastValidationTimestamp)
	var recipients []string
	for _, recipient := range f.ValidationRecipients {
		if recipient != "" {
			recipients = append(recipients, recipient)
		}
	}
	setText(a, "validation_recipients", strings.Join(recipients, ","))
}
