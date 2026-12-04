// SPDX-License-Identifier: AGPL-3.0-only

package graph2otel

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestFreshAreaPreparedCohort(t *testing.T) {
	const selected, sibling, unsupported = common.Area("selected"), common.Area("sibling"), common.Area("unsupported")
	now := time.Unix(1_800_000_000, 0).UTC()
	var selection common.AreaSelection
	var wantFresh bool
	var prepares int
	ordinary := &callfacts.Call{ID: "ordinary"}
	edge := &callfacts.Call{ID: "edge"}
	var preparedTick *common.Tick
	prepared := common.NewPrepared(func(_ context.Context, tick *common.Tick) (callfacts.Batch, error) {
		prepares++
		preparedTick = tick
		if tick.AreaMode != common.AreaNormal || !tick.Now.Equal(now) {
			t.Fatalf("prepare got mode %v at %s, want normal at %s", tick.AreaMode, tick.Now, now)
		}
		if tick.FreshArea == nil {
			t.Fatal("exporter did not supply the fresh-area lookup before Prepare")
		}
		checkLookup := func(phase string) {
			t.Helper()
			for _, area := range []common.Area{selected, sibling, unsupported, ""} {
				if got, want := tick.FreshArea(area), area == selected && wantFresh; got != want {
					t.Fatalf("prepare %s: FreshArea(%q) = %t, want %t", phase, area, got, want)
				}
			}
		}
		checkLookup("before caller mutation")
		// A setter changing its input after dispatch cannot change this tick.
		if len(selection.Resumed) > 0 {
			selection.Resumed[0] = sibling
		}
		if len(selection.Muted) > 0 {
			selection.Muted[0] = selected
		}
		checkLookup("after caller mutation")
		batch := callfacts.Batch{
			Calls:    []*callfacts.Call{ordinary},
			Versions: []callfacts.Version{{Call: ordinary, Number: 2}},
			Source:   callfacts.SourceBatch{Origin: tick.Now.Add(-time.Hour), From: tick.Now.Add(-time.Minute), Through: tick.Now},
		}
		if tick.FreshArea(selected) {
			batch.Edge = &callfacts.Cohort{Calls: []*callfacts.Call{edge}, Versions: []callfacts.Version{{Call: edge, Number: 1}}}
		}
		return batch, nil
	})
	family := func(area common.Area) common.Family {
		return common.Family{
			Area: area, RuntimeObservable: true, Signals: []core.SignalClass{core.OTLPLogs},
			Emit: prepared.Project(func(_ context.Context, tick *common.Tick, batch callfacts.Batch) error {
				if tick != preparedTick || !tick.Now.Equal(now) {
					t.Fatal("projection did not use the prepared tick and clock")
				}
				wantSource := callfacts.SourceBatch{Origin: now.Add(-time.Hour), From: now.Add(-time.Minute), Through: now}
				if !slices.Equal(batch.Calls, []*callfacts.Call{ordinary}) || len(batch.Versions) != 1 ||
					batch.Versions[0].Call != ordinary || batch.Versions[0].Number != 2 || batch.Source != wantSource {
					t.Fatalf("ordinary batch changed for %q: %+v", area, batch)
				}
				if !wantFresh && batch.Edge != nil {
					t.Fatalf("projection %q received edge evidence without an admitted edge", area)
				}
				emit := func(id string) {
					tick.Emitter.Log(common.TransportGraph, otlp.LogRecord{EventName: string(area) + "." + id, Time: tick.Now})
				}
				emit(batch.Calls[0].ID)
				if tick.FreshArea(area) {
					if tick.AreaMode != common.AreaResumed || batch.Edge == nil ||
						!slices.Equal(batch.Edge.Calls, []*callfacts.Call{edge}) || len(batch.Edge.Versions) != 1 ||
						batch.Edge.Versions[0].Call != edge || batch.Edge.Versions[0].Number != 1 {
						t.Fatalf("fresh projection %q got mode %v and cohort %+v", area, tick.AreaMode, batch.Edge)
					}
					emit(batch.Edge.Calls[0].ID)
				}
				return nil
			}),
		}
	}
	built, err := BuildWithWorld(&common.World{}, []common.Family{family(selected), family(sibling)}, prepared.Prepare, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	x := built.(*exporter)
	for _, step := range []struct {
		selection common.AreaSelection
		fresh     bool
		want      []string
	}{
		{common.AreaSelection{Muted: []common.Area{selected}, Resumed: []common.Area{selected, unsupported, ""}}, false, []string{"sibling.ordinary"}},
		{common.AreaSelection{Muted: []common.Area{unsupported}, Resumed: []common.Area{selected, unsupported, ""}}, true, []string{"selected.edge", "selected.ordinary", "sibling.ordinary"}},
		{common.AreaSelection{}, false, []string{"selected.ordinary", "sibling.ordinary"}},
	} {
		selection, wantFresh = step.selection, step.fresh
		log := &areaLogCapture{}
		before := prepares
		if err := x.TickWithAreas(t.Context(), now, &core.World{OTLPLogs: log}, selection); err != nil {
			t.Fatal(err)
		}
		slices.Sort(log.names)
		if prepares != before+1 || !slices.Equal(log.names, step.want) {
			t.Fatalf("at %s got %d prepares and output %v, want one prepare and %v", now, prepares-before, log.names, step.want)
		}
		now = now.Add(time.Minute)
	}
}
