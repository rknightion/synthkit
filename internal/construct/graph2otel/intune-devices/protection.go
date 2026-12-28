// SPDX-License-Identifier: AGPL-3.0-only

package intunedevices

import (
	"fmt"
	"strconv"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

const exportDateTime = "2006-01-02 15:04:05.0000000"

func bootSecurity(t *common.Tick, transport common.Transport, devices []device) {
	var counts buckets
	for _, d := range devices {
		if d.os != "Windows" || d.lastSync(t.Now).IsZero() {
			continue
		}
		const reportOS = "Windows 11"
		bitlocker := "Enabled"
		if !d.encrypted {
			bitlocker = "Disabled"
		}
		a := d.identity()
		a["intune_user_id"], a["os"], a["tpm_version"] = d.user.ID, reportOS, "2"
		a["health_cert_issued_date"] = d.lastSync(t.Now).Format(exportDateTime)
		a["attestation_error"], a["aik_key"], a["dep_policy"] = "Success", "Present", "0"
		a["boot_debugging_status"], a["os_kernel_debugging_status"], a["safe_mode_status"] = "Disabled", "Disabled", "False"
		a["winpe_status"], a["elam_driver_loaded_status"] = "NotActive", "Enabled"
		for _, facet := range []struct{ name, key, state string }{
			{"bitlocker", "bitlocker_status", bitlocker},
			{"secure_boot", "secure_boot_status", "Enabled"},
			{"code_integrity", "code_integrity_status", "Enforce"},
			{"vsm", "vsm_status", "Enabled"},
			{"firmware_protection", "firmware_protection_status", "NotApplicable"},
		} {
			a[facet.key] = facet.state
			counts.add(1, reportOS, facet.name, facet.state)
		}
		twin(t, transport, "intune.device_boot_security", "Intune device boot-security posture", false, a)
	}
	counts.emit(t, "intune.device_boot_security.devices", "{device}", "os", "posture", "status")
}

func attestation(t *common.Tick, transport common.Transport, devices []device) {
	var counts buckets
	for _, d := range devices {
		if d.os != "Windows" || d.lastSync(t.Now).IsZero() {
			continue
		}
		counts.add(1, "Completed", d.os)
		a := d.identity()
		a["attestation_status"], a["os"], a["os_version"], a["model"] = "Completed", d.os, d.version, model
		a["tpm_version"], a["ownership"] = tpmSpec, "1"
		a["last_checkin"] = d.lastSync(t.Now).Format(exportDateTime)
		twin(t, transport, "intune.device_attestation", "Intune device TPM attestation status", false, a)
	}
	counts.emit(t, "intune.device_attestation.devices", "{device}", "attestation_status", "os")
}

func firewall(t *common.Tick, transport common.Transport, devices []device) {
	var counts buckets
	for _, d := range devices {
		if d.os != "Windows" || d.lastSync(t.Now).IsZero() {
			continue
		}
		const enabled = "0"
		counts.add(1, enabled)
		a := d.identity()
		a["firewall_status"] = enabled
		a["last_reported_date_time"] = d.lastSync(t.Now).Format(exportDateTime)
		twin(t, transport, "intune.firewall_status", "Intune device firewall status", false, a)
	}
	counts.emit(t, "intune.firewall_status.devices", "{device}", "firewall_status")
}

func (d device) defenderStatus() (raw, label, code string) {
	if d.signatureOverdue {
		return "avSignaturesOutOfDate", "av_signatures_out_of_date", "32"
	}
	return "noStatusFlagsSet", "no_status_flags_set", "524288"
}

func defenderAgents(t *common.Tick, transport common.Transport, devices []device) {
	var counts, statuses buckets
	for _, d := range devices {
		if d.os != "Windows" || d.lastSync(t.Now).IsZero() {
			continue
		}
		_, label, code := d.defenderStatus()
		statuses.add(1, label)
		if !d.signatureOverdue {
			t.Rows(1)
			continue
		}
		counts.add(1, "signature_update_overdue")
		a := d.identity()
		a["device_state"], a["device_state_code"], a["product_status"], a["product_status_code"] = "Clean", "0", label, code
		a["signature_update_overdue"], a["real_time_protection_enabled"], a["network_inspection_system_enabled"] = "True", "True", "True"
		a["tamper_protection_enabled"], a["malware_protection_enabled"] = "True", "True"
		twin(t, transport, "intune.defender_agent", "Intune Defender agent health row", true, a)
	}
	counts.emit(t, "intune.defender_agents.count", "{device}", "signal")
	statuses.emit(t, "intune.defender_agents.product_status", "{device}", "status")
}

func malware(t *common.Tick, transport common.Transport, devices []device) {
	var signals, statuses, severities, categories buckets
	for _, flag := range []string{"malware_protection_enabled", "real_time_protection_enabled", "signature_update_overdue", "quick_scan_overdue", "full_scan_overdue", "tamper_protection_enabled"} {
		signals.add(0, flag)
	}
	// The pinned collector only fans out the per-device sweep for at
	// most 3,000 Windows devices. The overview is independent of the sweep.
	const sweepLimit = 3000
	windows := 0
	for _, d := range devices {
		if d.os == "Windows" {
			windows++
		}
	}
	var detected int
	for _, d := range devices {
		if d.os != "Windows" || d.lastSync(t.Now).IsZero() {
			continue
		}
		if d.detected {
			detected++
			severities.add(1, "low")
			categories.add(1, "trojan")
		}
		if windows > sweepLimit {
			continue
		}
		raw, label, _ := d.defenderStatus()
		t.GraphLookups(1) // One successful protection-state request.
		statuses.add(1, label)
		for _, flag := range []string{"malware_protection_enabled", "real_time_protection_enabled", "tamper_protection_enabled"} {
			signals.add(1, flag)
		}
		if d.signatureOverdue {
			signals.add(1, "signature_update_overdue")
		}
		a := map[string]any{"device_id": d.id, "product_status": label, "product_status_raw": raw,
			"malware_protection_enabled": "true", "real_time_protection_enabled": "true", "network_inspection_system_enabled": "true",
			"tamper_protection_enabled": "true", "signature_update_overdue": strconv.FormatBool(d.signatureOverdue),
			"quick_scan_overdue": "false", "full_scan_overdue": "false", "reboot_required": "false", "full_scan_required": "false", "is_virtual_machine": "false"}
		body := fmt.Sprintf("device %s: malware_protection_enabled=true real_time_protection_enabled=true product_status=%s", d.id, raw)
		twin(t, transport, "intune.device_malware_state", body, d.signatureOverdue, a)
	}
	// The source clears both snapshots when no Windows device reported
	// protection state, even for a fleet below the sweep threshold.
	if len(statuses) > 0 {
		signals.emit(t, "intune.defender.protection_state", "{device}", "signal")
		statuses.emit(t, "intune.defender.product_status", "{device}", "status")
	}
	severities.emit(t, "intune.malware.overview.by_severity", "{detection}", "severity")
	categories.emit(t, "intune.malware.overview.by_category", "{device}", "category")
	scalar(t, "intune.malware.overview.detected_devices", "{device}", detected)
	scalar(t, "intune.malware.overview.total", "{detection}", detected)
}

func hardware(t *common.Tick, transport common.Transport, devices []device) {
	t.GraphBatch(len(devices))
	var counts, tpm, guard, storage buckets
	seed := t.World.Seed
	for _, d := range devices {
		counts.add(1, d.platform, manufacturer)
		a := map[string]any{"device_id": d.id, "device_name": d.name, "operating_system": d.os, "manufacturer": manufacturer,
			"is_shared_device": "false", "is_supervised": strconv.FormatBool(d.os == "macOS"), "product_name": model}
		spec, state := "unknown", "unknown"
		if d.os == "Windows" {
			spec, state = tpmSpec, "running"
			a["tpm_specification_version"], a["vbs_state"], a["credential_guard_state"] = spec, state, state
			a["operating_system_product_type"] = "48"
		}
		tpm.add(1, spec)
		guard.add(1, state, state)
		if !d.lastSync(t.Now).IsZero() {
			// A 512 GB laptop drive has a bounded profile-dependent occupancy.
			const total int64 = 512_000_000_000
			free := total * int64(30+(d.ordinal+int(seed%41))%41) / 100
			storage.add(total, d.platform, "total")
			storage.add(free, d.platform, "free")
			a["total_storage_bytes"], a["free_storage_bytes"] = strconv.FormatInt(total, 10), strconv.FormatInt(free, 10)
		}
		body := fmt.Sprintf("device hardware %s: operating_system=%s manufacturer=%s tpm_specification_version=%s", d.name, d.os, manufacturer, spec)
		twin(t, transport, "intune.device_hardware", body, false, a)
	}
	counts.emit(t, "intune.hardware_inventory.devices", "{device}", "operating_system", "manufacturer")
	tpm.emit(t, "intune.hardware_inventory.tpm_devices", "{device}", "tpm_specification_version")
	guard.emit(t, "intune.hardware_inventory.device_guard_devices", "{device}", "vbs_state", "credential_guard_state")
	storage.emit(t, "intune.hardware_inventory.storage_bytes", "By", "operating_system", "storage_state")
}
