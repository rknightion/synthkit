// SPDX-License-Identifier: AGPL-3.0-only

package defendertvm

import (
	"fmt"
	"strconv"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// The canned table has one application configuration per workstation.
// A small rollout cohort is still waiting for the common image refresh.
func (e *estate) secureConfig(t *common.Tick) {
	const category = "Application"
	const id = "scid-fictional-01"
	const impact = 2.0
	if len(e.devices) > 0 {
		t.HuntQuery("secureconfig_twin_" + category)
	}
	failed := 0
	for _, d := range e.devices {
		compliant := d.slot%7 != 0
		severity := otlp.SeverityInfo
		if !compliant {
			failed++
			severity = otlp.SeverityWarn
		}
		logTwin(t, "defender.secure_config", fmt.Sprintf("%s on %s: %s (), compliant=%t", id, d.name, category, compliant), attrs{
			"device_id": d.id, "device_name": d.name, "os_platform": d.os,
			"configuration_id": id, "configuration_category": category, "configuration_impact": impact, "is_compliant": strconv.FormatBool(compliant),
		}, severity)
	}
	var assessments []otlp.NumberPoint
	for i, n := range []int{failed, len(e.devices) - failed} {
		if n > 0 {
			assessments = append(assessments, point(attrs{"configuration_category": category, "is_compliant": strconv.FormatBool(i == 1)}, float64(n)))
		}
	}
	t.Rows(len(assessments))
	gauge(t, "defender.secure_config.assessments", "{assessment}", "Applicable secure-configuration assessments, by configuration category and compliance.", assessments)
	if failed == 0 {
		return
	}
	a := attrs{"configuration_category": category}
	t.Rows(1)
	gauge(t, "defender.secure_config.noncompliant_devices", "{device}", "Devices failing at least one configuration, by configuration category.", []otlp.NumberPoint{point(a, float64(failed))})
	gauge(t, "defender.secure_config.impact_at_risk", "{impact}", "Summed configuration impact of the failing assessments, by configuration category.", []otlp.NumberPoint{point(a, impact*float64(failed))})
}

// One fictional bulletin accompanies the older viewer in the sample image.
// Scores are fixed report fields. There is no vector or update recommendation.
func (e *estate) advisories(t *common.Tick) {
	const bulletin = "FICTIONAL-001"
	const cvss, epss = 5.0, 0.01
	var group inventoryCount
	e.installs(func(in install) {
		if in.status != eosVersion {
			return
		}
		group.add(in.device.id, bulletin)
		a := in.attributes()
		a["cve_id"], a["severity"], a["exploit_available"] = bulletin, "Medium", "false"
		a["cvss_score"], a["epss_score"], a["published_date"] = cvss, epss, e.daysAgo(60)
		logTwin(t, "defender.vulnerability", fmt.Sprintf("%s on %s (%s %s %s), severity=Medium exploit=false", bulletin, in.device.name, vendor, in.product.name, in.version), a, otlp.SeverityInfo)
	})
	if group.rows == 0 {
		return
	}
	t.HuntQuery("vuln_twin_Medium")
	t.Rows(1)
	a := attrs{"severity": "Medium", "exploit_available": "false"}
	for _, m := range []struct {
		name, unit, description string
		value                   float64
	}{
		{"defender.vulnerability.instances", "{vulnerability}", "Software-vulnerability instances (device x CVE x software), by severity and exploit availability.", float64(group.rows)},
		{"defender.vulnerability.affected_devices", "{device}", "Devices with at least one software vulnerability, by severity and exploit availability.", float64(len(group.devices))},
		{"defender.vulnerability.cves", "{cve}", "Distinct CVEs present, by severity and exploit availability.", float64(len(group.entities))},
		{"defender.vulnerability.max_cvss", "{score}", "Highest CVSS base score present, by severity and exploit availability.", cvss},
		{"defender.vulnerability.max_epss", "1", "Highest EPSS probability present, by severity and exploit availability.", epss},
	} {
		gauge(t, m.name, m.unit, m.description, []otlp.NumberPoint{point(a, m.value)})
	}
}
