// SPDX-License-Identifier: AGPL-3.0-only

package entragovernance

import (
	"fmt"
	"strconv"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func (s snapshot) directoryRecovery() {
	const retained = 7 // Pinned recovery collector measured seven daily snapshots at 22:00 UTC.
	now := s.Now.UTC()
	day := now.Truncate(24 * time.Hour)
	newest := day.Add(22 * time.Hour)
	if newest.After(now) {
		newest = newest.AddDate(0, 0, -1)
	}
	for i := range retained {
		created := newest.AddDate(0, 0, -i)
		id, date := s.id("recovery-snapshot", timestamp(created)), timestamp(created)
		s.log("directory_recovery_snapshot", fmt.Sprintf("directory recovery snapshot %s taken %s", id, date), otlp.SeverityInfo, attrs{
			"id": id, "created_date_time": date, "snapshot_age_seconds": now.Sub(created).Seconds(),
		})
	}
	s.gauge("directory_recovery.snapshots", "{snapshot}", "Count of retained Entra directory recovery snapshots.", point(retained, nil))
	s.gauge("directory_recovery.newest_snapshot_age", "s", "Age of the newest Entra directory recovery snapshot.", point(now.Sub(newest).Seconds(), nil))

	// Model one retained, completed preview from a quarterly recovery rehearsal.
	// This is historical state only, not an operation on the current directory.
	quarter := time.Date(now.Year(), time.Month((int(now.Month())-1)/3*3+1), 1, 0, 0, 0, 0, time.UTC)
	start := quarter.Add(10 * time.Hour)
	complete := start.Add(5 * time.Minute)
	jobs := 0.0
	if !complete.After(now) {
		jobs = 1
		id := s.id("recovery-preview", timestamp(start))
		s.log("directory_recovery_job", fmt.Sprintf("directory recovery job %s: successful", id), otlp.SeverityInfo, attrs{
			"id": id, "status": "successful", "odata_type": "#microsoft.graph.entraRecoveryServices.recoveryPreviewJob", "is_preview": "true",
			"job_start_date_time": timestamp(start), "job_completion_date_time": timestamp(complete),
			"target_state_date_time": timestamp(quarter.Add(-2 * time.Hour)),
		})
		s.gauge("directory_recovery.jobs_by_status", "{job}", "Count of Entra directory recovery jobs, per status.", point(jobs, attrs{"status": "successful"}))
	}
	s.gauge("directory_recovery.jobs", "{job}", "Total count of Entra directory recovery jobs.", point(jobs, nil))
}

func (s snapshot) pimAlerts() {
	var lackingMFA int
	for i := range roleNames[:len(roleNames)-1] {
		if !activationMFA(i) {
			lackingMFA++
		}
	}
	types := []struct {
		typ, label, severity string
		incidents            int
		enabled              bool
		details              attrs
	}{
		{"NoMfaOnRoleActivationAlert", "Role activation without MFA", "medium", lackingMFA, true, attrs{"security_impact": "Multifactor authentication coverage is incomplete", "how_to_prevent": "Maintain multifactor authentication coverage", "mitigation_steps": "Review authentication coverage"}},
		{"SequentialActivationRenewalsAlert", "Repeated role activations", "medium", 0, true, attrs{"time_between_activations_seconds": float64(10), "sequential_activation_counter_threshold": int64(3)}},
		{"TooManyGlobalAdminsAssignedToTenantAlert", "Global administrator population", "low", 0, false, attrs{"global_admin_count_threshold": int64(5), "global_admin_percentage_threshold": int64(25)}},
	}
	alerts, incidents, configurations := make(buckets), make(buckets), make(buckets)
	for _, p := range types {
		active := p.enabled && p.incidents > 0
		activeLabel, enabledLabel := strconv.FormatBool(active), strconv.FormatBool(p.enabled)
		alerts.add(1, p.typ, p.severity, activeLabel)
		incidents.add(float64(p.incidents), p.typ, p.severity)
		configurations.add(1, p.typ, enabledLabel)
		a := attrs{"alert_id": "DirectoryRole_" + s.World.TenantID + "_" + p.typ, "alert_type": p.typ, "display_name": p.label,
			"description": "Synthetic privileged-access finding", "severity": p.severity, "is_active": activeLabel,
			"incident_count": int64(p.incidents), "is_enabled": enabledLabel, "is_remediatable": "true", "is_configurable": "true",
			"last_scanned_date_time": timestamp(s.Now.Truncate(6 * time.Hour)), "last_modified_date_time": "2024-01-01T00:00:00Z",
			"alert_evaluation_window_seconds": float64((24 * time.Hour).Seconds()),
		}
		for k, v := range p.details {
			a[k] = v
		}
		state, severity := "inactive", otlp.SeverityInfo
		if active {
			state = "active"
		}
		if active || !p.enabled {
			severity = otlp.SeverityWarn
		}
		s.log("pim_alert", fmt.Sprintf("PIM alert %s (%s): %s, severity=%s, incidents=%d", p.typ, p.label, state, p.severity, p.incidents), severity, a)
	}
	s.gauge("pim.alert.count", "{alert}", "Microsoft's pre-computed PIM privileged-access findings, one series per alert type, labeled by Microsoft's severity and whether the finding is currently active. Microsoft's description, security impact and mitigation steps are on the entra.pim_alert log twin.", alerts.points("alert_type", "severity", "is_active")...)
	s.gauge("pim.alert.incidents", "{incident}", "Entities each PIM alert covers (roles without MFA on activation, assignments made outside PIM, stale privileged accounts). The entities themselves are not reachable — the alertIncidents segment is not exposed — so this count is the finest granularity available.", incidents.points("alert_type", "severity")...)
	s.gauge("pim.alert.configurations", "{configuration}", "PIM alert configurations by whether the alert is switched ON. A disabled alert reports itself inactive forever and is otherwise indistinguishable from a healthy one, so is_enabled=false is itself a finding.", configurations.points("alert_type", "is_enabled")...)
}

func (s snapshot) recommendations() {
	counts, impacted := make(buckets), make(buckets)
	// Two directory posture checks, one scoped to the cohort still to register.
	// The completed score control has no returned impacted-resource relationship.
	missing := len(s.World.Users) - mfaRegistered(len(s.World.Users))
	rows := []struct {
		typ, name, priority, status string
		score, max                  float64
		impact                      *int
	}{
		{"mfaRegistrationV2", "Complete MFA registration", "high", "active", mfaScore(len(s.World.Users)), 10, &missing},
		{"blockLegacyAuthentication", "Legacy authentication protection", "medium", "completedBySystem", 5, 5, nil},
	}
	for _, r := range rows {
		counts.add(1, r.status, r.priority)
		a := attrs{"id": s.id("recommendation", r.typ), "display_name": r.name, "category": "identitySecureScore", "status": r.status,
			"priority": r.priority, "recommendation": r.typ, "score": r.score, "max_score": r.max, "benefits": "Improved sign-in protection",
			"remediation_impact": "Applies to the synthetic user cohort", "required_licenses": "microsoftEntraIdP2", "release_type": "generallyAvailable",
			"impact_type": "users", "insights": "Synthetic posture assessment", "created_date_time": "2024-01-01T00:00:00Z",
			"last_modified_date_time": "2024-01-01T00:00:00Z", "impact_start_date_time": "2024-01-01T00:00:00Z", "last_modified_by": "System",
			"feature_areas": []string{"conditionalAccess"}, "action_step_texts": []string{"Review registration coverage"},
		}
		if r.impact != nil {
			impacted.add(float64(*r.impact), r.typ)
			a["impacted_resource_count"] = int64(*r.impact)
		}
		s.log("recommendation", fmt.Sprintf("recommendation %s: %s (status=%s priority=%s)", r.typ, r.name, r.status, r.priority), otlp.SeverityInfo, a)
	}
	s.gauge("recommendations.total", "{recommendation}", "Entra recommendations by status and priority.", counts.points("status", "priority")...)
	s.gauge("recommendations.impacted_resources.total", "{resource}", "Impacted resources per Entra recommendation type.", impacted.points("recommendation")...)
}
