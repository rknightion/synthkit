// SPDX-License-Identifier: AGPL-3.0-only

package purview

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Inventory is a caller-supplied snapshot of synthetic Purview definitions and
// case records. A nil event-type slice is unobserved; a non-nil empty slice
// is an observed zero. CaseHealth selects the separate case detail poll.
type Inventory struct {
	Policies            []Policy
	CaseHealth          bool
	Cases               []Case
	RetentionLabels     []RetentionLabel
	RetentionEventTypes []RetentionEventType
	SensitivityLabels   []SensitivityLabel
}

// Case is a passive eDiscovery inventory row. Dates are optional entity facts.
type Case struct {
	Holds                                     []Hold
	Operations                                []Operation
	Custodians, NoncustodialSources           *int
	ID, Name, Description, ExternalID, Status string
	Created, Closed                           time.Time
}

// RetentionLabel describes a label definition, not a label applied to an item.
// Behavior, Action and Trigger are Graph's source enum strings.
type RetentionLabel struct {
	ID, Name, AdminDescription, UserDescription string
	Behavior, Action, Trigger                   string
}

// RetentionEventType is a definition, not a retention event occurrence.
type RetentionEventType struct {
	ID, Name, Description string
}

// SensitivityLabel describes applicability targets as the source's CSV string.
type SensitivityLabel struct {
	ID, Name, Description, ApplicableTo string
	Priority                            int
}

// ProjectInventory renders one snapshot at the caller's collection time.
func ProjectInventory(tick *common.Tick, inventory Inventory) {
	tick.Source("purview.dlp_policies")
	tick.Rows(len(inventory.Policies))
	projectPolicies(tick, inventory.Policies)
	if inventory.CaseHealth {
		tick.Source("purview.ediscovery_case_health")
		tick.Rows(len(inventory.Cases))
		projectHealth(tick, inventory.Cases)
	}
	// Native shapes: graph2otel 752c2ae, internal/collectors/purview/{ediscoverycases,retentionlabels,sensitivitylabels}.
	tick.Source("purview.ediscovery_cases")
	tick.Rows(len(inventory.Cases))
	caseStates, schedules, targets := buckets{}, buckets{}, buckets{}
	for _, c := range inventory.Cases {
		status := enum(c.Status, "active", "closing", "closed")
		caseStates.add(status)
		emitTwin(tick, "ediscovery_case", fmt.Sprintf("eDiscovery case: %s (%s)", c.Name, status), false, map[string]any{
			"id": c.ID, "display_name": c.Name, "description": c.Description, "external_id": c.ExternalID, "status": status,
			"created_date_time": entityDate(c.Created), "closed_date_time": entityDate(c.Closed),
		})
	}
	caseStates.emit(tick, "ediscovery.cases", "{case}", "status")

	tick.Source("purview.retention_labels")
	tick.Rows(len(inventory.RetentionLabels) + len(inventory.RetentionEventTypes))
	for _, l := range inventory.RetentionLabels {
		action := enum(l.Action, "none", "delete", "start_disposition_review")
		behavior := enum(l.Behavior, "do_not_retain", "retain", "retain_as_record", "retain_as_regulatory_record")
		trigger := enum(l.Trigger, "date_labeled", "date_created", "date_modified", "date_of_event")
		schedules.add(action, behavior, trigger)
		emitTwin(tick, "retention_label", "retention label: "+l.Name, false, map[string]any{
			"id": l.ID, "name": l.Name, "description_for_admins": l.AdminDescription, "description_for_users": l.UserDescription,
			"action_after_retention": action, "behavior_during_retention": behavior, "retention_trigger": trigger,
		})
	}
	schedules.emit(tick, "retention.labels.count", "{label}", "action_after_retention", "behavior_during_retention", "retention_trigger")

	for _, e := range inventory.RetentionEventTypes {
		emitTwin(tick, "retention_event_type", "retention event type: "+e.Name, false, map[string]any{
			"id": e.ID, "name": e.Name, "description": e.Description,
		})
	}
	if inventory.RetentionEventTypes != nil {
		scalar(tick, "retention.event_types.count", "{event_type}", float64(len(inventory.RetentionEventTypes)))
	}

	tick.Source("purview.sensitivity_labels")
	tick.Rows(len(inventory.SensitivityLabels))
	for _, l := range inventory.SensitivityLabels {
		seen := map[string]bool{}
		for _, raw := range strings.Split(l.ApplicableTo, ",") {
			if raw = strings.TrimSpace(raw); raw != "" {
				seen[enum(raw, "email", "file", "teamwork", "site", "schematized_data")] = true
			}
		}
		if len(seen) == 0 {
			targets.add("none")
		}
		for target := range seen {
			targets.add(target)
		}
		emitTwin(tick, "sensitivity_label", "sensitivity label: "+l.Name, false, map[string]any{
			"id": l.ID, "name": l.Name, "description": l.Description, "applicable_to": l.ApplicableTo, "priority": strconv.Itoa(l.Priority),
		})
	}
	targets.emit(tick, "labels.count", "{label}", "applicable_to")
}

func enum(raw string, values ...string) string {
	raw = strings.ToLower(raw)
	for _, value := range values {
		if raw == strings.ReplaceAll(value, "_", "") {
			return value
		}
	}
	return "unknown"
}

func entityDate(t time.Time) string {
	if t.Year() <= 1 {
		return ""
	}
	return t.Format(time.RFC3339)
}

func gauge(tick *common.Tick, name, unit string, points []otlp.NumberPoint) {
	if len(points) > 0 {
		tick.Emitter.Metric(otlp.Metric{Name: "purview." + name, Unit: unit,
			Kind: otlp.MetricGauge, Temporality: otlp.TemporalityCumulative, Numbers: points})
	}
}

// Purview gauges group over at most three bounded string dimensions.
type buckets map[[3]string]int

func (b buckets) add(values ...string) {
	var key [3]string
	copy(key[:], values)
	b[key]++
}

func (b buckets) emit(tick *common.Tick, name, unit string, dimensions ...string) {
	keys := slices.Collect(maps.Keys(b))
	slices.SortFunc(keys, func(a, b [3]string) int { return slices.Compare(a[:], b[:]) })
	points := make([]otlp.NumberPoint, 0, len(keys))
	for _, key := range keys {
		attrs := make(map[string]any, len(dimensions))
		for i, dim := range dimensions {
			attrs[dim] = key[i]
		}
		points = append(points, otlp.NumberPoint{Time: tick.Now, Value: float64(b[key]), Attrs: attrs})
	}
	gauge(tick, name, unit, points)
}

func scalar(tick *common.Tick, name, unit string, value float64) {
	gauge(tick, name, unit, []otlp.NumberPoint{{Time: tick.Now, Value: value}})
}

func emitTwin(tick *common.Tick, event, body string, warn bool, attrs map[string]any) {
	for k, v := range attrs {
		if v == "" {
			delete(attrs, k)
		}
	}
	severity := otlp.SeverityInfo
	if warn {
		severity = otlp.SeverityWarn
	}
	tick.Emitter.Log(common.TransportGraph, otlp.LogRecord{EventName: "purview." + event, Body: body, Severity: severity, Attrs: attrs})
}
