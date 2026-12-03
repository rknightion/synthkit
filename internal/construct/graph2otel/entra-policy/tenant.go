// SPDX-License-Identifier: AGPL-3.0-only

package entrapolicy

import (
	"fmt"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func globalSecureAccess(s snapshot) {
	// The estate is onboarded but has not rolled out traffic forwarding. The
	// three platform-default profiles exist even when disabled; there are no
	// remote networks or profile associations in this model.
	const version = "1.0.0"
	const state = "disabled"
	var profiles []otlp.NumberPoint
	for i, p := range []struct{ typ, name string }{
		{"m365", "Productivity forwarding profile"},
		{"private", "Private access forwarding profile"},
		{"internet", "Internet forwarding profile"},
	} {
		s.log("entra.gsa_forwarding_profile", fmt.Sprintf("GSA forwarding profile %s: type=%s state=%s", p.name, p.typ, state),
			attrs{"id": s.id("gsa-profile", i), "name": p.name, "state": state, "version": version, "traffic_forwarding_type": p.typ,
				"priority": int64((i + 1) * 100), "is_custom_profile": "false", "client_fallback_action": "bypass", "association_count": int64(0)})
		profiles = append(profiles, point(1, attrs{"state": state, "traffic_forwarding_type": p.typ}))
	}
	const policyName = "Default filtering policy"
	const action = "allow"
	s.log("entra.gsa_filtering_policy", fmt.Sprintf("GSA filtering policy %s: action=%s", policyName, action),
		attrs{"id": s.id("gsa-filtering-policy", 0), "name": policyName, "version": version, "action": action})
	s.gauge("entra.gsa.forwarding_profiles", "{profile}", profiles...)
	s.gauge("entra.gsa.filtering_policies", "{policy}", point(1, attrs{"action": action}))
	s.gauge("entra.gsa.onboarding_status", "1", point(0, nil)) // Pinned encodes onboarded as zero.
	s.gauge("entra.gsa.remote_networks", "{network}", point(0, nil))
	s.gauge("entra.gsa.signaling_enabled", "{setting}", point(0, nil))
	s.gauge("entra.gsa.packet_tagging_enabled", "{setting}", point(0, nil))
}

func tenantPolicy(s snapshot) {
	const invite = "adminsAndGuestInviters"
	const passwordsRestricted = true
	// A small review group, not an account per office. The model has no custom
	// scoped policies; the collector reports three measured empty collections.
	reviewers := min(2, len(s.World.Users))
	settings := []struct {
		key string
		on  bool
	}{
		{"users_can_create_apps", false},
		{"users_can_create_security_groups", false},
		{"users_can_create_tenants", false},
		{"users_can_read_other_users", true},
		{"guest_invite_restricted", invite != "everyone"},
		{"msol_powershell_blocked", true},
		{"user_consent_for_risky_apps_allowed", false},
		{"sspr_allowed", true},
		{"email_verified_join_allowed", false},
		{"admin_consent_workflow_enabled", reviewers > 0},
		{"app_management_policy_enabled", true},
		{"app_password_credentials_restricted", passwordsRestricted},
	}
	points := make([]otlp.NumberPoint, 0, len(settings))
	for _, setting := range settings {
		points = append(points, point(binary(setting.on), attrs{"setting": setting.key}))
	}
	s.gauge("entra.tenant_policy.setting", "{setting}", points...)
	s.gauge("entra.tenant_policy.scoped_policies", "{policy}", point(0, attrs{"kind": "app_management"}),
		point(0, attrs{"kind": "group_lifecycle"}), point(0, attrs{"kind": "feature_rollout"}))
	s.log("entra.tenant_policy", "tenant policy posture", attrs{"allow_invites_from": invite,
		"permission_grant_policies":    "ManagePermissionGrantsForSelf.microsoft-user-default-recommended",
		"admin_consent_reviewer_count": int64(reviewers), "admin_consent_request_duration_days": int64(30),
		"app_password_credentials_restricted": boolAttr(passwordsRestricted)})
}
