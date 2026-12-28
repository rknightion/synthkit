// SPDX-License-Identifier: AGPL-3.0-only

package m365sharepoint

import (
	"time"

	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Limits and retention follow the pinned sharepointsettings fixture. The
// fictional tenant restricts external sharing to a single partner domain.
func policy() SettingsSnapshot {
	return SettingsSnapshot{
		SharingCapability: "externalUserSharingOnly", DomainRestrictionMode: "allowList",
		AllowedDomains: []string{"partner.example.org"}, RestrictSync: true, IdleSignout: true,
		PersonalStorageMB: 1048576, SiteStorageMB: 26214400, RetentionDays: 30,
	}
}

func usage(world *common.World, now time.Time) StorageSnapshot {
	// As in the pinned storage detail reports, sites see a shared 25 TiB
	// ceiling and each personal drive gets a separate 1 TiB allocation.
	const mib = 1 << 20
	const pooled = 25 << 40
	const personal = 1 << 40
	date := now.UTC().AddDate(0, 0, -2).Format(time.DateOnly)
	var report StorageSnapshot
	var sharedBytes, personalBytes float64
	owners := make(map[string]common.User)
	for i, u := range world.Users {
		if _, found := owners[u.SiteID]; !found {
			owners[u.SiteID] = u
		}
		// A working set of office documents averaging 2 MiB each, with
		// roughly one in twenty files touched during the report week.
		files := float64(500 + i%25*100)
		used := files * 2 * mib
		personalBytes += used
		report.OneDrive = append(report.OneDrive, DriveRow{
			SiteID:           fixture.NodeUID(world.TenantID, "onedrive", u.ID),
			SiteURL:          "https://" + world.Domain + "/personal/" + u.ID,
			OwnerDisplayName: u.DisplayName, OwnerPrincipalName: u.UPN,
			LastActivityDate: date, FileCount: files, ActiveFileCount: new(files / 20),
			UsedBytes: used, AllocatedBytes: personal,
		})
	}
	for _, site := range world.Sites {
		// One group library per occupied office, owned by its first member.
		owner, ok := owners[site.ID]
		if !ok {
			continue
		}
		// A shared archive of 5,000 documents at the same average size.
		const files = 5000.0
		const used = files * 2 * mib
		sharedBytes += used
		report.SharePoint = append(report.SharePoint, DriveRow{
			SiteID: site.ID, SiteURL: "https://" + world.Domain + "/sites/" + site.ID,
			OwnerDisplayName: owner.DisplayName, OwnerPrincipalName: owner.UPN,
			RootWebTemplate: "Group", LastActivityDate: date,
			FileCount: files, ActiveFileCount: new(files / 20), UsedBytes: used, AllocatedBytes: pooled,
		})
	}
	// Model complete tenant and detail reports from the same inventory.
	// Header-only reports have no tenant measurement.
	if len(report.OneDrive) > 0 {
		report.OneDriveUsed = &personalBytes
	}
	if len(report.SharePoint) > 0 {
		report.SharePointUsed = &sharedBytes
	}
	return report
}
