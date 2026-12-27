// SPDX-License-Identifier: AGPL-3.0-only

package purview_test

import (
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/graph2otel/purview"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type snapshot struct {
	common.Emitter
	logs      map[string][]otlp.LogRecord
	metrics   map[string]otlp.Metric
	intervals []common.Collector
}

func capture() *snapshot {
	return &snapshot{logs: map[string][]otlp.LogRecord{}, metrics: map[string]otlp.Metric{}}
}

func (s *snapshot) Log(transport common.Transport, row otlp.LogRecord) {
	if transport != common.TransportGraph {
		panic("Purview inventory did not use Graph transport")
	}
	s.logs[row.EventName] = append(s.logs[row.EventName], row)
}

func (s *snapshot) Metric(metric otlp.Metric) {
	if _, duplicate := s.metrics[metric.Name]; duplicate {
		panic("duplicate Purview metric: " + metric.Name)
	}
	s.metrics[metric.Name] = metric
}

func (s *snapshot) CollectorInterval(c common.Collector) {
	s.intervals = append(s.intervals, c)
}

func TestPurviewSnapshots(t *testing.T) {
	disabled, err := (purview.Config{}).Build()
	if err != nil || len(disabled.Collectors)+len(disabled.Signals) != 0 || disabled.Emit != nil || disabled.AccountPolls != nil || disabled.AfterPolls != nil {
		t.Fatalf("default family not inert: %+v, %v", disabled, err)
	}
	var want []common.Collector
	for _, name := range []string{"purview.dlp_policies", "purview.ediscovery_cases", "purview.ediscovery_case_health", "purview.retention_labels", "purview.sensitivity_labels"} {
		want = append(want, common.Collector{Name: name, Transport: common.TransportGraph, Interval: time.Hour})
	}
	start := time.Date(2026, 7, 1, 9, 7, 0, 0, time.UTC)
	for _, result := range []common.PollResult{common.PollEmpty, common.PollSuccess} {
		t.Run(string(result), func(t *testing.T) {
			world := &common.World{TenantID: "tenant", Domain: "tenant.example.com"}
			if result == common.PollSuccess {
				world.Users = []common.User{{ID: "member", DisplayName: "Fictional Member", UPN: "member@tenant.example.com"}}
			}
			family, err := (purview.Config{Enabled: true}).Build()
			if err != nil || !slices.Equal(family.Collectors, want) || !slices.Equal(family.Signals, []core.SignalClass{core.OTLPLogs, core.OTLPMetrics}) || family.Emit == nil || family.AccountPolls != nil || family.AfterPolls != nil {
				t.Fatalf("wrong registration: %+v, %v", family, err)
			}
			observe := func(at time.Time, due bool) *snapshot {
				t.Helper()
				s := capture()
				polls := &common.PollBatch{}
				if err := family.Emit(t.Context(), &common.Tick{Now: at, World: world, Emitter: s, Polls: polls}); err != nil {
					t.Fatal(err)
				}
				var completions []common.CompletedPoll
				if due {
					for _, c := range want {
						completions = append(completions, common.CompletedPoll{Collector: c.Name, Finished: at, Result: result})
					}
				}
				if !slices.Equal(s.intervals, want) || !slices.Equal(polls.Completed(), completions) {
					t.Fatalf("wrong intervals or completions at %v: %+v %+v", at, s.intervals, polls.Completed())
				}
				if (!due || result == common.PollEmpty) && len(s.logs) != 0 {
					t.Fatalf("unexpected twins at %v: %+v", at, s.logs)
				}
				for _, m := range s.metrics {
					for _, p := range m.Numbers {
						if p.Time != at {
							t.Errorf("stale point: %+v", p)
						}
					}
				}
				return s
			}
			first := observe(start, true)
			middle := observe(start.Add(59*time.Minute), false)
			next := observe(start.Add(time.Hour), true)
			if !reflect.DeepEqual(first.logs, next.logs) {
				t.Fatal("inventory twins changed between polls")
			}
			if result == common.PollEmpty {
				for _, s := range []*snapshot{first, middle, next} {
					if len(s.metrics) != 3 {
						t.Fatalf("unexpected empty gauges: %+v", s.metrics)
					}
					for _, name := range []string{"retention.event_types.count", "ediscovery.case_health.cases_total", "ediscovery.case_health.cases_covered"} {
						assertScalar(t, s, name, 0)
					}
				}
				return
			}
			if len(first.logs) != 9 || len(first.metrics) != 15 || len(middle.metrics) != 15 || len(next.metrics) != 15 {
				t.Fatal("incomplete Purview inventory")
			}
			assertScalar(t, first, "dlp.policy.last_changed_age", 605220)
			assertScalar(t, middle, "dlp.policy.last_changed_age", 605220)
			assertScalar(t, next, "dlp.policy.last_changed_age", 608820)
			assertScalar(t, first, "ediscovery.case_health.cases_total", 2)
			assertScalar(t, first, "ediscovery.case_health.cases_covered", 2)
			assertScalar(t, first, "ediscovery.custodians", 0)
			assertScalar(t, first, "ediscovery.noncustodial_data_sources", 0)
			first.checkJoins(t, world.Users[0])
		})
	}
}

