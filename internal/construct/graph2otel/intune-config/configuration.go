// SPDX-License-Identifier: AGPL-3.0-only

package intuneconfig

import (
	"strconv"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type policy struct {
	id, name, platform, odata string
	devices                   []device
}

func (e *estate) policies() []policy {
	// Keep the policy catalogue small: one standard configuration rollout
	// per work-computer platform, not a policy for each user or site.
	const windows, mac = "Windows workstation settings", "Mac workstation settings"
	return []policy{
		{entityID("intune-config-policy", e.tenant, windows), windows, "Windows10", "windows_general", e.windows},
		{entityID("intune-config-policy", e.tenant, mac), mac, "MacOS", "macos_general", e.macs},
	}
}

type assignmentState struct {
	report, code, overview string
	warning                bool
}

func assignment(d device) assignmentState {
	// A staged rollout leaves a few machines waiting for a check-in or
	// reporting a configuration error. Ineligible machines are not failures.
	switch d.cohort {
	case 0, 1:
		return assignmentState{"Pending", "0", "pending", false}
	case 2:
		return assignmentState{"Conflict", "6", "failed", true}
	case 7:
		return assignmentState{"Error", "5", "error", true}
	case 3:
		return assignmentState{"NotApplicable", "1", "not_applicable", false}
	default:
		return assignmentState{"Succeeded", "2", "success", false}
	}
}

func configProfiles(t *common.Tick, e *estate, _ common.Transport) {
	var inventory, versions, summaries []otlp.NumberPoint
	t.Rows(len(e.policies()))
	for _, p := range e.policies() {
		inventory = append(inventory, point(1, attrs{"odata_type": p.odata}))
		versions = append(versions, point(1, attrs{"profile_name": p.name}))
		counts := map[string]int{}
		for _, d := range p.devices {
			counts[assignment(d).overview]++
		}
		labels := []string{"success", "pending", "failed", "error", "not_applicable"}
		var values []int
		for _, label := range labels {
			values = append(values, counts[label])
		}
		summaries = append(summaries, statePoints("state", labels, values, attrs{"profile_name": p.name})...)
	}
	gauge(t, "config_profile.status", "{profile}", summaries...)
	gauge(t, "config_profile.count", "{profile}", inventory...)
	gauge(t, "config_profile.version", "1", versions...)
}

func assignmentAttrs(p policy, d device, status string) attrs {
	a := attrs{"policy_id": p.id, "policy_name": p.name,
		"device_name": d.name, "report_status": status}
	if d.id != "" {
		a["device_id"] = d.id
	}
	// While enrollment is pending a device can have an assignment without a
	// signed-in user on the report, despite already having an inventory owner.
	if d.cohort >= 2 && d.user.UPN != "" {
		a["upn"] = d.user.UPN
	}
	return a
}

func configAssignments(t *common.Tick, e *estate, transport common.Transport) {
	var counts bucketCounts[[2]string]
	for _, p := range e.policies() {
		for _, d := range p.devices {
			s := assignment(d)
			counts.add([2]string{s.report, p.platform}, 1)
			a := assignmentAttrs(p, d, s.report)
			a["assignment_status_code"], a["policy_platform"], a["policy_type"] = s.code, p.platform, "Endpoint Security"
			twin(t, transport, "config_assignment_status", "Intune config policy assignment status", s.warning, a)
		}
	}
	gauge(t, "config_assignment_status.assignments", "{assignment}", counts.points(func(k [2]string) attrs {
		return attrs{"report_status": k[0], "policy_platform": k[1]}
	})...)
}

func configProfileDeviceStatus(t *common.Tick, e *estate, transport common.Transport) {
	var counts bucketCounts[string]
	for _, p := range e.policies() {
		for _, d := range p.devices {
			s := assignment(d)
			counts.add(s.report, 1)
			a := assignmentAttrs(p, d, s.report)
			a["unified_policy_type"] = "GroupPolicyConfiguration"
			// PolicyStatus is not AssignmentStatus. Use only the distinct
			// report's sourced pairs, not codes from the assignment report.
			switch s.report {
			case "Succeeded":
				a["policy_status"] = "2"
			case "Conflict":
				a["policy_status"] = "5"
			}
			twin(t, transport, "config_profile_device_status", "Intune configuration profile device status", s.warning, a)
		}
	}
	gauge(t, "config_profile_device_status.devices", "{device}", counts.points(func(k string) attrs { return attrs{"report_status": k} })...)
}

func configSettingStatus(t *common.Tick, e *estate, transport common.Transport) {
	var totals [3]int
	for _, p := range e.policies() {
		// One modelled setting per configuration, with status results only
		// from machines that have evaluated it. Pending/not-applicable devices
		// have no measurement in this report's three columns.
		var counts [3]int
		for _, d := range p.devices {
			switch assignment(d).report {
			case "Succeeded":
				counts[0]++
			case "Error":
				counts[1]++
			case "Conflict":
				counts[2]++
			}
		}
		if counts[0]+counts[1]+counts[2] == 0 {
			continue
		}
		const setting = "Screen lock timeout"
		twin(t, transport, "config_setting_status", "Intune configuration-policy per-setting device summary", counts[1]+counts[2] > 0, attrs{
			"policy_id": p.id, "setting_id": entityID("intune-config-setting", p.id, setting), "setting_name": setting,
			"compliant_device_count": strconv.Itoa(counts[0]), "error_device_count": strconv.Itoa(counts[1]), "conflict_device_count": strconv.Itoa(counts[2]),
		})
		for i, n := range counts {
			totals[i] += n
		}
	}
	if totals[0]+totals[1]+totals[2] > 0 {
		gauge(t, "config_setting_status.devices", "{device}", statePoints("setting_device_status", []string{"compliant", "error", "conflict"}, totals[:], nil)...)
	}
}

func gpoAnalytics(t *common.Tick, _ *estate, _ common.Transport) {
	// Two small legacy policy reports illustrate a completed and a partial
	// migration assessment; percentages are ratios of settings, not devices.
	var ready, percents, configs []otlp.NumberPoint
	for _, r := range []struct {
		name, readiness, ingestion string
		supported, total           int
	}{
		{"Workstation defaults", "complete", "builtIn", 8, 8},
		{"Office preferences", "partial", "custom", 6, 8},
	} {
		t.Rows(1)
		ready = append(ready, point(1, attrs{"report_name": r.name, "readiness": r.readiness}))
		percent := otlp.NumberPoint{Value: 100 * float64(r.supported) / float64(r.total), Attrs: attrs{"report_name": r.name}}
		percents = append(percents, percent)
		configs = append(configs, point(1, attrs{"ingestion_type": r.ingestion}))
	}
	gauge(t, "gpo.migration_readiness", "{report}", ready...)
	gauge(t, "gpo.supported_settings_percent", "%", percents...)
	gauge(t, "gpo.config.count", "{config}", configs...)
}

func settingsCatalog(t *common.Tick, e *estate, _ common.Transport) {
	t.Rows(4) // Two policies and the migrated and legacy intents.
	// The migrated Windows intent is counted only in Settings Catalog. Its
	// device-state summary remains observable, as does the distinct legacy intent.
	gauge(t, "settings_catalog.policy.count", "{policy}",
		point(1, attrs{"platform": "windows10", "technology": "mdm", "template_family": "endpointSecurityDiskEncryption"}),
		point(1, attrs{"platform": "iOS", "technology": "mdm", "template_family": "none"}))
	gauge(t, "intent.count", "{intent}", point(1, attrs{"migrating": false}))
	var increments [7]int
	var baselines [6]int
	for _, d := range e.windows {
		switch d.cohort {
		case 0, 1:
			increments[6]++
			baselines[5]++
		case 2:
			increments[3]++
			baselines[2]++
		case 3:
			increments[5]++
			baselines[4]++
		case 5, 6:
			increments[1]++
			baselines[1]++
		default:
			increments[0]++
			baselines[0]++
		}
	}
	var intentPoints []otlp.NumberPoint
	for _, name := range []string{"Legacy workstation protection", "Migrated disk protection"} {
		intentPoints = append(intentPoints, statePoints("compliance_status", []string{"compliant", "non_compliant", "remediated", "error", "conflict", "not_applicable", "unknown"}, increments[:], attrs{"intent_name": name})...)
	}
	gauge(t, "intent.devices", "{device}", intentPoints...)
	gauge(t, "security_baseline.devices", "{device}", statePoints("state", []string{"secure", "not_secure", "error", "conflict", "not_applicable", "unknown"}, baselines[:], attrs{"baseline_name": "Workstation protection baseline"})...)
}
