// SPDX-License-Identifier: AGPL-3.0-only

package entragovernance

import (
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func (s snapshot) accessReviews() {
	definitions, instances, decisions := make(buckets), make(buckets), make(buckets)
	if len(s.World.Users) == 0 {
		return
	}
	// A limited quarterly campaign reviews the most sensitive roles rather
	// than reviewing every employee. Retain the current and previous rounds.
	const duration = 14
	reviewer := s.World.Users[len(s.World.Users)-1]
	now := s.Now.UTC()
	quarter := time.Date(now.Year(), time.Month((int(now.Month())-1)/3*3+1), 1, 0, 0, 0, 0, time.UTC)
	const epoch = "2024-01-01T00:00:00Z"
	for roleIndex, roleName := range roleNames[:2] {
		if roleIndex >= len(s.World.Users) {
			break
		}
		s.GraphLookups(3) // Instances and one decision list per round.
		id := s.id("review-definition", roleIndex)
		roleID := s.id("role-definition", roleIndex)
		memberQuery := roleIndex != 0
		// The directory-role members query reads standing membership, not
		// the separately collected PIM assignment and eligibility schedules.
		subjects := s.reviewSubjects(roleIndex, !memberQuery)
		scope := func() attrs {
			a := attrs{"reviewer_queries": []string{"/v1.0/users/" + reviewer.ID}, "reviewer_count": int64(1), "fallback_reviewer_count": int64(0)}
			if !memberQuery {
				a["scope_odata_type"] = "principalResourceMembershipsScope"
				a["scope_principal_queries"] = []string{"/v1.0/users"}
				a["scope_resource_queries"] = []string{"/beta/roleManagement/directory/roleDefinitions/" + roleID}
			} else {
				a["scope_odata_type"] = "accessReviewQueryScope"
				a["scope_query"] = "/v1.0/directoryRoles/" + s.id("directory-role", roleIndex) + "/members"
			}
			return a
		}
		name := "Quarterly " + roleName + " review"
		start := quarter.AddDate(0, 0, roleIndex*7)
		if start.After(now) {
			start = start.AddDate(0, -3, 0)
		}
		state := "Completed"
		if now.Before(start.AddDate(0, 0, duration)) {
			state = "InProgress"
		}
		definitions.add(1, state)
		a := scope()
		a["id"], a["display_name"], a["status"] = id, name, state
		a["created_by_id"], a["created_by"], a["created_by_type"], a["created_by_user_principal_name"] = reviewer.ID, reviewer.DisplayName, "user", reviewer.UPN
		a["created_date_time"], a["last_modified_date_time"] = epoch, epoch
		a["description_for_admins"], a["description_for_reviewers"] = "Quarterly role membership review", "Confirm continued need for this role"
		a["additional_notification_recipient_count"], a["stage_count"] = int64(0), int64(0)
		a["instance_duration_days"], a["recurrence_interval"] = int64(duration), int64(3)
		a["recurrence_pattern_type"], a["recurrence_range_type"], a["recurrence_start_date"] = "absoluteMonthly", "noEnd", fmt.Sprintf("2024-01-%02d", 1+roleIndex*7)
		a["mail_notifications_enabled"], a["reminder_notifications_enabled"] = "true", "true"
		a["recommendations_enabled"], a["justification_required_on_approval"] = "true", "true"
		a["auto_apply_decisions_enabled"], a["default_decision_enabled"], a["default_decision"] = "false", "false", "None"
		a["apply_action_types"] = []string{"removeAccessApplyAction"}
		s.log("access_review", fmt.Sprintf("access review %s: status=%s reviewers=1", name, state), otlp.SeverityInfo, a)

		for round := range 2 {
			from := start.AddDate(0, -3*round, 0)
			end := from.AddDate(0, 0, duration)
			status := "Completed"
			if now.Before(end) {
				status = "InProgress"
			}
			inst := s.id("review-instance", id+"/"+timestamp(from))
			instances.add(1, status)
			a := scope()
			a["id"], a["definition_id"], a["status"] = inst, id, status
			a["start_date_time"], a["end_date_time"] = timestamp(from), timestamp(end)
			s.log("access_review_instance", fmt.Sprintf("access review instance %s (definition %s): status=%s reviewers=1", inst, id, status), otlp.SeverityInfo, a)

			for _, u := range subjects {
				decisionID := s.id("review-decision", inst+"/"+u.ID)
				decision, result := "NotReviewed", "New"
				a := attrs{"decision_id": decisionID, "instance_id": inst, "definition_id": id, "recommendation": "Approve",
					"principal_id": u.ID, "display_name": u.DisplayName, "principal_type": "user", "user_principal_name": u.UPN,
					"principal_link": "https://graph.example.com/v1.0/users/" + u.ID,
					"resource_id":    roleID, "resource_display_name": roleName, "resource_type": "directoryRole",
					"resource_link": "https://graph.example.com/beta/roleManagement/directory/roleDefinitions/" + roleID,
				}
				if u.ID != reviewer.ID {
					a["last_user_sign_in_date_time"] = from.Add(-time.Hour).Format("1/2/2006 3:04:05 PM -07:00")
				}
				if reviewed := from.AddDate(0, 0, 7); !now.Before(reviewed) {
					decision = "Approve"
					a["reviewed_by_id"], a["reviewed_by_display_name"], a["reviewed_date_time"] = reviewer.ID, reviewer.DisplayName, timestamp(reviewed)
					a["justification"] = "Continued responsibility confirmed"
					if status == "Completed" {
						result = "AppliedSuccessfully"
						a["applied_by_id"], a["applied_date_time"] = reviewer.ID, timestamp(end)
					}
				}
				a["decision"], a["applied_result"] = decision, result
				decisions.add(1, decision, result)
				s.log("access_review_decision", fmt.Sprintf("access review decision %s (instance %s): principal=%s decision=%s applied_result=%s", decisionID, inst, u.DisplayName, decision, result), otlp.SeverityInfo, a)
			}
		}
	}
	s.gauge("access_reviews.total", "{review}", "Entra access-review definitions configured for the tenant, by review status.", definitions.points("status")...)
	s.gauge("access_reviews.instances", "{instance}", "Entra access-review instances (recurrences), by instance status. A definition whose instances fetch failed is omitted this cycle, never counted as zero.", instances.points("status")...)
	s.gauge("access_reviews.decisions", "{decision}", "Entra access-review reviewer decisions, by decision and applied result. An instance whose decisions fetch failed contributes nothing this cycle, never a fabricated zero.", decisions.points("decision", "applied_result")...)
}
