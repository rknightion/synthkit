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

func TestPurviewStub(t *testing.T) {
	want := common.Collector{Name: "purview.dlp_policies", Transport: common.TransportGraph, Interval: time.Hour}
	for _, tc := range []struct {
		name string
		cfg  purview.Config
	}{
		{"default", purview.Config{}},
		{"explicit", purview.Config{Enabled: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			family, err := tc.cfg.Build()
			if err != nil || family.AccountPolls != nil || family.AfterPolls != nil {
				t.Fatalf("stub installed a poll pipeline or returned an error: %v", err)
			}
			if !tc.cfg.Enabled {
				if len(family.Collectors)+len(family.Signals) != 0 || family.Emit != nil {
					t.Fatal("default Purview family is not inert")
				}
				return
			}
			if !slices.Equal(family.Collectors, []common.Collector{want}) || !slices.Equal(family.Signals, []core.SignalClass{core.OTLPMetrics}) || family.Emit == nil {
				t.Fatalf("explicit declaration changed the stub: %+v", family)
			}
			s := capture()
			if err := family.Emit(t.Context(), &common.Tick{Now: time.Unix(200, 0), Emitter: s}); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(s.intervals, []common.Collector{want}) || len(s.logs)+len(s.metrics) != 0 {
				t.Fatalf("explicit stub is not interval-only: %+v", s)
			}
		})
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
