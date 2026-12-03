// SPDX-License-Identifier: AGPL-3.0-only

package m365sharepoint

import (
	"fmt"
	"strconv"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	sharepoint = "sharepoint"
	onedrive   = "onedrive"
)

const (
	normal = iota
	nearing
	critical
	exceeded
	unknown
)

var states = [...]string{"normal", "nearing", "critical", "exceeded", "unknown"}

// StorageSnapshot is a collected D7 report batch. Missing tenant usage is nil;
// it must not be inferred from a possibly incomplete detail report. Call the
// projector only for a collected batch, not when all source reports failed.
type StorageSnapshot struct {
	SharePointUsed, OneDriveUsed *float64
	SharePoint, OneDrive         []DriveRow
	NamesConcealed               bool
}

// DriveRow holds decoded detail fields. Absent strings remain empty. Missing
// allocation has the source's numeric zero representation, not a known quota.
// ActiveFileCount distinguishes an absent column from a reported zero.
type DriveRow struct {
	SiteID, SiteURL, OwnerDisplayName, OwnerPrincipalName string
	LastActivityDate, RootWebTemplate                     string
	IsDeleted                                             bool
	UsedBytes, AllocatedBytes, FileCount                  float64
	ActiveFileCount                                       *float64
}

// ProjectStorage emits two drive classes from supplied report facts without
// fetching, scheduling or filling in missing owners or allocations.
func ProjectStorage(now time.Time, emitter common.Emitter, snapshot StorageSnapshot) {
	var used, total, drives []otlp.NumberPoint
	for _, report := range []struct {
		kind string
		used *float64
		rows []DriveRow
	}{{sharepoint, snapshot.SharePointUsed, snapshot.SharePoint}, {onedrive, snapshot.OneDriveUsed, snapshot.OneDrive}} {
		attrs := map[string]any{"drive_type": report.kind}
		if report.used != nil {
			used = append(used, otlp.NumberPoint{Value: *report.used, Attrs: attrs})
		}
		var allocated float64
		var counts [len(states)]float64
		for _, row := range report.rows {
			counts[emitDrive(emitter, report.kind, row, snapshot.NamesConcealed)]++
			if row.AllocatedBytes > 0 {
				if report.kind == sharepoint {
					allocated = max(allocated, row.AllocatedBytes)
				} else {
					allocated += row.AllocatedBytes
				}
			}
		}
		if allocated > 0 {
			total = append(total, otlp.NumberPoint{Value: allocated, Attrs: attrs})
		}
		for i, state := range states {
			drives = append(drives, otlp.NumberPoint{Value: counts[i], Attrs: map[string]any{
				"drive_type": report.kind, "quota_state": state,
			}})
		}
	}
	if len(used) > 0 {
		gauge(now, emitter, "m365.storage.used_bytes", "By", "Tenant SharePoint storage used, in bytes.", used...)
	}
	if len(total) > 0 {
		gauge(now, emitter, "m365.storage.total_bytes", "By", "Tenant SharePoint storage quota (pooled ceiling), in bytes.", total...)
	}
	gauge(now, emitter, "m365.storage.drives.total", "{drive}", "Count of drives per derived quota state (normal <75% used, nearing >=75%, critical >=90%, exceeded >=100%).", drives...)
}

func emitDrive(emitter common.Emitter, kind string, row DriveRow, concealed bool) int {
	used, quota := row.UsedBytes, row.AllocatedBytes
	state := quotaState(used, quota)
	attrs := map[string]any{
		"drive_type": kind, "quota_state": states[state],
		"is_deleted": strconv.FormatBool(row.IsDeleted), "names_concealed": strconv.FormatBool(concealed),
		"file_count": row.FileCount, "storage_used_bytes": used, "storage_allocated_bytes": quota,
	}
	for key, value := range map[string]string{
		"site_id": row.SiteID, "site_url": row.SiteURL,
		"owner_display_name": row.OwnerDisplayName, "owner_principal_name": row.OwnerPrincipalName,
		"last_activity_date": row.LastActivityDate,
	} {
		if value != "" {
			attrs[key] = value
		}
	}
	if kind == sharepoint && row.RootWebTemplate != "" {
		attrs["root_web_template"] = row.RootWebTemplate
	}
	if row.ActiveFileCount != nil {
		attrs["active_file_count"] = *row.ActiveFileCount
	}
	if quota > 0 {
		attrs["storage_remaining_bytes"] = max(0, quota-used)
	}
	severity := otlp.SeverityInfo
	switch state {
	case critical:
		severity = otlp.SeverityWarn
	case exceeded:
		severity = otlp.SeverityError
	}
	emitter.Log(common.TransportGraph, otlp.LogRecord{
		EventName: "m365.drive_storage", Severity: severity,
		Body:  fmt.Sprintf("%s drive storage: %s (%s used of %s)", kind, states[state], humanBytes(used), humanBytes(quota)),
		Attrs: attrs,
	})
	return state
}

func quotaState(used, allocated float64) int {
	if allocated <= 0 {
		return unknown
	}
	switch ratio := used / allocated; {
	case ratio >= 1:
		return exceeded
	case ratio >= 0.90:
		return critical
	case ratio >= 0.75:
		return nearing
	default:
		return normal
	}
}

func humanBytes(bytes float64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%.0f B", bytes)
	}
	var unit byte
	for _, unit = range []byte("KMGTP") {
		bytes /= 1024
		if bytes < 1024 {
			break
		}
	}
	return fmt.Sprintf("%.1f %ciB", bytes, unit)
}
