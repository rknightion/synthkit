// SPDX-License-Identifier: AGPL-3.0-only

package intuneplatform

// Native instrument descriptions from graph2otel 752c2ae's Intune collectors.
var metricDescriptions = map[string]string{
	"apple_token.days_until_expiry":     "Days until expiry for each Apple MDM integration token (APNS certificate, VPP tokens, DEP onboarding settings); negative once expired.",
	"apple_token.synced_device_count":   "Devices synced through each Apple DEP onboarding setting.",
	"cert_inventory.days_until_expiry":  "Intune fleet device certificates (AllDeviceCertificates export report) by time-until-expiry window and issuing CA.",
	"cert_inventory.state":              "Intune fleet device certificates (AllDeviceCertificates export report) by collapsed certificate status.",
	"certificate.days_until_expiry":     "Intune certificates by time-until-expiry window, issuance state, and certificate profile.",
	"certificate.state.count":           "Intune certificates by collapsed issuance state.",
	"cloud_pki.authorities":             "Intune Cloud PKI certification authorities by type (root/issuing) and status. Per-CA detail — decoded subject and issuer, key platform, CRL and SCEP endpoints — on the intune.cloud_pki_authority log twin.",
	"cloud_pki.days_until_expiry":       "Days until each Intune Cloud PKI certification authority expires, read from the CA's own certificate rather than from a Graph field; negative once expired. When an issuing CA expires every device authenticating with its certificates loses Wi-Fi/VPN/802.1X at once. A CA whose expiry cannot be established emits NO point rather than a fabricated one.",
	"cloud_pki.leaf_certificates":       "Leaf certificates issued by each Intune Cloud PKI certification authority, by status (active/expired/revoked). Which device and user each certificate belongs to is on the intune.cloud_pki_leaf_certificate log twin.",
	"connector.heartbeat_age_seconds":   "Age of the most recent heartbeat/sync across each Intune connector type's instances, in seconds (the most stale instance, not an average).",
	"connector.mtd_platform.total":      "Mobile Threat Defense connector instances by platform and enabled state.",
	"connector.state":                   "Intune connector instances by connector type and state.",
	"epm_denied.denials":                "Intune Endpoint Privilege Management denied elevation count by elevation type; per-denial detail on the intune.epm_denied log twin.",
	"epm_elevation_events.count":        "Intune EPM privilege elevations newly observed, counted by elevation type and result; per-event detail (device, user, file, hash) on the intune.epm_elevation_events log twin.",
	"epm_elevations.count":              "Intune Endpoint Privilege Management elevation count by elevation type (managed vs unmanaged); per-application detail on the intune.epm_elevations log twin.",
	"epm_elevations_by_publisher.count": "Intune Endpoint Privilege Management elevation count by elevation type (managed vs unmanaged), summed across publishers; per-publisher detail on the intune.epm_elevations_by_publisher log twin.",
	"epm_elevations_by_user.count":      "Intune Endpoint Privilege Management elevation count by governance (policy-managed vs unmanaged), summed across users; per-user detail on the intune.epm_elevations_by_user log twin.",
	"rbac.role_assignments":             "Intune role assignments by scope type and whether the role they grant is built-in. scope_type=allDevicesAndLicensedUsers with is_built_in=false is a hand-made role holding tenant-wide device management; is_built_in=unknown means the assignment's role definition could not be resolved. Members and scopes on the intune.role_assignment log twin.",
	"rbac.role_definitions":             "Intune role definitions by built-in flags and @odata.type subtype. Intune keeps its OWN role store, separate from Entra directory roles; both wire built-in flags are emitted because they are separate fields that happen to agree. Per-role detail — name, description, scope tags and the full Microsoft.Intune_* action list — on the intune.role_definition log twin.",
}
