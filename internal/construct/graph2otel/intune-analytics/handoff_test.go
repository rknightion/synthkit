// SPDX-License-Identifier: AGPL-3.0-only

package intuneanalytics

import (
	"maps"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type histogramCapture struct {
	common.Emitter
	tick          *common.Tick
	counts, fresh map[string]uint64
}

func (out *histogramCapture) Metric(m otlp.Metric) {
	for _, point := range m.Histograms {
		key := point.Attrs["restart_category"].(string)
		out.counts[key] += point.Count
		if out.tick.Polls.Offered() != nil {
			out.fresh[key] += point.Count
		}
	}
}

func TestRestartCategoryLeavesReport(t *testing.T) {
	var h histogramSeries
	start := time.Date(2026, 12, 7, 6, 0, 0, 0, time.UTC)
	for day := range 2 {
		now := start.AddDate(0, 0, day)
		tick := &common.Tick{Now: now, Polls: &common.PollBatch{}, Handoffs: map[string]*common.Handoff{}}
		out := &histogramCapture{tick: tick, counts: map[string]uint64{}, fresh: map[string]uint64{}}
		tick.Emitter = out
		tick.Source(collector.Name)
		// The last failed boot has fallen outside the second report.
		if day == 0 {
			h.observe(now, bootTime, "blue_screen", 9000)
		}
		h.observe(now, bootTime, "restart_without_update", 8500)
		h.emit(tick)
		want := map[string]uint64{"blue_screen": 1, "restart_without_update": uint64(day + 1)}
		if !maps.Equal(out.counts, want) {
			t.Fatalf("day %d: wrong cumulative export %v", day, out.counts)
		}
		if day == 1 {
			delete(want, "blue_screen")
		}
		if !maps.Equal(out.fresh, want) {
			t.Errorf("day %d: fresh boot histograms %v, want %v", day, out.fresh, want)
		}
	}
}
