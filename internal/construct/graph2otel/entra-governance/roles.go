// SPDX-License-Identifier: AGPL-3.0-only

package entragovernance

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// A small activated subset, like a tenant that delegates directory support,
// security review and day-to-day user administration separately. The retired
// custom definition has neither standing membership nor a PIM policy.
var roleNames = [...]string{"Global Administrator", "Security Reader", "Helpdesk Administrator", "User Administrator", "Retired Directory Reader"}

func (s snapshot) roleDefinitions() {
	counts := make(buckets)
	for i, name := range roleNames {
		builtIn := strconv.FormatBool(i < len(roleNames)-1)
		id := s.id("role-definition", i)
		a := attrs{"id": id, "display_name": name, "is_built_in": builtIn, "is_enabled": builtIn, "version": "1",
			"description": "Synthetic directory role definition", "resource_scopes": []string{"/"}, "resource_scopes_truncated": "false"}
		var actions []string
		if i < len(roleNames)-1 {
			a["template_id"] = id
			// Only non-mutating metadata is modelled in this subset.
			actions = []string{"microsoft.directory/users/standard/read"}
			a["allowed_actions"] = actions
			a["allowed_actions_truncated"] = "false"
		} else {
			a["inherits_permissions_from_ids"] = []string{s.id("role-definition", 1)}
			a["inherits_permissions_from_truncated"] = "false"
		}
		a["role_permission_count"], a["allowed_action_count"] = float64(len(actions)), float64(len(actions))
		counts.add(1, builtIn, builtIn)
		s.log("role_definition", fmt.Sprintf("role definition %s (%s): %d allowed actions across %d permission block(s)", name, id, len(actions), len(actions)), otlp.SeverityInfo, a)
	}
	s.gauge("role_definitions.definitions", "{definition}", "Count of Entra directory role definitions, per (is_built_in, is_enabled).", counts.points("is_built_in", "is_enabled")...)
}

func (s snapshot) standingCount(role int) int {
	// Small admin teams keep one or two standing operators, with a second
	// on-call tier growing slowly rather than linearly with tenant size.
	return min(max(0, len(s.World.Users)-role), 1+len(s.World.Users)/1000, 4)
}

func (s snapshot) standingUser(role, slot int) common.User {
	return s.World.Users[(role+slot*len(roleNames))%len(s.World.Users)]
}

func (s snapshot) eligibleCount(role int) int {
	return min(2, max(0, len(s.World.Users)-2*role-1))
}

func (s snapshot) eligibleUser(role, slot int) common.User {
	return s.World.Users[2*role+slot+1]
}

func (s snapshot) reviewSubjects(role int, includeEligible bool) []common.User {
	seen := map[string]bool{}
	var users []common.User
	add := func(u common.User) {
		if !seen[u.ID] {
			users = append(users, u)
			seen[u.ID] = true
		}
	}
	for j := range s.standingCount(role) {
		add(s.standingUser(role, j))
	}
	if includeEligible {
		for j := range s.eligibleCount(role) {
			add(s.eligibleUser(role, j))
		}
	}
	return users
}

