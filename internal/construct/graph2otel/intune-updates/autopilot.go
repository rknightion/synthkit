// SPDX-License-Identifier: AGPL-3.0-only

package intuneupdates

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strconv"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// One work machine per user, matching the I1 managed-device fixture. The
// 20% Mac cohort is excluded from every Windows-only collector in this family.
type device struct {
	serial  string
	ordinal int
	cohort  int
	seed    uint64
}

type reportTarget struct {
	id        devicefacts.IntuneManagedDeviceID
	name, upn string
}

// Only the sourced report and event projectors get the optional managed join.
// The registration collector sees the modelled fleet, not these references.
type reportTargets []reportTarget

func (r reportTargets) forDevice(d device) reportTarget {
	if d.ordinal >= len(r) {
		return reportTarget{}
	}
	return r[d.ordinal]
}

func windowsFleet(w *common.World) []device {
	fleet := make([]device, 0, len(w.Users))
	for i, u := range w.Users {
		cohort := devicefacts.CohortAt(w.Seed, i)
		if !cohort.IsWindows() {
			continue
		}
		// Keep the old replacement phase independent of target availability
		// and of the roster's identity recipe. Registration counts use the
		// modelled Windows estate, not an identity join to this roster.
		b := idHash("intune-managed-device", w.TenantID, u.ID)
		fleet = append(fleet, device{serial: fmt.Sprintf("FICTIONAL-%06d", i+1), ordinal: i, cohort: int(cohort), seed: binary.BigEndian.Uint64(b[16:24])})
	}
	return fleet
}

func idHash(kind, tenantID, key string) [32]byte {
	return sha256.Sum256([]byte(kind + "\x00" + tenantID + "\x00" + key))
}

