// SPDX-License-Identifier: AGPL-3.0-only

package intuneconfig

import (
	"fmt"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const healthScript = "Workstation health check"

type runState struct {
	detection, remediation string
}

func remediation(d device) runState {
	// A daily maintenance check mostly finds no issue. The small exception
	// cohorts represent pending, failed, repaired and deferred machines.
	switch d.cohort {
	case 0, 1:
		return runState{"pending", "unknown"}
	case 2:
		return runState{"scriptError", "skipped"}
	case 3:
		return runState{"notApplicable", "skipped"}
	case 5, 6:
		return runState{"fail", "success"}
	case 7:
		return runState{"fail", "skipped"}
	case 8:
		return runState{"fail", "scriptError"}
	default:
		return runState{"success", "skipped"}
	}
}

func scripts(t *common.Tick, e *estate, _ common.Transport) {
	var platformPoints []otlp.NumberPoint
	for _, platform := range []struct {
		os, name string
		devices  []device
	}{
		{"windows", "Windows workstation inventory", e.windows},
		{"macos", "Mac workstation inventory", e.macs},
	} {
		if len(platform.devices) == 0 {
			continue
		}
		t.GraphLookups(1) // Script run summary.
		t.Rows(1)
		var success, failed int
		for _, d := range platform.devices {
			if d.cohort < 2 {
				continue
			} // not checked in yet, no recorded run
			if d.cohort%37 == 2 {
				failed++
			} else {
				success++
			}
		}
		platformPoints = append(platformPoints, point(success, attrs{"os": platform.os, "run_state": "success", "script_name": platform.name, "target": "device"}),
			point(failed, attrs{"os": platform.os, "run_state": "error", "script_name": platform.name, "target": "device"}),
			point(0, attrs{"os": platform.os, "run_state": "success", "script_name": platform.name, "target": "user"}),
			point(0, attrs{"os": platform.os, "run_state": "error", "script_name": platform.name, "target": "user"}))
	}
	gauge(t, "script.run_summary", "{run}", platformPoints...)

	t.GraphLookups(1)
	t.Rows(1) // Health script.
	var detected [5]int
	var outcomes [4]int
	for _, d := range e.windows {
		r := remediation(d)
		switch r.detection {
		case "success":
			detected[0]++
		case "fail":
			detected[1]++
			switch r.remediation {
			case "success":
				outcomes[0]++
			case "skipped":
				outcomes[1]++
			case "scriptError":
				outcomes[3]++
			}
		case "scriptError":
			detected[2]++
		case "pending":
			detected[3]++
		case "notApplicable":
			detected[4]++
		}
	}
	points := statePoints("state", []string{"no_issue", "issue_detected", "error", "pending", "not_applicable"}, detected[:], attrs{"phase": "detection", "script_name": healthScript})
	points = append(points, statePoints("state", []string{"remediated", "skipped", "reoccurred", "error"}, outcomes[:], attrs{"phase": "remediation", "script_name": healthScript})...)
	gauge(t, "remediation.summary", "{device}", points...)
	// The same issue cohort was the only one repaired in this model's trailing
	// 30 days. This is a distinct-device snapshot gauge, not a lifetime counter.
	gauge(t, "remediation.remediated_cumulative_devices", "{device}", point(outcomes[0], attrs{"script_name": healthScript}))
	gauge(t, "remediation.overview.script_count", "{script}", point(1, nil))
	gauge(t, "remediation.overview.remediated_device_count", "{device}", point(outcomes[0], nil))
}

func remediationRunStates(t *common.Tick, e *estate, transport common.Transport) {
	var counts bucketCounts[runState]
	id := entityID("intune-health-script", e.tenant, healthScript)
	for _, d := range e.windows {
		r := remediation(d)
		counts.add(r, 1)
		a := attrs{"remediation_id": id, "remediation_name": healthScript,
			"publisher": publisher, "device_name": d.name, "os": d.os, "os_version": d.version, "ownership": "company",
			"detection_state": r.detection, "remediation_state": r.remediation}
		if d.id != "" {
			a["device_id"] = d.id
		}
		if r.detection != "pending" {
			phase := time.Duration(d.index%8) * time.Hour
			sync := t.Now.Add(-phase).Truncate(8 * time.Hour).Add(phase).UTC().Format(time.RFC3339)
			a["last_sync_date_time"], a["last_state_update"] = sync, sync
		}
		// Only inert synthetic status text. Absent outputs and errors are not
		// padded with placeholders and no script body or invocation is modelled.
		switch r.detection {
		case "success":
			a["detection_output"] = "No issue detected"
		case "fail":
			a["detection_output"] = "Issue detected"
		case "scriptError":
			a["detection_script_error"] = "Check did not complete"
		}
		if r.remediation == "scriptError" {
			a["remediation_script_error"] = "Repair did not complete"
		}
		warn := r.detection == "fail" || r.detection == "scriptError" || r.remediation == "scriptError"
		twin(t, transport, "remediation_run_states", fmt.Sprintf("remediation %q on %s: detection=%s remediation=%s", healthScript, d.name, r.detection, r.remediation), warn, a)
	}
	gauge(t, "remediation_run_states.devices", "{device}", counts.points(func(r runState) attrs {
		return attrs{"remediation_name": healthScript, "detection_state": r.detection, "remediation_state": r.remediation}
	})...)
}
