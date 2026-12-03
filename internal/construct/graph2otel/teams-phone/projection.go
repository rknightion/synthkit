// SPDX-License-Identifier: AGPL-3.0-only

package teamsphone

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const numbersCollector = "teams.phone_numbers"

type twin struct {
	name, body string
	attrs      map[string]any
}

type snapshot struct {
	logs    []twin
	metrics []otlp.Metric
}

type numberRow struct {
	id, telephone, activation, category, status, target string
	city, civicAddress, country, location, networkSite  string
	source, numberType, operator, portIn                string
	capabilities, reverseLookup, customerActions        []string
}

func projectNumbers(now time.Time, id string, rows []numberRow) snapshot {
	logs := make([]twin, 0, len(rows)+1)
	counts := make(map[[4]string]int)
	unused := 0
	for _, row := range rows {
		if row.status == "unassigned" {
			unused++
		}
		key := [4]string{
			bucket(row.numberType, "internalError", "directRouting", "callingPlan", "operatorConnect", "unknownFutureValue"),
			bucket(row.status, "unassigned", "internalError", "userAssigned", "conferenceAssigned", "voiceApplicationAssigned",
				"thirdPartyAppAssigned", "policyAssigned", "unknownFutureValue"),
			bucket(row.activation, "activated", "assignmentPending", "assignmentFailed", "updatePending", "updateFailed", "unknownFutureValue"),
			"none",
		}
		if len(row.capabilities) == 0 {
			counts[key]++
		} else {
			seen := make(map[string]bool, len(row.capabilities))
			for _, capability := range row.capabilities {
				key[3] = bucket(capability, "conferenceAssignment", "voiceApplicationAssignment", "userAssignment", "teamsPhoneMobile", "unknownFutureValue")
				if !seen[key[3]] {
					counts[key]++
					seen[key[3]] = true
				}
			}
		}
		attrs := present(map[string]string{
			"id": row.id, "telephone_number": row.telephone, "activation_state": row.activation,
			"assignment_category": row.category, "assignment_status": row.status, "assignment_target_id": row.target,
			"city": row.city, "civic_address_id": row.civicAddress, "country_code": row.country,
			"location_id": row.location, "network_site_id": row.networkSite, "number_source": row.source,
			"number_type": row.numberType, "operator_id": row.operator, "port_in_status": row.portIn,
		})
		setList(attrs, "capabilities", row.capabilities)
		setList(attrs, "reverse_number_lookup_options", row.reverseLookup)
		setList(attrs, "supported_customer_actions", row.customerActions)
		attrs["snapshot_id"] = id
		logs = append(logs, twin{"m365.teams.phone_number", "Teams Phone number assignment", attrs})
	}
	points := make([]otlp.NumberPoint, 0, len(counts))
	for _, k := range slices.SortedFunc(maps.Keys(counts), func(a, b [4]string) int {
		return slices.Compare(a[:], b[:])
	}) {
		points = append(points, point(now, counts[k], map[string]any{
			"number_type": k[0], "assignment_status": k[1], "activation_state": k[2], "capability": k[3],
		}))
	}
	return snapshot{
		logs: append(logs, completion(numbersCollector, id, len(rows))),
		metrics: []otlp.Metric{
			gauge("m365.teams.phone_numbers.total", "{number_capability}", "Teams Phone numbers by type, assignment status, activation state and capability. A number can have several capabilities.", points),
			gauge("m365.teams.phone_numbers.unassigned", "{number}", "Teams Phone numbers with unassigned status.", []otlp.NumberPoint{point(now, unused, nil)}),
		},
	}
}

func completion(collector, id string, n int) twin {
	return twin{"m365.teams.phone_inventory_snapshot", "Teams Phone inventory poll complete", map[string]any{
		"collector": collector, "snapshot_id": id, "entity_count": strconv.Itoa(n),
	}}
}

func present(fields map[string]string) map[string]any {
	attrs := make(map[string]any, len(fields))
	for name, value := range fields {
		if value != "" {
			attrs[name] = value
		}
	}
	return attrs
}

func setList(attrs map[string]any, name string, values []string) {
	if len(values) != 0 {
		attrs[name] = strings.Join(values, ",")
	}
}

func bucket(value string, allowed ...string) string {
	if slices.Contains(allowed, value) {
		return value
	}
	return "unknown"
}

func point(now time.Time, value int, attrs map[string]any) otlp.NumberPoint {
	return otlp.NumberPoint{Time: now, Value: float64(value), Attrs: attrs}
}

func gauge(name, unit, description string, points []otlp.NumberPoint) otlp.Metric {
	return otlp.Metric{Name: name, Unit: unit, Description: description, Kind: otlp.MetricGauge, Numbers: points}
}
