// SPDX-License-Identifier: AGPL-3.0-only

package entraapps

import (
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
)

// The census supplies identities only. Model a workflow with delegated mail
// access for its operator and app-only sending for background notifications.
// Other integrations use standard app roles, and each reporting user grants
// basic profile access. Only privileged grants have identifying log twins.
func (s *Snapshot) projectConsent(now time.Time, inv *inventory, shared *directoryfacts.ApplicationInventory, users int) {
	groups := counts{
		{"delegated", "privileged"}:   0,
		{"delegated", "standard"}:     0,
		{"application", "privileged"}: 0,
		{"application", "standard"}:   0,
	}
	resource := shared.Resource
	if len(shared.Applications) > 1 {
		groups[[4]string{"application", "standard"}] = len(shared.Applications) - 1
		groups[[4]string{"delegated", "standard"}] = users
	}
	if len(shared.Applications) > 0 {
		client := shared.Applications[0].Principal
		if client.OwnerUserID != "" {
			groups[[4]string{"delegated", "privileged"}]++
			s.logTwin("entra.consent_grant",
				fmt.Sprintf("high-privilege delegated consent grant: client=%s scope=%q", client.ObjectID, "Mail.Read"),
				map[string]any{
					"id": inv.id("delegated-grant", 0), "consent_type": "delegated", "privilege": "privileged",
					"client_id": string(client.ObjectID), "principal_id": string(client.OwnerUserID),
					"resource_id": string(resource.ObjectID), "scope": "Mail.Read",
				}, true)
		}
		groups[[4]string{"application", "privileged"}]++
		s.logTwin("entra.consent_grant",
			fmt.Sprintf("high-privilege application consent grant: resource=microsoft_graph app_role=Mail.Send principal=%s", client.DisplayName),
			map[string]any{
				"id": inv.id("app-role-assignment", 0), "consent_type": "application", "privilege": "privileged",
				"resource_label": "microsoft_graph", "resource_id": string(resource.ObjectID), "resource_display_name": resource.DisplayName,
				"app_role_id": inv.id("mail-send-role", 0), "app_role": "Mail.Send",
				"principal_id": string(client.ObjectID), "principal_display_name": client.DisplayName, "principal_type": "ServicePrincipal",
			}, true)
	}
	s.gauge(now, "entra.consent.grants.total", "{grant}",
		"Entra OAuth consent grants (delegated permission grants and application role assignments), by consent type and privilege classification.",
		groups.points("consent_type", "privilege"))
}
