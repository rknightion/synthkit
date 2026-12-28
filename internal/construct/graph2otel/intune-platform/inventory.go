// SPDX-License-Identifier: AGPL-3.0-only

package intuneplatform

import (
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func (m *platform) appleTokens(p poll) {
	// One tenant integration per Apple service, with staggered annual renewals.
	// DEP models one enrolled device per ten users, with a minimum of one.
	p.Rows(3)
	const dep = "Fictional Device Enrolment"
	p.gauge("apple_token.days_until_expiry", "d",
		point(m.start.Add(110*day).Sub(p.Now).Hours()/24, map[string]any{"type": "apns", "state": "unknown"}),
		point(m.start.Add(60*day).Sub(p.Now).Hours()/24, map[string]any{"type": "vpp", "state": "valid", "token_name": "Fictional App Licences"}),
		point(m.start.Add(25*day).Sub(p.Now).Hours()/24, map[string]any{"type": "dep", "state": "ok", "token_name": dep}),
	)
	p.gauge("apple_token.synced_device_count", "{device}", point(float64(max(1, len(p.World.Users)/10)), map[string]any{"token_name": dep}))
}

func (*platform) connectors(p poll) {
	// One instance per modeled integration; heartbeat ages reflect independent
	// recent syncs, not time since the synthetic exporter started.
	p.Rows(3) // Exchange, MTD and NDES. The store has its own inventory row.
	const store = "android_managed_store"
	const bind = "boundAndValidated"
	p.gauge("connector.state", "{connector}",
		point(1, map[string]any{"connector_type": "exchange", "state": "connected"}),
		point(1, map[string]any{"connector_type": "mtd", "state": "enabled"}),
		point(1, map[string]any{"connector_type": "ndes", "state": "active"}),
		point(1, map[string]any{"connector_type": store, "state": bind}),
	)
	age := func(period time.Duration) float64 { return p.Now.Sub(p.Now.Truncate(period)).Seconds() }
	p.gauge("connector.heartbeat_age_seconds", "s",
		point(age(7*time.Minute), map[string]any{"connector_type": "exchange"}),
		point(age(5*time.Minute), map[string]any{"connector_type": "mtd"}),
		point(age(17*time.Minute), map[string]any{"connector_type": "ndes"}),
		point(age(47*time.Minute), map[string]any{"connector_type": store}),
	)
	var points []otlp.NumberPoint
	for _, os := range []string{"android", "ios", "windows"} {
		for _, enabled := range []bool{true, false} {
			var n float64
			if enabled == (os != "ios") {
				n = 1
			}
			points = append(points, point(n, map[string]any{"platform": os, "enabled": enabled}))
		}
	}
	p.gauge("connector.mtd_platform.total", "{connector}", points...)
	attrs := map[string]any{"connector_type": store, "bind_status": bind, "last_app_sync_status": "success", "enrollment_target": "targetedAsEnrollmentRestrictions"}
	if len(p.World.Users) > 0 {
		attrs["owner_principal_name"] = p.World.Users[0].UPN
	}
	p.log("connector", "managed google play connector: bind_status=boundAndValidated last_app_sync_status=success", false, attrs, time.Time{})
}

const deviceProfile = "Device Access Certificate"
const issuer = "CN=Fictional Issuing Authority"

type deviceCertificate struct {
	issued, expires            time.Time
	issuance, state, inventory string
}

// One certificate per modeled managed endpoint (one endpoint per user). A small
// subset is pending without a validity period. Other issuance rows are stable
// across Graph, report export and Cloud PKI polls.
func (m *platform) deviceCertificates(p poll, render func(deviceCertificate, int)) {
	for i := range p.World.Users {
		row := deviceCertificate{issuance: "issued", state: "issued", inventory: "healthy"}
		if i%50 == 49 {
			row.issuance, row.state, row.inventory = "issuePending", "pending", "pending"
		} else {
			row.expires = m.start.Add(time.Duration(5+(i*17)%360) * day)
			row.issued = row.expires.Add(-365 * day)
			// A single retired device retains its revoked certificate in all three inventories.
			if i == 2 {
				row.issuance, row.state, row.inventory = "revoked", "revoked", "revoked"
			}
		}
		render(row, i)
	}
}

// Synthetic identifiers join one issued certificate across the three views.
// Reserve the first two serials for the root and issuing authorities.
func (p poll) stampCertificate(attrs map[string]any, serial int) {
	attrs["serial_number"], attrs["thumbprint"] = p.certificateIDs(serial)
}

func (p poll) certificateIDs(serial int) (string, string) {
	return fmt.Sprintf("%016X", serial), fmt.Sprintf("%016X%024X", p.World.Seed, serial)
}

func expiryWindow(now, end time.Time, labels [6]string, inclusive bool) string {
	if end.IsZero() {
		return labels[5]
	}
	left := end.Sub(now)
	if left <= 0 {
		return labels[0]
	}
	for i, limit := range []time.Duration{7 * day, 30 * day, 90 * day} {
		if left < limit || (inclusive && left == limit) {
			return labels[i+1]
		}
	}
	return labels[4]
}

var graphExpiry = [6]string{"expired", "0d_7d", "7d_30d", "30d_90d", "over_90d", "unknown"}
var inventoryExpiry = [6]string{"expired", "under_7d", "under_30d", "under_90d", "ok", "unknown"}
var pkiExpiry = [6]string{"expired", "lt_7d", "lt_30d", "lt_90d", "gt_90d", ""}

func (m *platform) certificates(p poll) {
	dates, states := map[string]int{}, map[string]int{}
	m.deviceCertificates(p, func(row deviceCertificate, i int) {
		name := m.managedEndpoint(p, i).name
		user := p.World.Users[i]
		bucket := expiryWindow(p.Now, row.expires, graphExpiry, false)
		dates[tuple(bucket, row.state, deviceProfile)]++
		states[row.state]++
		attrs := map[string]any{"source": "managed_device", "id": p.localID("device-certificate", i), "device_display_name": name, "user_display_name": user.DisplayName, "certificate_profile_name": deviceProfile, "issuer": issuer, "issuance_state": row.issuance}
		if !row.expires.IsZero() {
			p.stampCertificate(attrs, i+3)
			attrs["expiration_date_time"], attrs["issuance_date_time"] = timestamp(row.expires), timestamp(row.issued)
		}
		p.log("device_certificate", fmt.Sprintf("managed device certificate %s: issuance_state=%s", name, row.issuance), bucket == "expired", attrs, time.Time{})
	})
	// Imported S/MIME status for one delegated mailbox, not certificate contents.
	if len(p.World.Users) > 0 {
		user := p.World.Users[0]
		expiry := m.start.Add(45 * day)
		bucket := expiryWindow(p.Now, expiry, graphExpiry, false)
		dates[tuple(bucket, "imported", "pfx:smimeEncryption")]++
		states["imported"]++
		p.log("device_certificate", "user pfx certificate "+user.UPN+": intended_purpose=smimeEncryption", bucket == "expired", map[string]any{
			"source": "user_pfx", "id": p.localID("mail-certificate", 0), "user_principal_name": user.UPN, "intended_purpose": "smimeEncryption", "start_date_time": timestamp(expiry.Add(-365 * day)), "expiration_date_time": timestamp(expiry),
		}, time.Time{})
	}
	p.gauge("certificate.days_until_expiry", "{certificate}", counts(dates, "expiry_bucket", "state", "cert_profile_name")...)
	p.gauge("certificate.state.count", "{certificate}", counts(states, "state")...)
}

func (m *platform) certInventory(p poll) {
	dates, states := map[string]int{}, map[string]int{}
	m.deviceCertificates(p, func(row deviceCertificate, i int) {
		user := p.World.Users[i]
		bucket := expiryWindow(p.Now, row.expires, inventoryExpiry, false)
		dates[tuple(bucket, issuer)]++
		states[row.inventory]++
		status := row.issuance
		if status == "issued" {
			status = "Issued" // The report spelling differs from Graph issuance_state.
		}
		endpoint := m.managedEndpoint(p, i)
		policyID := p.localID("certificate-profile", 0)
		attrs := map[string]any{"device_id": endpoint.id, "device_name": endpoint.name, "user_id": user.ID, "upn": user.UPN, "issuer_name": issuer, "policy_id": policyID, "certificate_status": status, "state_bucket": row.inventory}
		// Pending certificates have no issued identity or validity period.
		// Leave their CSV cells absent and omit the corresponding log attributes.
		var serial, thumbprint, subject, from, to, enhanced, usage string
		if !row.expires.IsZero() {
			serial, thumbprint = p.certificateIDs(i + 3)
			subject = "CN=" + endpoint.name
			from, to = timestamp(row.issued), timestamp(row.expires)
			enhanced, usage = "Client Authentication", "Digital Signature, Key Encipherment"
			attrs["serial_number"], attrs["thumbprint"] = serial, thumbprint
			attrs["enhanced_key_usage"], attrs["key_usage"] = enhanced, usage
			attrs["valid_from"], attrs["valid_to"] = from, to
			attrs["subject_name"] = subject
		}
		p.ReportRow([]string{"CertificateStatus", "DeviceId", "DeviceName", "IssuerName", "PolicyId", "SerialNumber", "SubjectName", "Thumbprint", "UPN", "UserId", "ValidFrom", "ValidTo", "EnhancedKeyUsage", "KeyUsage"},
			status, endpoint.id, endpoint.name, issuer, policyID, serial, subject, thumbprint, user.UPN, user.ID, from, to, enhanced, usage)
		p.log("device_certificate", "Intune device certificate "+row.inventory, row.inventory == "revoked", attrs, time.Time{})
	})
	p.gauge("cert_inventory.days_until_expiry", "{certificate}", counts(dates, "bucket", "issuer")...)
	p.gauge("cert_inventory.state", "{certificate}", counts(states, "state")...)
}

func (m *platform) cloudPKI(p poll) {
	// One root with one issuing authority; 10 and 5 year declared lifetimes.
	const issuingName = "Fictional Issuing Authority"
	const rootName = "Fictional Root Authority"
	const active = "active"
	const rootType = "rootCertificationAuthority"
	const issuingType = "issuingCertificationAuthority"
	const base = "https://pki.example.com/"
	authorityCounts := map[string]int{}
	var dates []otlp.NumberPoint
	for i, ca := range []struct {
		name, kind string
		years      int
	}{{rootName, rootType, 10}, {issuingName, issuingType, 5}} {
		from := m.start.Add(-365 * day)
		end := from.AddDate(ca.years, 0, 0)
		bucket := expiryWindow(p.Now, end, pkiExpiry, true)
		attrs := map[string]any{"certification_authority_id": p.localID("authority", i), "display_name": ca.name, "common_name": ca.name, "subject_name": "CN=" + ca.name, "certification_authority_type": ca.kind, "certification_authority_status": active, "valid_from": timestamp(from), "valid_to": timestamp(end), "expiry_source": "declared", "expiry_bucket": bucket, "validity_period_years": ca.years, "version_number": 1}
		p.stampCertificate(attrs, i+1)
		attrs["certificate_key_size"], attrs["hashing_algorithm"] = "rsa4096", "sha512"
		attrs["key_platform"], attrs["geographic_region"] = "hardwareSecurityModule", "Europe"
		attrs["role_scope_tag_ids"], attrs["extended_key_usages"] = "0", "Client auth"
		attrs["organization_name"], attrs["organization_unit"] = "Fictional Fleet", "Device Services"
		attrs["country_name"], attrs["state_name"], attrs["locality_name"] = "GB", "England", "London"
		attrs["created_date_time"], attrs["last_modified_date_time"] = timestamp(from), timestamp(from)
		attrs["certificate_revocation_list_url"] = base + "root.crl"
		if i == 1 {
			// Model the mapper's discrepancy branch without handling certificate material.
			// The actual validity window drives the gauge, even when Graph declares a later end.
			attrs["expiry_source"], attrs["declared_valid_to"] = "certificate", timestamp(end.Add(day))
			attrs["certificate_revocation_list_url"] = base + "issuing.crl"
			attrs["certification_authority_issuer_uri"] = base + "root.cer"
			attrs["scep_server_url"] = base + "scep"
			attrs["certification_authority_issuer_id"] = p.localID("authority", 0)
			attrs["root_certificate_common_name"] = rootName
			attrs["issuer_name"] = "CN=" + rootName
		}
		status := active
		authorityCounts[tuple(ca.kind, status)]++
		dates = append(dates, point(end.Sub(p.Now).Hours()/24, map[string]any{"certification_authority_type": ca.kind, "display_name": ca.name}))
		p.log("cloud_pki_authority", fmt.Sprintf("cloud pki authority %s: type=%s status=%s expiry_bucket=%s valid_to=%s", ca.name, ca.kind, status, bucket, timestamp(end)), attrs["declared_valid_to"] != nil || bucket == "expired" || bucket == "lt_7d", attrs, time.Time{})
	}
	leaves := map[string]int{}
	m.deviceCertificates(p, func(row deviceCertificate, i int) {
		if row.expires.IsZero() {
			return
		}
		user := p.World.Users[i]
		status := active
		if row.state == "revoked" {
			status = "revoked"
		} else if !row.expires.After(p.Now) {
			status = "expired"
		}
		leaves[tuple(status, issuingName)]++
		endpoint := m.managedEndpoint(p, i)
		subject := "CN=" + endpoint.name
		bucket := expiryWindow(p.Now, row.expires, pkiExpiry, true)
		attrs := map[string]any{
			"leaf_certificate_id": p.localID("leaf-certificate", i), "certification_authority_id": p.localID("authority", 1), "issuer_name": issuer, "subject_name": subject, "certificate_status": status, "device_name": endpoint.name, "user_id": user.ID, "user_principal_name": user.UPN, "valid_from": timestamp(row.issued), "valid_to": timestamp(row.expires), "expiry_bucket": bucket,
		}
		p.stampCertificate(attrs, i+3)
		attrs["certification_authority_issuer_uri"] = base + "issuing.cer"
		attrs["crl_distribution_point_url"] = base + "issuing.crl"
		attrs["key_usages"], attrs["extended_key_usages"] = "KeyEncipherment,DigitalSignature", "1.3.6.1.5.5.7.3.2"
		if status == "revoked" {
			attrs["revocation_date_time"] = timestamp(m.start.Add(-day))
		}
		// A report-local reference is not evidence of the leaf's optional device ID.
		if endpoint.shared {
			attrs["device_id"] = endpoint.id
		}
		p.log("cloud_pki_leaf_certificate", fmt.Sprintf("cloud pki leaf certificate %s: status=%s device=%s valid_to=%s", subject, status, endpoint.name, timestamp(row.expires)), status == active && bucket == "lt_7d", attrs, time.Time{})
	})
	p.gauge("cloud_pki.authorities", "{authority}", counts(authorityCounts, "certification_authority_type", "certification_authority_status")...)
	p.gauge("cloud_pki.days_until_expiry", "d", dates...)
	p.gauge("cloud_pki.leaf_certificates", "{certificate}", counts(leaves, "certificate_status", "display_name")...)
}
