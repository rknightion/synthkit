// SPDX-License-Identifier: AGPL-3.0-only

package intuneupdates

import (
	"cmp"
	"fmt"
	"strconv"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	featurePolicy  = "Windows feature rollout"
	featureVersion = "Windows 11, version 25H2"
	qualityPolicy  = "Windows quality rollout"
	driverPolicy   = "Windows driver rollout"
)

func updates(t *common.Tick, fleet []device) {
	rings, paused, rollback := counts{}, counts{}, counts{}
	// A small pilot receives updates ahead of the broad cohort. Model a
	// two-day pilot pause once per roughly monthly servicing cycle.
	const cycle = 28 * 24 * time.Hour
	phase := t.Now.UTC().Truncate(cycle)
	pause := t.Now.Sub(phase) < 48*time.Hour
	if pause {
		gauge(t, "intune.update_ring.pause_expiry_seconds", "s", phase.Add(48*time.Hour).Sub(t.Now).Seconds(), map[string]any{"ring_name": "Pilot", "update_type": "quality"})
	}
	for _, name := range []string{"Pilot", "Broad"} {
		for _, kind := range []string{"quality", "feature"} {
			v := 0
			if pause && name == "Pilot" && kind == "quality" {
				v = 1
			}
			paused.add(v, name, kind)
			rollback.add(0, name, kind)
		}
		for _, state := range []string{"pending", "not_applicable", "success", "error", "failed"} {
			rings.add(0, name, state)
		}
	}
	for _, d := range fleet {
		name, state := "Broad", "success"
		if d.cohort < 20 {
			name = "Pilot"
		}
		switch {
		case d.cohort == 3:
			state = "error"
		case d.cohort == 8:
			state = "failed"
		case d.cohort == 12:
			state = "not_applicable"
		case d.cohort < 7 || (pause && name == "Pilot"):
			state = "pending"
		}
		rings.add(1, name, state)
	}
	rings.emit(t, "intune.update_ring.status", "{device}", "ring_name", "state")
	paused.emit(t, "intune.update_ring.pause_state", "1", "ring_name", "update_type")
	rollback.emit(t, "intune.update_ring.rollback_active", "1", "ring_name", "update_type")

	// The synthetic estate uses the Enterprise servicing lifetime for 25H2.
	eol := time.Date(2028, time.October, 10, 0, 0, 0, 0, time.UTC)
	gauge(t, "intune.feature_update_profile.eol_target", "s", eol.Sub(t.Now).Seconds(), map[string]any{"profile_name": featurePolicy, "feature_update_version": featureVersion})
	qualityConfigs := counts{}
	qualityConfigs.add(1, "profile")
	qualityConfigs.add(1, "policy")
	qualityConfigs.emit(t, "intune.quality_update_config.count", "{resource}", "resource_type")
	gauge(t, "intune.driver_update.pending_approval", "{update}", 2, map[string]any{"profile_name": driverPolicy})
	gauge(t, "intune.driver_update.sync_staleness_seconds", "s", t.Now.Sub(t.Now.Truncate(24*time.Hour)).Seconds(), map[string]any{"profile_name": driverPolicy})
}