func assertScalar(t *testing.T, s *snapshot, name string, want float64) {
	t.Helper()
	m := s.metrics["purview."+name]
	if m.Kind != otlp.MetricGauge || len(m.Numbers) != 1 || m.Numbers[0].Value != want || len(m.Numbers[0].Attrs) != 0 {
		t.Errorf("want %s = %v, got %+v", name, want, m)
	}
}

func (s *snapshot) checkJoins(t *testing.T, user common.User) {
	t.Helper()
	policy := s.logs["purview.dlp_policy"][0]
	rule := s.logs["purview.dlp_rule"][0]
	if policy.Severity != otlp.SeverityWarn || rule.Severity != otlp.SeverityInfo || rule.Attrs["policy_id"] != policy.Attrs["policy_id"] || rule.Attrs["enforcement_mode"] != "AuditAndNotify" || rule.Attrs["min_confidence"] != int64(85) || len(s.metrics["purview.dlp.rules"].Numbers) != 4 {
		t.Fatalf("wrong DLP projection: %+v %+v", policy, rule)
	}
	if id, ok := rule.Attrs["sensitive_info_type_ids"].(string); !ok || id == "" {
		t.Fatalf("classification must be a CSV string: %+v", rule)
	}
	caseID := s.logs["purview.ediscovery_case"][0].Attrs["id"]
	hold := s.logs["purview.ediscovery_legal_hold"][0].Attrs
	op := s.logs["purview.ediscovery_case_operation"][0].Attrs
	sources := s.logs["purview.ediscovery_hold_source"]
	if caseID == nil || hold["case_id"] != caseID || op["case_id"] != caseID || op["percent_progress"] != 100.0 || hold["enabled"] != "true" || hold["error_count"] != 0.0 || len(sources) != 2 {
		t.Fatalf("wrong case health: %+v %+v %+v", hold, op, sources)
	}
	for _, row := range sources {
		if row.Attrs["case_id"] != caseID || row.Attrs["hold_id"] != hold["id"] || !row.Time.IsZero() {
			t.Errorf("detached or dated source: %+v", row)
		}
	}
	if sources[0].Attrs["user_principal_name"] != user.UPN || sources[0].Attrs["site_web_url"] != nil || sources[1].Attrs["user_principal_name"] != nil || sources[1].Attrs["site_web_url"] != "https://tenant.example.com/personal/member" {
		t.Fatalf("incorrect source identities: %+v", sources)
	}
}

func TestPurviewDetailLimitAndOmissions(t *testing.T) {
	s := capture()
	cases := make([]purview.Case, 51)
	n := 3
	cases[0].Custodians = &n
	cases[0].Operations = []purview.Operation{{Action: "holdPolicySync", Status: "running"}}
	cases[50].NoncustodialSources = &n
	cases[50].Holds = []purview.Hold{{ID: "not-covered"}}
	purview.ProjectInventory(&common.Tick{Now: time.Unix(200, 0), Emitter: s}, purview.Inventory{Cases: cases, CaseHealth: true, Policies: []purview.Policy{{ID: "policy", Mode: "Enforce"}}})
	assertScalar(t, s, "ediscovery.case_health.cases_total", 51)
	assertScalar(t, s, "ediscovery.case_health.cases_covered", 50)
	assertScalar(t, s, "ediscovery.custodians", 3)
	for _, name := range []string{"purview.ediscovery.noncustodial_data_sources", "purview.ediscovery.legal_holds", "purview.dlp.policy.last_changed_age"} {
		if _, ok := s.metrics[name]; ok {
			t.Errorf("unobserved %s", name)
		}
	}
	op := s.logs["purview.ediscovery_case_operation"][0].Attrs
	if len(s.logs["purview.ediscovery_case"]) != 51 || len(s.logs["purview.ediscovery_legal_hold"]) != 0 || op["percent_progress"] != nil || op["completed_date_time"] != nil || op["action"] != "holdPolicySync" {
		t.Fatalf("case detail limit or omission failed: %+v", op)
	}
}

