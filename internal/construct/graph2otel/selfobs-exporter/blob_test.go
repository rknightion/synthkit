// SPDX-License-Identifier: AGPL-3.0-only

package selfobsexporter

import (
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestGraphActivityPathCountAcrossFreshOffers(t *testing.T) {
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	tick := &common.Tick{
		World:   &common.World{TenantID: "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"},
		Process: common.ExporterProcess{Started: start},
	}
	c := common.Collector{Name: "entra.graph_activity", Transport: common.TransportBlob}
	var totals blobTotals
	for i, step := range []struct {
		path string
		want float64
	}{
		{"/v1.0/users", 1},
		{"/v1.0/users/{id}", 2},
		{"", 0}, // An empty poll has no fresh path gauge.
		{"/v1.0/users", 2},
		{"other", 2}, // The overflow bucket is outside the path set.
	} {
		tick.Now = start.Add(time.Duration(i) * 5 * time.Minute)
		h := &common.Handoff{}
		if step.path != "" {
			h.Logs = []otlp.LogRecord{{EventName: c.Name, Time: tick.Now.Add(-time.Minute)}}
			h.Metrics = []otlp.Metric{{Name: "entra.graph_activity.endpoint_requests", Kind: otlp.MetricSum,
				Numbers: []otlp.NumberPoint{{Attrs: map[string]any{"normalized_path": step.path}, Time: tick.Now, Value: 1}}}}
		}
		fresh, _ := totals.report(tick, c, h)
		var got float64
		for _, m := range fresh {
			if m.Name == "graph2otel.blob.endpoint_paths" {
				if step.path == "" || len(m.Numbers) != 1 || !m.Numbers[0].Time.Equal(tick.Now) {
					t.Fatalf("poll %d: unexpected path gauge %+v", i, m)
				}
				got = m.Numbers[0].Value
			}
		}
		if got != step.want {
			t.Errorf("poll %d: lifetime path count %g, want %g", i, got, step.want)
		}
	}
}