func updateReports(t *common.Tick, fleet []device, targets reportTargets) {
	t.Source("intune.feature_update_devices")
	states, statuses, alerts := counts{}, counts{}, counts{}
	feature, quality, driver := counts{}, counts{}, counts{}
	featureID := objectID(t, "feature-profile", featurePolicy)
	qualityID := objectID(t, "quality-policy", qualityPolicy)
	driverID := objectID(t, "driver-profile", driverPolicy)
	// Monthly servicing date for the current expedite report. Keep it stable
	// across polls, as it identifies an update, not a collection time.
	month := t.Now.UTC().AddDate(0, 0, -14)
	release := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
	release = release.AddDate(0, 0, (int(time.Tuesday)-int(release.Weekday())+7)%7+7)
	releaseDate := timestamp(release)
	for _, state := range []string{"in_progress", "error", "success"} {
		feature.add(0, state, featureID, featurePolicy, featureVersion)
		quality.add(0, state, qualityID, qualityPolicy, releaseDate)
		driver.add(0, state, driverID, driverPolicy)
	}
	driver.add(0, "cancelled", driverID, driverPolicy)
	for _, d := range fleet {
		// Most enrolled devices have already moved; a staged deployment also
		// retains a small offering cohort and isolated failures.
		aggregate, aggregateLoc, status, statusLoc, summary := "Success", "Success", "8", "Installed", "success"
		severity := otlp.SeverityInfo
		switch {
		case d.cohort == 3:
			aggregate, aggregateLoc, status, statusLoc, summary = "Failed", "Failed", "1", "Error", "error"
			severity = otlp.SeverityWarn
		case d.cohort < 12:
			aggregate, aggregateLoc, status, statusLoc, summary = "InProgress", "In progress", "2", "Offering", "in_progress"
			severity = otlp.SeverityWarn
		}
		target := targets.forDevice(d)
		if target.id != "" {
			t.ReportRow([]string{"PolicyId", "DeviceId", "DeviceName", "UPN", "AggregateState", "AggregateState_loc", "CurrentDeviceUpdateStatus", "CurrentDeviceUpdateStatus_loc", "LatestAlertMessage", "LatestAlertMessage_loc"},
				featureID, string(target.id), target.name, target.upn, aggregate, aggregateLoc, status, statusLoc, "0", "Not applicable")
		}
		a := target.attrs()
		a["policy_name"], a["feature_update_version"] = featurePolicy, featureVersion
		a["aggregate_state"], a["aggregate_state_localized"] = aggregate, aggregateLoc
		a["device_update_status"], a["device_update_status_localized"] = status, statusLoc
		a["latest_alert_message"], a["latest_alert_message_localized"] = "0", "Not applicable"
		snapshot(t, common.TransportReportExport, "intune.feature_update_device",
			fmt.Sprintf("feature update device %s policy=%s aggregate_state=%s (%s)", cmp.Or(target.name, target.upn, string(target.id), "unknown"), featurePolicy, aggregate, aggregateLoc), severity, a)
		states.add(1, featurePolicy, aggregate)
		statuses.add(1, featurePolicy, status)
		alerts.add(1, featurePolicy, "0")
		feature.add(1, summary, featureID, featurePolicy, featureVersion)
		// Quality patches are already broadly applied. Drivers move more
		// slowly through validation, with a small cancelled cohort.
		qualityState, driverState := "success", "success"
		switch d.cohort {
		case 16, 17, 18:
			qualityState = "in_progress"
		case 23:
			qualityState = "error"
		}
		switch d.cohort {
		case 17, 23, 26, 28, 33, 36:
			driverState = "in_progress"
		case 31:
			driverState = "error"
		case 37:
			driverState = "cancelled"
		}
		quality.add(1, qualityState, qualityID, qualityPolicy, releaseDate)
		driver.add(1, driverState, driverID, driverPolicy)
	}
	states.emit(t, "intune.feature_update_devices.states", "{device}", "policy_name", "aggregate_state")
	statuses.emit(t, "intune.feature_update_devices.update_status", "{device}", "policy_name", "device_update_status")
	alerts.emit(t, "intune.feature_update_devices.alerts", "{device}", "policy_name", "latest_alert_message")
	t.Source("intune.feature_update_summary")
	policySummary(t, feature, "FeatureUpdateVersion", featureID, featurePolicy, featureVersion)
	feature.emit(t, "intune.feature_update_summary.devices", "{device}", "update_deployment_state", "policy_id", "policy_name", "feature_update_version")
	t.Source("intune.quality_update_summary")
	policySummary(t, quality, "ExpediteQUReleaseDate", qualityID, qualityPolicy, releaseDate)
	quality.emit(t, "intune.quality_update_summary.devices", "{device}", "update_deployment_state", "policy_id", "policy_name", "expedite_release_date")
	t.Source("intune.driver_update_summary")
	t.Rows(1) // One driver policy row expands into four states.
	driver.emit(t, "intune.driver_update_summary.devices", "{device}", "update_deployment_state", "policy_id", "policy_name")
}

