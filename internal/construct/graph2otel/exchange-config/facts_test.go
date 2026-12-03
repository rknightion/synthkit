// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig_test

import (
	"reflect"
	"testing"
	"time"

	exchange "github.com/rknightion/synthkit/internal/construct/graph2otel/exchange-config"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestInventoryFactsSourceOwnership(t *testing.T) {
	w := tenant(t, 2)
	base := project(w, start)
	const (
		accepted = "m365.exchange_accepted_domain"
		dkim     = "m365.exchange_dkim_config"
		audit    = "m365.exchange_audit_config"
		conn     = "m365.exchange_connector"
		mailbox  = "m365.exchange_mailbox"
		// Explicit fictional source inputs; none is derived from the sample tick.
		created = "2025-01-01T09:00:00.0000000Z"
		changed = "2025-02-01T09:00:00.0000000Z"
		checked = "2025-01-02T12:30:00.0000000"
		version = "Fictional object version"
	)
	inbound := "Fictional inbound relay"
	outbound := "Fictional outbound relay"
	facts := exchange.InventoryFacts{
		TenantID: w.TenantID,
		AcceptedDomains: map[string]exchange.AcceptedDomainFacts{
			w.Domain: {ExchangeVersion: version, FederatedOrganizationLink: "Fictional federation"},
		},
		DKIM: map[string]exchange.DKIMFacts{
			w.Domain: {KeyCreationTime: created, LastChecked: changed, RotateOnDate: changed},
		},
		AuditConfig: exchange.AuditConfigFacts{UnifiedAuditLogFirstOptInDate: created},
		InboundConnectors: map[string]exchange.InboundConnectorFacts{
			inbound: {ConnectorFacts: exchange.ConnectorFacts{Comment: "Fictional inbound note", WhenCreatedUTC: created}, TLSSenderCertificateName: "relay.example.net"},
		},
		OutboundConnectors: map[string]exchange.OutboundConnectorFacts{
			outbound: {
				ConnectorFacts:          exchange.ConnectorFacts{WhenChangedUTC: changed},
				LastValidationTimestamp: checked,
				ValidationRecipients:    []string{"validation@example.org", "", "check@example.org"},
			},
		},
		Mailboxes: map[string]exchange.MailboxFacts{
			w.Users[0].ID: {
				IssueWarningQuota: "8 GB (8,589,934,592 bytes)", MailboxPlan: "Fictional plan",
				ProhibitSendQuota: "9 GB (9,663,676,416 bytes)", ProhibitSendReceiveQuota: "10 GB (10,737,418,240 bytes)",
				WhenMailboxCreated: "2025-01-01T09:00:00.0000000+00:00",
			},
		},
	}
	want := map[string][]map[string]string{
		accepted: {{"exchange_version": version, "federated_organization_link": "Fictional federation"}},
		dkim:     {{"key_creation_time": created, "last_checked": changed, "rotate_on_date": changed}},
		audit:    {{"unified_audit_log_first_opt_in_date": created}},
		conn: {
			{"comment": "Fictional inbound note", "when_created": created, "tls_sender_certificate_name": "relay.example.net"},
			{"when_changed": changed, "last_validation_timestamp": checked, "validation_recipients": "validation@example.org,check@example.org"},
		},
		mailbox: {{
			"issue_warning_quota": "8 GB (8,589,934,592 bytes)", "mailbox_plan": "Fictional plan",
			"prohibit_send_quota": "9 GB (9,663,676,416 bytes)", "prohibit_send_receive_quota": "10 GB (10,737,418,240 bytes)",
			"when_mailbox_created": "2025-01-01T09:00:00.0000000+00:00",
		}, nil},
	}
	run := func(f exchange.InventoryFacts, now time.Time) *batch {
		b := &batch{metrics: map[string]otlp.Metric{}, logs: map[string][]otlp.LogRecord{}, transports: map[string]common.Transport{}}
		exchange.ProjectInventoryWithFacts(&common.Tick{World: w, Now: now, Emitter: b}, f)
		return b
	}
	for _, now := range []time.Time{start, start.Add(25 * time.Hour)} {
		b := run(facts, now)
		for event, rows := range want {
			if len(b.logs[event]) != len(rows) {
				t.Fatalf("%s: got %d rows, want %d", event, len(b.logs[event]), len(rows))
			}
			for i, attrs := range rows {
				for key, value := range attrs {
					if got := b.logs[event][i].Attrs[key]; got != value {
						t.Errorf("%s[%d].%s: got %#v (%T), want string %q", event, i, key, got, got, value)
					}
					delete(b.logs[event][i].Attrs, key)
				}
			}
		}
		// After stripping exactly the additions, all existing products and clocks
		// are unchanged. This also catches a field copied to the other direction
		// or mailbox, optional empty strings, and any inferred audit activity.
		if !reflect.DeepEqual(b, project(w, now)) {
			t.Fatal("facts changed existing products or leaked outside their source row")
		}
	}

	wrongTenant := facts
	wrongTenant.TenantID = "fictional-other-tenant"
	unmatched := exchange.InventoryFacts{
		TenantID:           w.TenantID,
		AcceptedDomains:    map[string]exchange.AcceptedDomainFacts{"unmatched.example.org": facts.AcceptedDomains[w.Domain]},
		DKIM:               map[string]exchange.DKIMFacts{"unmatched.example.org": facts.DKIM[w.Domain]},
		InboundConnectors:  map[string]exchange.InboundConnectorFacts{outbound: facts.InboundConnectors[inbound]},
		OutboundConnectors: map[string]exchange.OutboundConnectorFacts{inbound: facts.OutboundConnectors[outbound]},
		Mailboxes:          map[string]exchange.MailboxFacts{"fictional-unknown-id": facts.Mailboxes[w.Users[0].ID]},
	}
	for name, f := range map[string]exchange.InventoryFacts{
		"no facts": {}, "other tenant": wrongTenant, "unmatched and wrong direction": unmatched,
		"empty outbound list": {TenantID: w.TenantID, OutboundConnectors: map[string]exchange.OutboundConnectorFacts{
			outbound: {ValidationRecipients: []string{""}},
		}},
	} {
		if !reflect.DeepEqual(run(f, start), base) {
			t.Errorf("%s: expected exactly the unbound inventory", name)
		}
	}
}
