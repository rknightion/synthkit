// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig

import (
	"crypto/sha256"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// fictionalInventory is the tenant's standing Exchange configuration history,
// not a history of collection or audit activity. Its calendar and object dates
// are assigned once, independently of when the runner first samples the tenant.
func fictionalInventory(world *common.World) InventoryFacts {
	const (
		utcDate    = "2006-01-02T15:04:05.0000000Z"
		localDate  = "2006-01-02T15:04:05.0000000"
		offsetDate = "2006-01-02T15:04:05.0000000-07:00"
		version    = "15.2.0.0"
	)
	commissioned := commissioningDate(world)
	date := func(days int, layout string) string { return commissioned.AddDate(0, 0, days).Format(layout) }
	facts := InventoryFacts{
		TenantID: world.TenantID,
		AcceptedDomains: map[string]AcceptedDomainFacts{
			world.Domain: {ExchangeVersion: "0.21 (" + version + ")", FederatedOrganizationLink: "Federation-" + world.Domain},
		},
		// First opt-in is an explicit milestone in this fictional deployment.
		// It is not set from the current audit-enabled flag or a logged action.
		AuditConfig: AuditConfigFacts{UnifiedAuditLogFirstOptInDate: date(2, utcDate)},
		DKIM: map[string]DKIMFacts{
			world.Domain: {KeyCreationTime: date(7, utcDate), LastChecked: date(9, utcDate), RotateOnDate: date(180, utcDate)},
		},
		InboundConnectors: map[string]InboundConnectorFacts{
			connectorIdentity("inbound"): {
				ConnectorFacts:           ConnectorFacts{Comment: "Managed partner relay", WhenCreatedUTC: date(12, utcDate), WhenChangedUTC: date(14, utcDate)},
				TLSSenderCertificateName: "relay." + partnerDomain(world.Domain),
			},
		},
		OutboundConnectors: map[string]OutboundConnectorFacts{
			connectorIdentity("outbound"): {
				ConnectorFacts:          ConnectorFacts{Comment: "Staged partner relay", WhenCreatedUTC: date(21, utcDate), WhenChangedUTC: date(25, utcDate)},
				LastValidationTimestamp: date(23, localDate),
				ValidationRecipients:    []string{"relay-validation@" + world.Domain},
			},
		},
		Mailboxes: make(map[string]MailboxFacts, len(world.Users)),
	}
	plan := "ExchangeOnlineEnterprise-" + inventoryGUID(world.TenantID, "mailbox-plan", "enterprise")
	for i, user := range world.Users {
		cohort := sha256.Sum256([]byte(user.ID + "/exchange/mailbox-provisioning"))
		mailbox := MailboxFacts{
			IssueWarningQuota:        "48 GB (51,539,607,552 bytes)",
			ProhibitSendQuota:        "49 GB (52,613,349,376 bytes)",
			ProhibitSendReceiveQuota: "52 GB (55,834,574,848 bytes)",
			WhenMailboxCreated:       date(30+int(cohort[0])%60, offsetDate),
		}
		// The initial migration mailbox has explicit quotas but no assigned plan.
		// The rest were provisioned against the tenant's enterprise plan.
		if i == 0 {
			mailbox.WhenMailboxCreated = date(28, offsetDate)
		} else {
			mailbox.MailboxPlan = plan
		}
		facts.Mailboxes[user.ID] = mailbox
	}
	return facts
}

func commissioningDate(world *common.World) time.Time {
	day := sha256.Sum256([]byte(world.TenantID + "/exchange/configuration-history"))
	return time.Date(2024, 1, 1, 9, 0, 0, 0, time.UTC).AddDate(0, 0, int(day[0]))
}