func (s snapshot) roles() {
	standing, schedules, permanent := make(buckets), make(buckets), make(buckets)
	for i, name := range roleNames[:len(roleNames)-1] {
		standing.add(0, name)
		roleID := s.id("directory-role", i)
		emitStanding := func(a attrs, who string) {
			a["assignment_type"], a["role_name"], a["role_id"] = "standing", name, roleID
			standing.add(1, name)
			s.log("role_member", fmt.Sprintf("%s: standing member %s", name, who), otlp.SeverityInfo, a)
		}
		for j := range s.standingCount(i) {
			u := s.standingUser(i, j)
			emitStanding(attrs{
				"principal_id": u.ID, "principal_display_name": u.DisplayName,
				"principal_type": "user", "principal_user_principal_name": u.UPN,
			}, firstPresent(u.UPN, u.DisplayName, u.ID))
		}
		if s.standing != nil && s.standing.role == i {
			sp := s.standing.identity
			emitStanding(attrs{
				"principal_id": string(sp.ObjectID), "principal_app_id": string(sp.AppID),
				"principal_type": "service_principal", "principal_display_name": sp.DisplayName,
			}, firstPresent(sp.DisplayName, string(sp.ObjectID)))
		}
		for j := range s.eligibleCount(i) {
			u := s.eligibleUser(i, j)
			for _, assignment := range []string{"active", "eligible"} {
				if assignment == "active" && j != 0 {
					continue
				}
				a := attrs{"assignment_type": assignment, "role_name": name, "principal_id": u.ID}
				kind := "time-bound"
				if assignment == "active" && i == 0 {
					kind = "permanent"
					permanent.add(1, name)
				} else {
					// Scheduled eligibility comes from a longer assignment window than activation.
					period := 8 * time.Hour
					if assignment == "eligible" {
						period = 90 * 24 * time.Hour
					}
					a["end_date_time"] = timestamp(s.Now.Truncate(period).Add(period))
				}
				a["permanent"] = strconv.FormatBool(kind == "permanent")
				schedules.add(1, name, assignment)
				s.log("role_member", fmt.Sprintf("%s: %s PIM assignment for %s (%s)", name, assignment, u.ID, kind), otlp.SeverityInfo, a)
			}
		}
	}
	s.gauge("roles.members.total", "{member}", "Standing (non-PIM) Entra directory-role membership count, per role.", standing.points("role_name")...)
	s.gauge("pim.assignments.total", "{assignment}", "PIM active/eligible directory-role assignment count, per role and assignment_type.", schedules.points("role_name", "assignment_type")...)
	s.gauge("pim.permanent_assignments.total", "{assignment}", "Active PIM directory-role assignments with no end time (not time-bound), per role.", permanent.points("role_name")...)
}

func firstPresent(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func activationMFA(role int) bool { return role != 1 }

func (s snapshot) pimRolePolicies() {
	counts := make(buckets)
	for i := range roleNames[:len(roleNames)-1] {
		role := s.id("role-definition", i)
		approval := i < 2
		activationRules := []string{"Justification"}
		if activationMFA(i) {
			activationRules = append(activationRules, "MultiFactorAuthentication")
		}
		add := func(requirement, caller string, enabled bool) {
			counts.add(1, requirement, strconv.FormatBool(enabled), caller)
		}
		add("mfa_on_activation", "end_user", activationMFA(i))
		add("justification_required", "end_user", true)
		add("mfa_on_activation", "admin", true)
		add("justification_required", "admin", true)
		add("approval_required", "end_user", approval)
		add("auth_context_required", "end_user", i == 0)
		add("activation_expiry_required", "end_user", true)
		add("activation_expiry_required", "admin", i != 0)
		add("eligibility_expiry_required", "admin", true)
		a := attrs{"policy_id": s.id("policy", i), "role_definition_id": role, "is_organization_default": strconv.FormatBool(i == 3),
			"activation_enabled_rules": activationRules, "activation_max_duration": "PT8H", "approval_required": strconv.FormatBool(approval),
			"assignment_expiry_required": strconv.FormatBool(i != 0), "eligibility_expiry_required": "true", "eligibility_max_duration": "P90D",
			"auth_context_enabled": strconv.FormatBool(i == 0), "last_modified_date_time": "2024-01-01T00:00:00Z"}
		if approval {
			a["approval_stage_timeout_days"] = int64(1)
		}
		if i != 0 {
			a["assignment_max_duration"] = "P90D"
		}
		if i == 0 {
			a["auth_context_claim"] = "c1"
		}
		sev := otlp.SeverityInfo
		if !activationMFA(i) && !approval {
			sev = otlp.SeverityWarn
		}
		s.log("pim_role_policy", fmt.Sprintf("pim role policy %s: activation_rules=%s approval=%t", role, strings.Join(activationRules, ","), approval), sev, a)
	}
	s.gauge("pim.role_policy.requirement", "{policy}", "PIM role-activation policies, by activation requirement, whether it is enabled, and caller.", counts.points("requirement", "enabled", "caller")...)
}
