// SPDX-License-Identifier: AGPL-3.0-only

package graph2otel

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestRuntimeAreasSelectFamiliesOncePerTick(t *testing.T) {
	const first, second = common.Area("first"), common.Area("second")
	collector := func(name string) common.Collector {
		return common.Collector{Name: name, Transport: common.TransportGraph, Interval: time.Minute}
	}
	onlyFirst, shared, stubShared := collector("first"), collector("shared"), collector("stub-shared")
	makeFamily := func(area common.Area, collectors ...common.Collector) common.Family {
		var rendered int
		return common.Family{
			Area: area, RuntimeObservable: true, Collectors: collectors, Signals: []core.SignalClass{core.OTLPLogs},
			Emit: func(_ context.Context, tick *common.Tick) error {
				rendered++
				tick.Emitter.Log(common.TransportGraph, otlp.LogRecord{EventName: "teams." + string(area), Attrs: map[string]any{"rendered": rendered}})
				return nil
			},
		}
	}
	observe := common.Family{
		Signals: []core.SignalClass{core.OTLPLogs},
		AfterPolls: func(_ context.Context, tick *common.Tick) error {
			tick.Emitter.StartupLog(otlp.LogRecord{EventName: "graph2otel.startup"})
			return nil
		},
	}
	var prepared int
	var active []string
	paused := []common.Area{first}
	prepare := func(_ context.Context, tick *common.Tick) error {
		prepared++
		active = nil
		for _, c := range tick.Collectors {
			if tick.CollectorActive(c.Name) {
				active = append(active, c.Name)
			}
		}
		// A callback changing the input must not change the already-admitted tick.
		paused[0] = second
		return nil
	}
	families := []common.Family{makeFamily(first, onlyFirst, shared, stubShared), makeFamily(second, shared), common.IntervalStub(true, stubShared), observe}
	built, err := BuildWithWorld(&common.World{}, families, prepare, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	x := built.(*exporter)
	if got := x.RuntimeAreas(); !slices.Equal(got, []common.Area{first, second}) {
		t.Fatalf("runtime areas = %v", got)
	} else {
		got[0] = "changed"
	}
	if got := x.RuntimeAreas(); !slices.Equal(got, []common.Area{first, second}) {
		t.Fatalf("runtime area copy changed exporter metadata: %v", got)
	}
	// The caller's build slices cannot rewrite immutable ownership.
	families[0].Collectors[0] = collector("changed")
	families[0].Signals[0] = core.OTLPMetrics
	all := []core.SignalClass{core.OTLPMetrics, core.OTLPLogs}
	for _, tc := range []struct {
		mask []common.Area
		want []core.SignalClass
	}{
		{nil, all}, {[]common.Area{"unknown", ""}, all}, {paused, all}, {[]common.Area{second}, all},
		{[]common.Area{first, second, first}, []core.SignalClass{core.OTLPMetrics}},
	} {
		got := x.EffectiveSignals(tc.mask)
		if !slices.Equal(got, tc.want) {
			t.Fatalf("effective signals with %v paused = %v, want %v", tc.mask, got, tc.want)
		}
		got[0] = core.Metrics
	}
	if got := x.Signals(); !slices.Equal(got, all) || prepared != 0 {
		t.Fatalf("inspection affected declarations or ran preparation: signals %v, preparations %d", got, prepared)
	}

	logs := &areaLogCapture{}
	world := &core.World{OTLPLogs: logs}
	now := time.Unix(0, 0)
	if err := x.TickWithAreas(t.Context(), now, world, common.AreaSelection{Muted: paused}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(active, []string{"shared", "stub-shared"}) || !slices.Equal(logs.names, []string{"graph2otel.startup", "teams.second"}) {
		t.Fatalf("first paused: collectors %v, logs %v", active, logs.names)
	}
	logs.names, logs.rendered = nil, nil
	if err := x.TickWithAreas(t.Context(), now.Add(time.Minute), world, common.AreaSelection{Muted: []common.Area{first, second}}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(active, []string{"stub-shared"}) || len(logs.names) != 0 {
		t.Fatalf("both paused: collectors %v, logs %v", active, logs.names)
	}
	if err := x.Tick(t.Context(), now.Add(time.Hour), world); err != nil {
		t.Fatal(err)
	}
	if prepared != 3 || !slices.Equal(active, []string{"first", "shared", "stub-shared"}) ||
		!slices.Equal(logs.names, []string{"teams.first", "teams.second"}) || !slices.Equal(logs.rendered, []int{3, 3}) {
		t.Fatalf("unmasked tick after pause: preparations %d, collectors %v, logs %v, renders %v", prepared, active, logs.names, logs.rendered)
	}
}

func TestRuntimeAreasRejectInvalidBindings(t *testing.T) {
	base := common.Family{
		Area: "example", RuntimeObservable: true, Signals: []core.SignalClass{core.OTLPLogs},
		Emit: func(context.Context, *common.Tick) error { return nil },
	}
	stub := common.IntervalStub(true, common.Collector{Name: "stub", Transport: common.TransportGraph, Interval: time.Minute})
	stub.Area = base.Area
	for _, tc := range []struct {
		name   string
		change func(*common.Family)
	}{
		{"interval stub", func(f *common.Family) { *f = stub }},
		{"nil emitter", func(f *common.Family) { f.Emit = nil }},
		{"no native signals", func(f *common.Family) { f.Signals = nil }},
		{"non-native signal", func(f *common.Family) { f.Signals = []core.SignalClass{core.Metrics} }},
		{"poll account", func(f *common.Family) { f.AccountPolls = func(*common.Tick) error { return nil } }},
		{"poll observer", func(f *common.Family) { f.AfterPolls = f.Emit }},
		{"readiness witness", func(f *common.Family) {
			f.NativeLogSchedule = core.NativeLogSchedule{Key: "example", Period: time.Hour, NotBefore: func() time.Time { return time.Time{} }}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := base
			tc.change(&f)
			built, err := BuildWithWorld(&common.World{}, []common.Family{f}, nil, nil, false)
			if err == nil || built != nil {
				t.Fatalf("invalid family admitted: built %v, error %v", built, err)
			}
		})
	}
	built, err := BuildWithWorld(&common.World{}, []common.Family{base, base}, nil, nil, false)
	if err == nil || built != nil || !strings.Contains(err.Error(), "duplicate runtime area") {
		t.Fatalf("duplicate area not refused: built %v, error %v", built, err)
	}
}

type areaLogCapture struct {
	names    []string
	rendered []int
}

func (c *areaLogCapture) Write(_ context.Context, resources []otlp.LogResource) error {
	for _, r := range resources {
		for _, rec := range r.Records {
			c.names = append(c.names, rec.EventName)
			if n, ok := rec.Attrs["rendered"].(int); ok {
				c.rendered = append(c.rendered, n)
			}
		}
	}
	return nil
}
