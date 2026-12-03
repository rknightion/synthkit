// SPDX-License-Identifier: AGPL-3.0-only

package entrapolicy

import (
	"fmt"
	"strconv"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func authenticationMethods(s snapshot) {
	const policyID = "authenticationMethodsPolicy"
	const version = "1.5"
	all := []string{"all_users"}
	campaign := attrs{"id": policyID, "display_name": "Authentication methods policy", "description": "Tenant authentication methods",
		"policy_version": version, "last_modified_date_time": inventoryModified, "state": "default", "snooze_duration_in_days": float64(1)}
	targets(campaign, "include", all)
	s.log("entra.auth_methods_policy", fmt.Sprintf("authentication methods policy %s: policyVersion=%s", policyID, version), campaign)

	profile := s.id("passkey-profile", 0)
	fido := attrs{"is_self_service_registration_allowed": "true", "is_attestation_enforced": "true", "default_passkey_profile_id": profile,
		"key_restriction_enforced": "true", "key_restriction_enforcement_type": "allow"}
	fido["key_restriction_aaguids_truncated"] = strconv.FormatBool(cappedList(fido, "key_restriction_aaguids", []string{s.id("synthetic-key-model", 0)}, 50))
	fido["passkey_profile_ids_truncated"] = strconv.FormatBool(cappedList(fido, "passkey_profile_ids", []string{profile}, 50))

	// The v1.0 source shows seven subtypes in this policy version; an absent
	// configuration is not a disabled one. Only the bounded ID catalogue
	// feeds the method gauge, even when another subtype has a detail twin.
	methods := []struct {
		id, method                          string
		enabled, legacy, gauged, includeAll bool
		extra                               attrs
	}{
		{"Fido2", "fido2", true, false, true, true, fido},
		{"MicrosoftAuthenticator", "microsoftAuthenticator", true, false, true, true, attrs{"is_software_oath_enabled": "true"}},
		{"Sms", "sms", true, true, true, true, nil},
		{"Voice", "voice", false, true, true, true, attrs{"is_office_phone_allowed": "false"}},
		{"X509Certificate", "x509Certificate", false, false, true, true, nil},
		{"VerifiableCredentials", "verifiableCredentials", false, false, false, false, nil},
		{"QRCodePin", "qrCodePin", false, false, false, true, attrs{"pin_length": float64(8), "standard_qr_code_lifetime_in_days": float64(365)}},
	}
	var points []otlp.NumberPoint
	legacyEnabled := 0
	for _, m := range methods {
		state := "disabled"
		if m.enabled {
			state = "enabled"
		}
		a := m.extra
		if a == nil {
			a = attrs{}
		}
		a["id"], a["method"], a["state"] = m.id, m.method, state
		a["odata_type"] = "#microsoft.graph." + m.method + "AuthenticationMethodConfiguration"
		if m.includeAll {
			targets(a, "include", all)
		}
		s.log("entra.auth_method_configuration", fmt.Sprintf("authentication method configuration %s (%s): state=%s", m.id, m.method, state), a)
		if m.gauged {
			points = append(points, point(binary(m.enabled), attrs{"method": m.method}))
			if m.legacy && m.enabled {
				legacyEnabled++
			}
		}
	}
	s.gauge("entra.auth_methods_policy.method.enabled", "1", points...)
	s.gauge("entra.auth_methods_policy.legacy_enabled.total", "{method}", point(float64(legacyEnabled), nil))
}
