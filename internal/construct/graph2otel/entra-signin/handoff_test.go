// SPDX-License-Identifier: AGPL-3.0-only

package entrasignin_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	entrasignin "github.com/rknightion/synthkit/internal/construct/graph2otel/entra-signin"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type handoffCapture struct {
	capture
	tick  *common.Tick
	check func(string, map[string]any, time.Time, time.Time, uint64, *common.Handoff)
}

func (out *handoffCapture) Metric(m otlp.Metric) {
	h := out.tick.Polls.Offered()
	for _, p := range m.Numbers {
		out.check(m.Name, p.Attrs, p.Start, p.Time, uint64(p.Value), h)
	}
	for _, p := range m.ExpHistograms {
		out.check(m.Name, p.Attrs, p.Start, p.Time, p.Count, h)
	}
}

func TestEntraFreshSeriesHandoffs(t *testing.T) {
	const graph = "entra.graph_activity"
	world, err := common.NewWorld("entra-fresh", common.TenantConfig{UserCount: new(2000)})
	if err != nil {
		t.Fatal(err)
	}
	family := entrasignin.NewProjection()
	base := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	previous := map[string]uint64{}
	starts := map[string]time.Time{}
	// A between-poll resume updates one Graph event, leaving the other
	// methods and labels cached. Then read the cache and poll an empty window.
	for _, step := range []struct {
		minute int
		mode   common.AreaMode
		volume float64
	}{
		{0, common.AreaNormal, 2}, {5, common.AreaMuted, 1}, {6, common.AreaResumed, 1},
		{7, common.AreaNormal, 1}, {10, common.AreaNormal, 0}, {15, common.AreaResumed, 1},
	} {
		now := base.Add(time.Duration(step.minute) * time.Minute)
		tick := &common.Tick{World: world, Now: now, Shape: &shape.Engine{}, AreaMode: step.mode, Polls: &common.PollBatch{}, Handoffs: map[string]*common.Handoff{}}
		tick.Shape.SetVolumeMultiplier(step.volume)
		current := map[string]uint64{}
		updated := map[string]int{}
		standing := map[string]int{}
		out := &handoffCapture{tick: tick}
		out.check = func(name string, attrs map[string]any, start, at time.Time, count uint64, h *common.Handoff) {
			key := fmt.Sprint(name, attrs)
			if current[key] != 0 || count == 0 || count < previous[key] || !at.Equal(now) || (!starts[key].IsZero() && !start.Equal(starts[key])) {
				t.Fatalf("minute %d: invalid standing point %s", step.minute, key)
			}
			current[key], starts[key] = count, start
			standing[name]++
			fresh := count > previous[key]
			if fresh {
				updated[name]++
			}
			if fresh != (h != nil) {
				t.Errorf("minute %d: %s count %d -> %d, bound=%t", step.minute, key, previous[key], count, h != nil)
			}
			if h != nil && strings.HasPrefix(name, graph+".") != (h == tick.Handoffs[graph]) {
				t.Errorf("minute %d: wrong source for %s", step.minute, key)
			}
		}
		tick.Emitter = out
		if err := family.Emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if step.mode == common.AreaMuted {
			if len(current)+len(tick.Handoffs) != 0 {
				t.Fatal("muted output was attributed")
			}
			continue
		}
		for key := range previous {
			if current[key] == 0 {
				t.Fatalf("minute %d: lost cached %s", step.minute, key)
			}
		}
		previous = current
		if step.minute == 6 {
			for _, suffix := range []string{"requests", "endpoint_requests", "request.duration", "response.size"} {
				name := graph + "." + suffix
				if updated[name] != 1 || standing[name] < 2 {
					t.Fatalf("expected one changed and at least one cached %s, got %d of %d", name, updated[name], standing[name])
				}
			}
		}
		if (step.minute == 7 || step.minute == 10) && len(updated) > 0 {
			t.Fatalf("unexpected changes at minute %d: %v", step.minute, updated)
		}
		if step.minute == 15 {
			logs := 0
			for _, record := range out.logs {
				if record.EventName == graph {
					logs++
				}
			}
			if h := tick.Handoffs[graph]; h == nil || logs < 2 || h.Rows != logs-1 {
				t.Errorf("coincident Graph poll must exclude the resume event: %d logs, handoff %v", logs, h)
			}
		}
	}
}
