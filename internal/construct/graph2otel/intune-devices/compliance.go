// SPDX-License-Identifier: AGPL-3.0-only

package intunedevices

import (
	"fmt"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

func compliance(t *common.Tick, _ common.Transport, devices []device) {
	// Fleet summary, baseline policy, device and user overviews.
	t.Rows(4)
	var fleet, policy, settings, version buckets
	for _, state := range []string{"compliant", "non_compliant", "in_grace_period", "config_manager", "unknown", "not_applicable", "remediated", "error", "conflict"} {
		fleet.add(0, state)
	}
	var platforms buckets
	for _, d := range devices {
		platforms.add(0, d.settingPlatform())
	}
	for os := range platforms {
		t.Rows(1) // One encryption setting summary for this platform.
		for _, state := range []string{"compliant", "non_compliant", "unknown", "not_applicable", "remediated", "error", "conflict"} {
			settings.add(0, os[0], encryptionSetting, state)
		}
	}
	for _, state := range []string{"success", "pending", "failed", "error", "not_applicable"} {
		policy.add(0, baselinePolicy, state)
	}
	for _, d := range devices {
		fleetState, policyState, settingState := d.complianceBucket(t.Now), "success", "compliant"
		switch d.complianceAt(t.Now) {
		case "unknown":
			// The reported tenant count includes unassigned devices; policy
			// summaries and settings are over assigned devices only.
			fleet.add(1, fleetState)
			continue
		case "inGracePeriod":
			policyState, settingState = "pending", "unknown"
		case "noncompliant":
			fleetState, policyState, settingState = "non_compliant", "failed", "non_compliant"
		}
		fleet.add(1, fleetState)
		policy.add(1, baselinePolicy, policyState)
		settings.add(1, d.settingPlatform(), encryptionSetting, settingState)
	}
	version.add(1, baselinePolicy)
	fleet.emit(t, "intune.compliance.devices", "{device}", "state")
	policy.emit(t, "intune.compliance.policy.devices", "{device}", "policy_name", "state")
	// A single enrolled device per person makes the user and device
	// distributions equal; this is not true of a multi-device estate.
	policy.emit(t, "intune.compliance.policy.users", "{user}", "policy_name", "state")
	version.emit(t, "intune.compliance.policy.version", "1", "policy_name")
	settings.emit(t, "intune.compliance.setting.devices", "{device}", "platform", "setting_name", "state")
}

func (d device) settingPlatform() string {
	if d.os == "Windows" {
		return "windows10"
	}
	return "macOS"
}

func withoutPolicy(t *common.Tick, transport common.Transport, devices []device) {
	var counts buckets
	for _, d := range devices {
		if d.compliance != "unknown" {
			continue
		}
		counts.add(1, d.os)
		a := d.identity()
		a["os"], a["os_version"], a["owner_type"], a["compliance_state"] = d.os, d.version, "company", d.compliance
		twin(t, transport, "intune.devices_without_compliance_policy", "Intune device without a compliance policy", true, a)
	}
	counts.emit(t, "intune.devices_without_compliance_policy.devices", "{device}", "os")
}

func noncompliantSettings(t *common.Tick, transport common.Transport, devices []device) {
	var counts buckets
	for _, d := range devices {
		if d.complianceAt(t.Now) != "noncompliant" {
			continue
		}
		counts.add(1, d.os, "not_compliant")
		a := d.identity()
		a["os"], a["os_version"], a["policy_name"] = d.os, d.version, baselinePolicy
		a["setting_name"], a["setting_display_name"] = "StorageRequireEncryption", encryptionSetting
		a["setting_status"], a["setting_status_code"] = "not_compliant", "4"
		twin(t, transport, "intune.noncompliant_setting", "Intune noncompliant setting", true, a)
	}
	counts.emit(t, "intune.noncompliant_settings.count", "{setting}", "os", "setting_status")
}

func encryption(t *common.Tick, transport common.Transport, devices []device) {
	var states, policy buckets
	for _, d := range devices {
		state, readiness, policyState := "encrypted", "ready", "compliant"
		if !d.encrypted {
			state, policyState = "notEncrypted", "nonCompliant"
		}
		if d.compliance == "unknown" {
			policyState = "notAssigned"
		}
		if d.os == "macOS" {
			readiness = "notReady"
		}
		states.add(1, d.kind, readiness, state)
		policy.add(1, policyState)
		a := map[string]any{"device_id": d.id, "device_name": d.name, "user_principal_name": d.user.UPN, "os_version": d.version,
			"device_type": d.kind, "encryption_state": state, "encryption_readiness_state": readiness, "encryption_policy_setting_state": policyState}
		if d.os == "Windows" {
			a["tpm_specification_version"] = tpmSpec
			if !d.encrypted {
				a["advanced_bitlocker_states"] = "osVolumeUnprotected"
			}
		}
		body := fmt.Sprintf("device encryption %s: encryption_state=%s readiness=%s policy=%s", d.name, state, readiness, policyState)
		twin(t, transport, "intune.device_encryption", body, !d.encrypted, a)
	}
	states.emit(t, "intune.device_encryption.devices", "{device}", "device_type", "encryption_readiness_state", "encryption_state")
	policy.emit(t, "intune.device_encryption.policy_state", "{device}", "encryption_policy_setting_state")
}

func enrollment(t *common.Tick, _ common.Transport, _ []device) {
	t.Rows(3)
	var count, priority, version buckets
	for i, cfg := range []struct{ typ, name string }{
		{"limit", "Default device enrolment limit"},
		{"platform_restrictions", "Workstation enrolment restrictions"},
		{"esp", "Workstation enrolment status page"},
	} {
		count.add(1, cfg.typ)
		priority.add(int64(i), cfg.name, cfg.typ)
		version.add(1, cfg.name)
	}
	count.emit(t, "intune.enrollment_config.count", "{config}", "config_type")
	priority.emit(t, "intune.enrollment_config.priority", "1", "config_name", "config_type")
	version.emit(t, "intune.enrollment_config.version", "1", "config_name")
}

func detectedApps(t *common.Tick, _ common.Transport, devices []device) {
	var counts, catalog buckets
	for i, d := range devices {
		platform := d.platform
		if d.os == "macOS" {
			platform = "macOS"
		} // detectedApp.platform is raw, not managedDevices' bucket
		// Managed laptops carry the standard office bundle; two browser
		// versions coexist during an ordinary staged upgrade.
		for _, app := range []string{"Work Browser", "Office Editor", "Document Viewer"} {
			version := "stable"
			if app == "Work Browser" && i%5 == 0 {
				version = "previous"
			}
			catalog.add(1, app, platform, version)
			counts.add(1, app, platform)
		}
	}
	counts.emit(t, "intune.detected_apps.device_count", "{device}", "app_name", "platform")
	t.Rows(len(catalog))
	scalar(t, "intune.detected_apps.catalog_size", "{app}", len(catalog))
}