func TestPurviewInventory(t *testing.T) {
	at := time.Date(2026, 7, 1, 9, 7, 0, 0, time.UTC)
	created := at.Add(-24 * time.Hour)
	input := purview.Inventory{
		Cases: []purview.Case{
			{ID: "case-a", Name: "Records review", Status: "active", Created: created},
			{ID: "case-b", Name: "Archive review", Status: "closed", Closed: created},
			{ID: "case-c", Name: "Routine review", Status: "active"},
		},
		RetentionLabels: []purview.RetentionLabel{
			{ID: "schedule-a", Name: "Review schedule", Behavior: "retain", Action: "none", Trigger: "dateCreated"},
			{ID: "schedule-b", Name: "Archive schedule", Behavior: "unrecognised", Trigger: "dateOfEvent"},
		},
		RetentionEventTypes: []purview.RetentionEventType{{ID: "type-a", Name: "Review complete"}},
		SensitivityLabels: []purview.SensitivityLabel{
			{ID: "definition-a", Name: "Routine definition", ApplicableTo: "email,file,FILE,future", Priority: 3},
			{ID: "definition-b", Name: "Unused definition", Priority: 9},
		},
	}
	s := capture()
	purview.ProjectInventory(&common.Tick{Now: at, Emitter: s}, input)
	checks := map[string]struct {
		unit string
		rows []otlp.NumberPoint
	}{
		"ediscovery.cases": {"{case}", []otlp.NumberPoint{
			{Time: at, Value: 2, Attrs: map[string]any{"status": "active"}},
			{Time: at, Value: 1, Attrs: map[string]any{"status": "closed"}},
		}},
		"retention.labels.count": {"{label}", []otlp.NumberPoint{
			{Time: at, Value: 1, Attrs: map[string]any{"action_after_retention": "none", "behavior_during_retention": "retain", "retention_trigger": "date_created"}},
			{Time: at, Value: 1, Attrs: map[string]any{"action_after_retention": "unknown", "behavior_during_retention": "unknown", "retention_trigger": "date_of_event"}},
		}},
		"retention.event_types.count": {"{event_type}", []otlp.NumberPoint{{Time: at, Value: 1}}},
		"labels.count": {"{label}", []otlp.NumberPoint{
			{Time: at, Value: 1, Attrs: map[string]any{"applicable_to": "email"}},
			{Time: at, Value: 1, Attrs: map[string]any{"applicable_to": "file"}},
			{Time: at, Value: 1, Attrs: map[string]any{"applicable_to": "none"}},
			{Time: at, Value: 1, Attrs: map[string]any{"applicable_to": "unknown"}},
		}},
	}
	if len(s.metrics) != len(checks) || len(s.logs) != 4 || len(s.intervals) != 0 {
		t.Fatalf("want four inventory gauges and four log kinds only, got %d gauges, %d log kinds and %d intervals", len(s.metrics), len(s.logs), len(s.intervals))
	}
	for name, want := range checks {
		got := s.metrics["purview."+name]
		if got.Kind != otlp.MetricGauge || got.Unit != want.unit || !reflect.DeepEqual(got.Numbers, want.rows) {
			t.Errorf("%s: got %+v, want %s gauge with %+v", name, got, want.unit, want.rows)
		}
	}
	assertLogs := func(event string, want ...map[string]any) {
		t.Helper()
		rows := s.logs["purview."+event]
		if len(rows) != len(want) {
			t.Fatalf("%s: got %d rows, want %d", event, len(rows), len(want))
		}
		for i, row := range rows {
			if !row.Time.IsZero() || row.Body == "" || row.Severity != otlp.SeverityInfo || !maps.Equal(row.Attrs, want[i]) {
				t.Errorf("%s: got %+v, want an observation-only log with attributes %v", event, row, want[i])
			}
		}
	}
	assertLogs("ediscovery_case",
		map[string]any{"id": "case-a", "display_name": "Records review", "status": "active", "created_date_time": created.Format(time.RFC3339)},
		map[string]any{"id": "case-b", "display_name": "Archive review", "status": "closed", "closed_date_time": created.Format(time.RFC3339)},
		map[string]any{"id": "case-c", "display_name": "Routine review", "status": "active"})
	assertLogs("retention_label",
		map[string]any{"id": "schedule-a", "name": "Review schedule", "action_after_retention": "none", "behavior_during_retention": "retain", "retention_trigger": "date_created"},
		map[string]any{"id": "schedule-b", "name": "Archive schedule", "action_after_retention": "unknown", "behavior_during_retention": "unknown", "retention_trigger": "date_of_event"})
	assertLogs("retention_event_type", map[string]any{"id": "type-a", "name": "Review complete"})
	assertLogs("sensitivity_label",
		map[string]any{"id": "definition-a", "name": "Routine definition", "applicable_to": "email,file,FILE,future", "priority": "3"},
		map[string]any{"id": "definition-b", "name": "Unused definition", "priority": "9"})
}

func TestPurviewEmptyInventory(t *testing.T) {
	at := time.Date(2026, 7, 1, 9, 7, 0, 0, time.UTC)
	s := capture()
	purview.ProjectInventory(&common.Tick{Now: at, Emitter: s}, purview.Inventory{})
	if len(s.metrics)+len(s.logs)+len(s.intervals) != 0 {
		t.Fatal("unobserved inventory produced output")
	}
	purview.ProjectInventory(&common.Tick{Now: at, Emitter: s}, purview.Inventory{RetentionEventTypes: []purview.RetentionEventType{}})
	m := s.metrics["purview.retention.event_types.count"]
	if len(s.logs)+len(s.intervals) != 0 || len(s.metrics) != 1 || m.Kind != otlp.MetricGauge || m.Unit != "{event_type}" || !reflect.DeepEqual(m.Numbers, []otlp.NumberPoint{{Time: at, Value: 0}}) {
		t.Fatalf("observed empty event-type inventory should yield only a measured zero, got %+v", s.metrics)
	}
}
