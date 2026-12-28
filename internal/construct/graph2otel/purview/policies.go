// SPDX-License-Identifier: AGPL-3.0-only

package purview

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Policy models a tenant-wide policy whose rules cover all bound workloads.
type Policy struct {
	ID, Name, Mode string
	Changed        time.Time
	Workloads      []string
	Rules          []Rule
}

// Rule describes a simple policy rule with an optional classification condition.
type Rule struct {
	ID, Name, ManagementID, Enabled, Severity, SensitiveTypeID string
	Actions                                                    []string
}

func projectPolicies(tick *common.Tick, policies []Policy) {
	modes, bindings, rules := buckets{}, buckets{}, buckets{}
	var latest time.Time
	for _, p := range policies {
		modes.add(p.Mode)
		for _, w := range p.Workloads {
			bindings.add(w, "Tenant")
		}
		workloads := strings.Join(p.Workloads, ",")
		var changed, modified string
		if !p.Changed.IsZero() {
			if p.Changed.After(latest) {
				latest = p.Changed
			}
			changed = p.Changed.UTC().Format("2006-01-02 15:04:05Z07:00")
			modified = p.Changed.UTC().Format("1/2/2006 3:04:05 PM")
		}
		for _, r := range p.Rules {
			for _, w := range p.Workloads {
				for _, a := range r.Actions {
					rules.add(w, a)
				}
			}
			attrs := map[string]any{"rule_id": r.ID, "rule_name": r.Name, "management_rule_id": r.ManagementID, "policy_id": p.ID,
				"enforcement_mode": p.Mode, "workload": workloads, "actions": strings.Join(r.Actions, ","), "last_modified_utc": modified,
				"enabled": r.Enabled, "severity": r.Severity}
			if r.SensitiveTypeID != "" {
				// One condition using the pinned policyFiles example thresholds.
				attrs["sensitive_info_type_ids"] = r.SensitiveTypeID
				attrs["min_confidence"], attrs["max_confidence"] = int64(85), int64(100)
				attrs["min_count"], attrs["max_count"] = int64(1), int64(-1)
			}
			emitTwin(tick, "dlp_rule", fmt.Sprintf("DLP rule %s (policy %s): mode=%s", cmp.Or(r.Name, r.ID), p.Name, p.Mode), strings.EqualFold(r.Enabled, "false"), attrs)
		}
		emitTwin(tick, "dlp_policy", fmt.Sprintf("DLP policy %s: mode=%s", cmp.Or(p.Name, p.ID), p.Mode), !strings.EqualFold(p.Mode, "Enforce"),
			map[string]any{"policy_id": p.ID, "policy_name": p.Name, "enforcement_mode": p.Mode, "bound_workloads": workloads,
				"when_changed_utc": changed, "when_rules_changed_utc": changed})
	}
	modes.emit(tick, "dlp.policies", "{policy}", "enforcement_mode")
	bindings.emit(tick, "dlp.policy_bindings", "{binding}", "workload", "binding_type")
	rules.emit(tick, "dlp.rules", "{rule}", "workload", "action")
	if !latest.IsZero() {
		scalar(tick, "dlp.policy.last_changed_age", "s", max(0, tick.Now.Sub(latest).Seconds()))
	}
}
