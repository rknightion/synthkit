// SPDX-License-Identifier: AGPL-3.0-only

package m365sharepoint

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// SettingsSnapshot holds a decoded SharePoint settings record. Policy limits
// are not per-drive report allocations.
type SettingsSnapshot struct {
	SharingCapability, DomainRestrictionMode                 string
	AllowedDomains, BlockedDomains                           []string
	LegacyAuth, ExternalResharing, RestrictSync, IdleSignout bool
	PersonalStorageMB, SiteStorageMB, RetentionDays          float64
}

// ProjectSettings emits the supplied settings snapshot; it does not schedule a poll.
func ProjectSettings(now time.Time, emitter common.Emitter, snapshot SettingsSnapshot) {
	capability, restriction := snapshot.SharingCapability, snapshot.DomainRestrictionMode
	allowed, blocked := snapshot.AllowedDomains, snapshot.BlockedDomains
	legacyAuth, externalResharing, restrictSync, idleSignout := snapshot.LegacyAuth, snapshot.ExternalResharing, snapshot.RestrictSync, snapshot.IdleSignout
	const prefix = "m365.sharepoint."
	sharing := map[string]any{"sharing_capability": orUnknown(capability), "sharing_domain_restriction_mode": orUnknown(restriction)}
	gauge(now, emitter, prefix+"sharing", "1", "Constant 1 carrying the tenant's external-sharing posture as bounded attributes.", otlp.NumberPoint{Value: 1, Attrs: sharing})
	for _, point := range []struct {
		name, unit, description string
		value                   float64
	}{
		{"legacy_auth_enabled", "1", "1 if legacy authentication protocols are enabled tenant-wide (a security risk), else 0.", indicator(legacyAuth)},
		{"external_resharing_enabled", "1", "1 if external users may re-share content that was shared with them, else 0.", indicator(externalResharing)},
		{"unmanaged_sync_restricted", "1", "1 if the OneDrive sync app is restricted to managed/domain-joined devices, else 0.", indicator(restrictSync)},
		{"idle_session_signout_enabled", "1", "1 if idle-session sign-out is enabled for SharePoint/OneDrive, else 0.", indicator(idleSignout)},
		{"sharing_allowed_domains", "{domain}", "Count of domains on the external-sharing allow list.", float64(len(allowed))},
		{"sharing_blocked_domains", "{domain}", "Count of domains on the external-sharing block list.", float64(len(blocked))},
		{"personal_site_storage_limit_mb", "MB", "Default per-user OneDrive storage limit, in MB.", snapshot.PersonalStorageMB},
		{"site_storage_limit_mb", "MB", "Default per-site SharePoint storage limit, in MB.", snapshot.SiteStorageMB},
		{"deleted_user_retention_days", "d", "Retention period for a deleted user's personal site, in days.", snapshot.RetentionDays},
	} {
		gauge(now, emitter, prefix+point.name, point.unit, point.description, otlp.NumberPoint{Value: point.value})
	}
	// Upstream SetBool emits a string. Its logKV joins slices into a string,
	// not an OTLP array; an empty domain list is omitted from the log.
	attrs := map[string]any{
		"legacy_auth_enabled": strconv.FormatBool(legacyAuth), "external_resharing_enabled": strconv.FormatBool(externalResharing),
		"unmanaged_sync_restricted": strconv.FormatBool(restrictSync), "idle_session_signout_enabled": strconv.FormatBool(idleSignout),
	}
	if capability != "" {
		attrs["sharing_capability"] = capability
	}
	if restriction != "" {
		attrs["sharing_domain_restriction_mode"] = restriction
	}
	if len(allowed) > 0 {
		attrs["sharing_allowed_domains"] = strings.Join(allowed, ",")
	}
	if len(blocked) > 0 {
		attrs["sharing_blocked_domains"] = strings.Join(blocked, ",")
	}
	severity := otlp.SeverityInfo
	if legacyAuth {
		severity = otlp.SeverityWarn
	}
	emitter.Log(common.TransportGraph, otlp.LogRecord{
		EventName: "m365.sharepoint_settings",
		Body:      fmt.Sprintf("SharePoint sharing: %s (domain restriction: %s)", orUnknown(capability), orUnknown(restriction)),
		Severity:  severity,
		Attrs:     attrs,
	})
}

func gauge(now time.Time, emitter common.Emitter, name, unit, description string, points ...otlp.NumberPoint) {
	for i := range points {
		points[i].Time = now
	}
	emitter.Metric(otlp.Metric{
		Name: name, Unit: unit, Description: description, Kind: otlp.MetricGauge,
		Temporality: otlp.TemporalityCumulative, Numbers: points,
	})
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func indicator(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
