// SPDX-License-Identifier: AGPL-3.0-only

package purview

import (
	"encoding/hex"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

func tenantInventory(world *common.World, now time.Time) Inventory {
	v := Inventory{CaseHealth: true, RetentionEventTypes: []RetentionEventType{}}
	if world == nil || len(world.Users) == 0 {
		return v
	}
	id := func(kind string) string {
		b, _ := hex.DecodeString(fixture.HexID(world.TenantID, 32, "purview", kind))
		b[6], b[8] = b[6]&0x0f|0x80, b[8]&0x3f|0x80
		return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	}
	// Model a small records programme. The pinned policyFiles fixture has
	// tenant-wide bindings and the health collector's examples have a handful
	// of cases with mailbox and personal site holds, independent of headcount.
	changed := now.Truncate(time.Hour).Add(-7 * 24 * time.Hour)
	v.Policies = []Policy{{
		ID: id("policy"), Name: "Document sharing", Mode: "AuditAndNotify", Changed: changed,
		Workloads: []string{"Exchange", "SharePoint"},
		Rules: []Rule{{ID: id("rule"), ManagementID: id("management"), Name: "Notify document owner",
			Enabled: "true", Severity: "Low", Actions: []string{"NotifyUser", "GenerateAlert"}, SensitiveTypeID: id("classification")}},
	}}
	v.SensitivityLabels = []SensitivityLabel{{ID: id("label"), Name: "Internal", Description: "Internal documents and mail", ApplicableTo: "email,file", Priority: 1}}
	v.RetentionLabels = []RetentionLabel{{ID: id("schedule"), Name: "Project records", Behavior: "retain", Action: "delete", Trigger: "dateOfEvent",
		AdminDescription: "Retain after project completion", UserDescription: "Keep completed project records"}}
	v.RetentionEventTypes = []RetentionEventType{{ID: id("event"), Name: "Project completion", Description: "Project has closed"}}
	user := world.Users[0]
	creator := world.Users[len(world.Users)-1].DisplayName
	zero, complete := 0, 100.0
	v.Cases = []Case{
		{ID: id("active"), Name: "Document review", Description: "Review project records", ExternalID: id("reference"), Status: "active", Created: changed,
			Custodians: &zero, NoncustodialSources: &zero,
			Holds: []Hold{{ID: id("hold"), Name: "Project records", Description: "Preserve project files and mail", Enabled: true, Creator: creator, Created: changed, Modified: changed.Add(time.Hour),
				Sources: []Source{
					{ID: id("mailbox"), Name: user.DisplayName, UPN: user.UPN, Status: "applied", Created: changed},
					{ID: id("site"), Name: user.DisplayName, SiteURL: "https://" + world.Domain + "/personal/" + user.ID, Status: "applied", Created: changed.Add(-24 * time.Hour)},
				}}},
			Operations: []Operation{{ID: id("operation"), Action: "holdUpdate", Status: "succeeded", Progress: &complete, Creator: creator, Created: changed.Add(time.Hour), Completed: changed.Add(2 * time.Hour)}}},
		{ID: id("closed"), Name: "Archive review", Status: "closed", Created: changed.Add(-30 * 24 * time.Hour), Closed: changed, Custodians: &zero, NoncustodialSources: &zero},
	}
	return v
}
