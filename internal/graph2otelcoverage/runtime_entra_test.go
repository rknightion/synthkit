// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Only the pinned optional keys omitted by these tenant fixtures may remain
// unobserved. Missing even one still prevents credit for the catalogue event.
// See the corresponding mapper paths and omission rules in signals/.
var entraCatalogueGaps = map[string][]string{
	"entra.auth_method_configuration":        {"exclude_target_count", "exclude_target_ids", "exclude_targets_truncated"},
	"entra.conditional_access_policy":        {"exclude_groups", "exclude_locations", "exclude_roles", "exclude_users", "include_roles", "template_id"},
	"entra.tenant_policy":                    {"guest_user_role_id"},
	"entra.access_review_instance":           {"arrays_truncated"},
	"entra.risk_detection":                   {"correlation_id", "request_id", "location_city", "location_country_or_region", "location_latitude", "location_longitude", "location_state", "mitre_techniques", "user_agent"},
	"entra.service_principal_risk_detection": {"mitre_techniques"},
	"entra.agent_risk_detection":             {"mitre_techniques", "risk_evidence"},
	"entra.security_alert":                   {"category", "classification", "detection_source", "determination", "evidence_count"},
	"entra.security_incident":                {"assigned_to", "priority_score", "system_tags"},
}

func checkEntraActivityClocks(t *testing.T, start, end time.Time, logs []otlp.LogResource) {
	t.Helper()
	seen := map[string]bool{}
	for _, res := range logs {
		for _, r := range res.Records {
			if !strings.HasPrefix(r.EventName, "entra.") {
				continue
			}
			if entraSnapshot(r.EventName) {
				seen[r.EventName] = true
				if _, _, err := logObservationTime(r); err != nil {
					t.Fatal(err)
				}
				continue
			}
			if riskWindow(r.EventName) > 0 {
				checkRiskClock(t, r)
				continue
			}
			route, _ := r.Attrs["ingest_transport"].(string)
			key := r.EventName + "/" + route
			age := r.ObservedTime.Sub(r.Time)
			interval := 5 * time.Minute
			var lo, hi time.Duration
			switch key {
			case "entra.provisioning/graph":
				interval = 15 * time.Minute
				lo, hi = 15, 30
			case "entra.signin/graph", "entra.directory_audit/graph", "entra.network_access_traffic/graph":
				lo, hi = 15, 20
			case "entra.signin/blob":
				// The model also receives a later cohort, eight minutes behind.
				lo, hi = 10, 15
				if age >= 15*time.Minute {
					lo, hi = 18, 23
				}
			case "entra.graph_activity/blob", "entra.graph_notifications/blob":
				lo, hi = 5, 10
			default:
				t.Fatalf("unexpected Entra event or route: %s", key)
			}
			if r.Time.IsZero() || r.ObservedTime.Before(start) || r.ObservedTime.After(end) ||
				r.ObservedTime.Sub(start)%interval != 0 || age < lo*time.Minute || age >= hi*time.Minute {
				t.Fatalf("%s source %s, observed %s: outside its activity window", key, r.Time, r.ObservedTime)
			}
			seen[key] = true
		}
	}
	// An optional field must never hide the loss of the event itself.
	for name := range entraCatalogueGaps {
		if riskWindow(name) == 0 && !seen[name] {
			t.Errorf("missing Entra snapshot %s", name)
		}
	}
	for _, want := range []string{"entra.signin/graph", "entra.signin/blob", "entra.graph_activity/blob",
		"entra.directory_audit/graph", "entra.network_access_traffic/graph", "entra.provisioning/graph", "entra.graph_notifications/blob"} {
		if !seen[want] {
			t.Errorf("no registered event-time witness for %s", want)
		}
	}
}

func checkEntraActivityRemovals(t *testing.T, catalogue catalogue,
	inventory capture, pending fs.FS, reqs []requirement, voiceWitness inputWitness, healthWitnessFor func(capture) inputWitness, network capture) {
	t.Helper()
	for _, tc := range []struct{ kind, name string }{
		{"log", "entra.graph_activity"},
		{"log", "entra.directory_audit"},
		{"log", "entra.network_access_traffic"},
		{"log", "entra.provisioning"},
		{"log", "entra.graph_notifications"},
		{"log", "entra.signin"},
		{"metric", "entra.graph_activity.endpoint_requests"},
		{"metric", "entra.graph_activity.request.duration"},
		{"metric", "entra.graph_activity.requests"},
		{"metric", "entra.graph_activity.response.size"},
		{"metric", "entra.signin.count"},
	} {
		t.Run("actual_entra_removal/"+tc.kind+"/"+tc.name, func(t *testing.T) {
			var without capture
			if tc.kind == "log" {
				without = inventory.withoutEvents(tc.name)
			} else {
				without = inventory.withoutInstrument(catalogue, tc.name)
			}
			removed := healthWitnessFor(without)
			blocked := network.withoutEvents(tc.name).fixtureWitness(catalogue, directoryTenant)
			problems := checkPending(pending, reqs, jointWitness(func(r requirement) (bool, error) {
				if tc.name == "entra.network_access_traffic" && blockedTrafficRequirement(r) {
					return blocked(r)
				}
				return removed(r)
			}, voiceWitness))
			var want []string
			for _, r := range reqs {
				if r.signal.name != tc.name {
					continue
				}
				label := r.id
				if r.title != "" {
					label += " (" + r.title + ")"
				}
				want = append(want, label+": uncovered and not pending in entra-signin.json")
			}
			if len(want) < 2 || want[0] != "catalogue/"+tc.kind+"/"+tc.name+": uncovered and not pending in entra-signin.json" || len(problems) != len(want) {
				t.Fatalf("want catalogue and all targets %v after removing the native item, got %v", want, problems)
			}
			for n, problem := range problems {
				if problem.Error() != want[n] {
					t.Fatalf("want %q after removal, got %v", want[n], problem)
				}
			}
			t.Logf("removal correctly failed: %v", problems)
		})
	}
}