func guid(b [32]byte) string {
	b[6] = b[6]&0x0f | 0x80
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func objectID(t *common.Tick, kind, key string) string {
	return guid(idHash("intune-updates-"+kind, t.World.TenantID, key))
}

func (d reportTarget) stampTarget(attrs map[string]any) {
	if d.id != "" {
		attrs["device_id"] = string(d.id)
	}
}

func (d reportTarget) attrs() map[string]any {
	attrs := map[string]any{}
	d.stampTarget(attrs)
	if d.name != "" {
		attrs["device_name"] = d.name
	}
	if d.upn != "" {
		attrs["upn"] = d.upn
	}
	return attrs
}

// A work laptop is normally prepared once at issue or refresh. A three-year
// replacement cycle spreads those operations across the estate instead of
// making every inventory row a new enrolment at each poll.
const replacementCycle = 3 * 365 * 24 * time.Hour

func (d device) lastPreparation(now time.Time) time.Time {
	phase := time.Duration(d.seed%uint64(replacementCycle/time.Second)) * time.Second
	return now.Add(-phase).Truncate(replacementCycle).Add(phase)
}

func (d device) preparation(at time.Time) (failed bool, duration int) {
	// A small tail of first-time device preparations fails at account setup.
	return (d.seed+uint64(at.Unix()/int64(replacementCycle/time.Second)))%100 < 3,
		240 + int(d.seed%660)
}

func autopilot(t *common.Tick, fleet []device) {
	devices, stale := counts{}, counts{}
	for _, d := range fleet {
		state, tag := "enrolled", "Standard"
		if d.cohort < 20 {
			tag = "Pilot"
		}
		at := d.lastPreparation(t.Now)
		failed, _ := d.preparation(at)
		if failed && t.Now.Sub(at) < 48*time.Hour {
			state = "failed"
		}
		// An off-network minority misses the pinned 30-day contact threshold.
		if d.cohort == 97 {
			stale.add(1, tag)
		}
		devices.add(1, state, tag)
	}
	devices.emit(t, "intune.autopilot.devices", "{device}", "enrollment_state", "group_tag")
	stale.emit(t, "intune.autopilot.stale_contact.count", "{device}", "group_tag")

	const profile = "Standard preparation"
	// One profile assigned to the managed Windows group; this counts groups, not devices.
	gauge(t, "intune.autopilot.profile.assignments", "{assignment}", 1, map[string]any{"profile_name": profile})
	gauge(t, "intune.autopilot.profile.count", "{profile}", 1, map[string]any{"device_type": "windows_pc", "preprovisioning_allowed": "true"})
	gauge(t, "intune.autopilot.profile.esp_timeout_minutes", "min", 60, map[string]any{"profile_name": profile})
	settings := counts{}
	settings.add(1, profile, "preprovisioning_allowed")
	settings.add(1, profile, "hardware_hash_extraction_enabled")
	settings.add(0, profile, "esp_hide_installation_progress")
	settings.add(0, profile, "esp_allow_device_use_before_install_complete")
	settings.add(0, profile, "esp_block_device_setup_retry_by_user")
	settings.add(1, profile, "esp_allow_log_collection_on_install_failure")
	settings.add(0, profile, "esp_allow_device_use_on_install_failure")
	settings.emit(t, "intune.autopilot.profile.setting", "1", "profile_name", "setting")

	// A daily partner registration sync with one failed run in a four-week
	// cycle is an operating assumption, not a claim about the Graph service.
	sync := t.Now.UTC().Add(-3 * time.Hour).Truncate(24 * time.Hour).Add(3 * time.Hour)
	successful, status := sync, "completed"
	if (uint64(sync.Unix()/86400)+t.World.Seed%28)%28 == 0 {
		successful, status = sync.Add(-24*time.Hour), "failed"
		attrs := map[string]any{"id": objectID(t, "registration", "settings"), "sync_status": status, "last_sync_date_time": timestamp(successful)}
		// An operator retries an unresolved registration sync after two hours.
		if retry := sync.Add(2 * time.Hour); !retry.After(t.Now) {
			attrs["last_manual_sync_trigger_date_time"] = timestamp(retry)
		}
		snapshot(t, common.TransportGraph, "intune.autopilot.sync", "windows autopilot device-registration sync status: failed", otlp.SeverityWarn, attrs)
	}
	gauge(t, "intune.autopilot.sync_age_seconds", "s", t.Now.Sub(successful).Seconds(), nil)
	gauge(t, "intune.autopilot.sync_status", "1", 1, map[string]any{"sync_status": status})
}

func deploymentReports(t *common.Tick, fleet []device, targets reportTargets) {
	deployments, apps, scripts := counts{}, counts{}, counts{}
	const transport = common.TransportReportExport
	appID, scriptID := objectID(t, "app", "office-suite"), objectID(t, "script", "workstation-settings")
	for _, d := range fleet {
		at := d.lastPreparation(t.Now)
		// Reports represent a recent preparation cohort, not the full managed estate.
		if t.Now.Sub(at) > 90*24*time.Hour {
			continue
		}
		failed, duration := d.preparation(at)
		status, phase, result, current, severity := "2", "6", "0", "4", otlp.SeverityInfo
		if failed {
			status, phase, result, current, severity = "3", "1796", "-2147023436", "2", otlp.SeverityWarn
		}
		target := targets.forDevice(d)
		a := target.attrs()
		enrolled, seconds := at.UTC().Format("2006-01-02 15:04:05.0000000"), strconv.Itoa(duration)
		a["serial_number"], a["enrollment_time"] = d.serial, enrolled
		a["deployment_status"], a["phase"], a["result_code"] = status, phase, result
		a["current_provisioning_phase"], a["deployment_duration_seconds"] = current, seconds
		deployments.add(1, status)
		t.Source("intune.autopilot_deployment")
		if target.id != "" {
			t.ReportRow([]string{"DeviceId", "DeviceName", "SerialNumber", "UPN", "EnrollmentTimeInUtc", "CurrentProvisioningPhase", "DeploymentStatus", "DeploymentDurationTimeInSeconds", "Phase", "ResultCode"},
				string(target.id), target.name, d.serial, target.upn, enrolled, current, status, seconds, phase, result)
		}
		snapshot(t, transport, "intune.autopilot_deployment", "Intune Autopilot device-preparation deployment status", severity, a)

		// A single office suite and a setup script are assigned during preparation.
		// App installs can succeed even if later account setup fails.
		const appName, appType, selected, installStatus, scriptName = "Workstation office suite", "OfficeSuiteApp", "True", "2", "Workstation settings"
		apps.add(1, installStatus)
		app := map[string]any{
			"application_id": appID, "app_name": appName, "app_type": appType,
			"is_admin_selected": selected, "policy_install_status": installStatus,
		}
		target.stampTarget(app)
		t.Source("intune.autopilot_deployment_apps")
		if target.id != "" {
			t.ReportRow([]string{"DeviceId", "ApplicationId", "ApplicationName", "AppType", "IsAdminSelected", "PolicyInstallStatus"},
				string(target.id), appID, appName, appType, selected, installStatus)
		}
		snapshot(t, transport, "intune.autopilot_deployment_apps", "Intune Autopilot device-preparation app install status", otlp.SeverityInfo, app)
		scripts.add(1, installStatus)
		script := map[string]any{
			"policy_id": scriptID, "display_name": scriptName, "policy_install_status": installStatus,
		}
		target.stampTarget(script)
		t.Source("intune.autopilot_deployment_scripts")
		if target.id != "" {
			t.ReportRow([]string{"DeviceId", "PolicyId", "DisplayName", "PolicyInstallStatus"}, string(target.id), scriptID, scriptName, installStatus)
		}
		snapshot(t, transport, "intune.autopilot_deployment_scripts", "Intune Autopilot device-preparation script execution status", otlp.SeverityInfo, script)
	}
	t.Source("intune.autopilot_deployment")
	deployments.emit(t, "intune.autopilot_deployment.deployments", "{device}", "deployment_status")
	t.Source("intune.autopilot_deployment_apps")
	apps.emit(t, "intune.autopilot_deployment_apps.installs", "{app}", "policy_install_status")
	t.Source("intune.autopilot_deployment_scripts")
	scripts.emit(t, "intune.autopilot_deployment_scripts.executions", "{script}", "policy_install_status")
}

func autopilotEvents(t *common.Tick, fleet []device, targets reportTargets) {
	clock := common.Clock{Interval: 20 * time.Minute}
	from, to := clock.EventWindow(t.Now.Truncate(clock.Interval))
	for _, d := range fleet {
		at := d.lastPreparation(to)
		if !at.After(from) {
			continue
		}
		failed, duration := d.preparation(at)
		state, account, severity := "success", "success", otlp.SeverityInfo
		if failed {
			state, account, severity = "failed", "failed", otlp.SeverityError
		}
		a := map[string]any{
			"id": ledger.NewEventGUID(), "device_serial_number": d.serial, "enrollment_type": "windowsAzureADJoin",
			"deployment_state": state, "device_setup_status": "success", "account_setup_status": account,
			"deployment_duration_seconds": float64(duration), "device_setup_duration_seconds": float64(duration) / 2,
		}
		target := targets.forDevice(d)
		target.stampTarget(a)
		if failed {
			a["enrollment_failure_details"] = "aadJoinFailed"
		} else {
			a["account_setup_duration_seconds"] = float64(duration) / 3
		}
		t.EventRow(at)
		t.Emitter.Log(common.TransportGraph, otlp.LogRecord{EventName: "intune.autopilot_event", Time: at, Severity: severity, Attrs: a,
			Body: fmt.Sprintf("autopilot event for %s: deployment=%s device_setup=success account_setup=%s", cmp.Or(string(target.id), d.serial, "unknown device"), state, account)})
	}
}
