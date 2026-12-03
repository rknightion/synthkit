// SPDX-License-Identifier: AGPL-3.0-only

package m365health

import (
	"maps"
	"reflect"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestMessageSnapshot(t *testing.T) {
	now := time.Date(2026, 10, 28, 8, 0, 0, 0, time.UTC)
	rows, metric := messageSnapshot(241, now)
	repeats, nextMetric := messageSnapshot(241, now.Add(time.Hour))
	if len(rows) == 0 || !reflect.DeepEqual(rows, repeats) {
		t.Fatal("successive polls of unchanged message-centre facts did not repeat the same rows")
	}
	if metric.Name != "m365.service_messages.total" || metric.Unit != "{message}" || metric.Kind != otlp.MetricGauge {
		t.Fatalf("invalid metric: %+v", metric)
	}
	counts := map[string]float64{}
	var major, deadline bool
	for _, r := range rows {
		services, _ := r.Attrs["services"].([]string)
		if !r.Time.IsZero() || !r.ObservedTime.IsZero() || r.EventName != "m365.service_message" || len(services) == 0 || services[0] != "Microsoft Teams" || r.Attrs["severity"] != "normal" {
			t.Fatalf("invalid Teams message: %+v", r)
		}
		counts[r.Attrs["category"].(string)]++
		if r.Attrs["is_major_change"] == "true" {
			major = true
			if r.Severity != otlp.SeverityWarn {
				t.Fatalf("major change severity: %+v", r)
			}
		}
		if v, ok := r.Attrs["action_required_by_date_time"]; ok {
			deadline = true
			if _, err := time.Parse(time.RFC3339, v.(string)); err != nil || r.Attrs["category"] != "preventOrFixIssue" {
				t.Fatalf("unexpected deadline: %+v", r)
			}
		}
	}
	if !major || !deadline {
		t.Fatal("snapshot did not include major change and action deadline examples")
	}
	for j, pt := range metric.Numbers {
		category := pt.Attrs["category"].(string)
		if pt.Value != counts[category] || !maps.Equal(pt.Attrs, map[string]any{"category": category, "severity": "normal"}) || !pt.Time.Equal(now) || !nextMetric.Numbers[j].Time.Equal(now.Add(time.Hour)) {
			t.Fatalf("invalid aggregate: %+v", pt)
		}
		delete(counts, category)
	}
	if len(counts) != 0 {
		t.Fatalf("missing categories: %v", counts)
	}
}