// The pinned feature and quality summary collectors read one selected
// policy row and expand the three count columns into separate gauges.
func policySummary(t *common.Tick, states counts, dimension, id, name, version string) {
	t.Rows(1)
	count := func(state string) string { return strconv.Itoa(states[[4]string{state, id, name, version}]) }
	t.ReportRow([]string{"PolicyId", "PolicyName", dimension, "CountDevicesInProgressStatus", "CountDevicesErrorStatus", "CountDevicesSuccessStatus"},
		id, name, version, count("in_progress"), count("error"), count("success"))
}

func windowsUpdates(t *common.Tick) {
	const transport = common.TransportGraph
	policies, deployments := counts{}, counts{}
	for _, category := range []string{"quality", "driver"} {
		policyID := objectID(t, "wufb-policy", category)
		audience := objectID(t, "wufb-audience", category)
		// Create a distinct deployment-service policy for each category.
		// One approval rule per policy models its bounded content filter.
		created := time.Date(2025, time.October, 1, 0, 0, 0, 0, time.UTC)
		if created.After(t.Now) {
			continue
		}
		// graph2otel's log path joins list attributes with "," and stamps
		// flags as "true"/"false" strings, so each single-item list is its item.
		a := map[string]any{
			"policy_id": policyID, "audience_id": audience, "created_date_time": timestamp(created),
			"auto_enrollment_update_categories": category, "compliance_change_rule_types": "contentApprovalRule",
			"content_filter_types": category + "UpdateFilter", "deployment_start_delays": "P1D",
		}
		if category == "quality" {
			a["content_filter_classifications"], a["content_filter_cadences"] = "security", "monthly"
			a["offer_as_optional"], a["is_hotpatch_enabled"] = "false", "true"
			a["rules_never_evaluated"] = int64(0)
			a["rule_last_evaluated_date_times"] = timestamp(t.Now.UTC().Truncate(24 * time.Hour))
		} else {
			a["offer_while_recommended_by"] = "microsoft"
			a["rules_never_evaluated"] = int64(1)
		}
		policies.add(1, category)
		snapshot(t, transport, "intune.windows_update_policy", fmt.Sprintf("windows update policy %s: auto_enrollment=%s rules=1", policyID, category), otlp.SeverityInfo, a)

		entryType := category + "UpdateCatalogEntry"
		id := objectID(t, "wufb-deployment", category)
		effective, requested, severity := "offering", "offering", otlp.SeverityInfo
		b := map[string]any{
			"deployment_id": id, "audience_id": audience, "created_date_time": timestamp(created),
			"last_modified_date_time": timestamp(created), "update_content_type": "catalogContent", "catalog_entry_type": entryType,
		}
		if category == "quality" {
			b["update_classification"], b["update_cadence"] = "security", "monthly"
			b["is_expeditable"], b["is_expedited"], b["is_readiness_test"] = "true", "true", "false"
			b["days_until_forced_reboot"] = int64(0)
			b["update_release_date_time"] = timestamp(created.AddDate(0, 0, -7))
		} else {
			b["catalog_entry_id"], b["display_name"] = objectID(t, "wufb-content", category), "Workstation driver bundle"
			effective, severity = "paused", otlp.SeverityWarn
			b["deployment_state_reasons"] = "safeguardHold"
		}
		b["deployment_effective_state"], b["deployment_requested_state"], b["deployment_state_matches_request"] = effective, requested, strconv.FormatBool(effective == requested)
		deployments.add(1, effective, requested, entryType)
		snapshot(t, transport, "intune.windows_update_deployment", fmt.Sprintf("windows update deployment %s: effective=%s requested=%s", id, effective, requested), severity, b)
	}
	policies.emit(t, "intune.windows_updates.update_policies", "{policy}", "update_category")
	deployments.emit(t, "intune.windows_updates.deployments", "{deployment}", "deployment_effective_state", "deployment_requested_state", "catalog_entry_type")
}
