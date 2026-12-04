// SPDX-License-Identifier: AGPL-3.0-only

package graph2otel

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	logspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestWarmAreasKeepPollsMovingWithoutWireOutput(t *testing.T) {
	const selected, sibling = common.Area("sample"), common.Area("sample-sibling")
	start := time.Unix(1_800_000_000, 0).UTC()
	selection := common.AreaSelection{Muted: []common.Area{selected, ""}, Resumed: []common.Area{selected, "", "unknown"}}
	var prepared *common.Tick
	var clock time.Time
	var order []string
	prepare := func(_ context.Context, tick *common.Tick) error {
		prepared, clock = tick, tick.Now
		order = append(order, "prepare")
		if tick.AreaMode != common.AreaNormal {
			t.Fatalf("prepare ran in mode %v", tick.AreaMode)
		}
		// Neither input slice may be consulted after preparation starts.
		selection.Muted[0], selection.Resumed[0] = sibling, sibling
		return nil
	}
	checkTick := func(tick *common.Tick, name string) {
		t.Helper()
		order = append(order, name)
		if tick != prepared || !tick.Now.Equal(clock) {
			t.Fatalf("%s did not use the current prepared tick", name)
		}
	}
	next := start
	business := common.Family{
		Area: selected, RuntimeObservable: true, Signals: []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit: func(_ context.Context, tick *common.Tick) error {
			checkTick(tick, "selected")
			if !tick.Now.Before(next) {
				// Consume the due clock, even when this event is discarded.
				next = next.Add(2 * time.Minute)
				tick.Emitter.Log(common.TransportGraph, otlp.LogRecord{EventName: "teams.due", Time: tick.Now})
			}
			areaGauge(tick, "teams.selected", float64(tick.AreaMode))
			if tick.Now.Equal(start) {
				if tick.AreaMode != common.AreaMuted {
					t.Errorf("mute did not take precedence: area mode %v", tick.AreaMode)
				}
				tick.Emitter.StartupLog(otlp.LogRecord{EventName: "graph2otel.startup"})
				common.ScheduledLog(tick.Emitter, "witness", common.TransportGraph, otlp.LogRecord{EventName: "teams.hidden_witness"})
				tick.Emitter.CollectorInterval(common.Collector{Name: "hidden", Interval: time.Hour})
				tick.Emitter.ProcessMetric(otlp.Metric{Name: "graph2otel.hidden_process", Numbers: []otlp.NumberPoint{{Time: tick.Now}}})
				tick.Emitter.SeriesTotal()
			}
			return nil
		},
	}
	other := common.Family{
		Area: sibling, RuntimeObservable: true, Signals: []core.SignalClass{core.OTLPMetrics},
		Emit: func(_ context.Context, tick *common.Tick) error {
			checkTick(tick, "sibling")
			areaGauge(tick, "teams.sibling", float64(tick.AreaMode))
			return nil
		},
	}
	observer := common.Family{
		Signals: []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		AccountPolls: func(tick *common.Tick) error {
			checkTick(tick, "account")
			if tick.AreaMode != common.AreaNormal {
				t.Fatalf("account ran in mode %v", tick.AreaMode)
			}
			return nil
		},
		AfterPolls: func(_ context.Context, tick *common.Tick) error {
			checkTick(tick, "after")
			areaGauge(tick, "teams.observer", float64(tick.AreaMode))
			if tick.Now.After(start) {
				tick.Emitter.StartupLog(otlp.LogRecord{EventName: "graph2otel.startup"})
			}
			return nil
		},
	}
	witness := common.Family{
		Signals:           []core.SignalClass{core.OTLPLogs},
		NativeLogSchedule: core.NativeLogSchedule{Key: "witness", Period: time.Hour, NotBefore: func() time.Time { return start }},
		Emit: func(_ context.Context, tick *common.Tick) error {
			checkTick(tick, "witness")
			if tick.AreaMode != common.AreaNormal {
				t.Fatalf("unassigned family ran in mode %v", tick.AreaMode)
			}
			if tick.Now.Equal(start) {
				common.ScheduledLog(tick.Emitter, "witness", common.TransportGraph, otlp.LogRecord{EventName: "teams.witness"})
			}
			return nil
		},
	}
	built, err := BuildWithWorld(&common.World{}, []common.Family{business, other, witness, observer}, prepare, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	x := built.(*exporter)

	var mu sync.Mutex
	var wire []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, err := readAreaWire(r)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		wire = append(wire, got...)
		mu.Unlock()
	}))
	defer srv.Close()
	logs := &areaScheduledWriter{LogsSink: otlp.NewLogs(srv.URL, "", "", false)}
	world := &core.World{OTLPLogs: logs, OTLPMetrics: otlp.NewMetrics(srv.URL, "", "", false)}
	for _, tc := range []struct {
		minute int
		normal bool
		want   []string
	}{
		{0, false, []string{"teams.witness", "teams.observer=0", "teams.sibling=0"}},
		{1, false, []string{"graph2otel.startup", "teams.observer=0", "teams.selected=2", "teams.sibling=0"}},
		{2, true, []string{"teams.due", "teams.observer=0", "teams.selected=0", "teams.sibling=0"}},
	} {
		now := start.Add(time.Duration(tc.minute) * time.Minute)
		order = nil
		if tc.normal {
			err = x.Tick(t.Context(), now, world)
		} else {
			if tc.minute == 1 {
				selection = common.AreaSelection{Muted: []common.Area{"unknown"}, Resumed: []common.Area{selected}}
			}
			err = x.TickWithAreas(t.Context(), now, world, selection)
		}
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(order, []string{"prepare", "selected", "sibling", "witness", "account", "after"}) {
			t.Errorf("minute %d invocation order = %v", tc.minute, order)
		}
		mu.Lock()
		got := wire
		wire = nil
		mu.Unlock()
		if !slices.Equal(got, tc.want) {
			t.Errorf("minute %d wire = %v, want %v", tc.minute, got, tc.want)
		}
	}
	if !slices.Equal(logs.marks, []string{"witness"}) {
		t.Fatalf("scheduled marks = %v", logs.marks)
	}
}

func TestMutedFailureRestoresTickBeforeAccounting(t *testing.T) {
	failure := errors.New("source failed")
	var real common.Emitter
	var accounted bool
	built, err := BuildWithWorld(&common.World{}, []common.Family{
		{Area: "sample", RuntimeObservable: true, Signals: []core.SignalClass{core.OTLPLogs}, Emit: func(_ context.Context, tick *common.Tick) error {
			tick.Emitter.StartupLog(otlp.LogRecord{EventName: "graph2otel.startup"})
			return failure
		}},
		{AccountPolls: func(tick *common.Tick) error {
			accounted = true
			if tick.Emitter != real || tick.AreaMode != common.AreaNormal {
				t.Error("failed callback leaked its muted emitter or mode into accounting")
			}
			return nil
		}, AfterPolls: func(context.Context, *common.Tick) error {
			t.Error("post-poll rendering ran after failure")
			return nil
		}},
	}, func(_ context.Context, tick *common.Tick) error { real = tick.Emitter; return nil }, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	logs := &areaLogCapture{}
	err = built.(*exporter).TickWithAreas(t.Context(), time.Unix(100, 0), &core.World{OTLPLogs: logs}, common.AreaSelection{Muted: []common.Area{"sample"}})
	if !errors.Is(err, failure) || !accounted || len(logs.names) != 0 {
		t.Fatalf("muted failure = %v, accounted = %v, emitted logs = %v", err, accounted, logs.names)
	}
}

func areaGauge(tick *common.Tick, name string, value float64) {
	tick.Emitter.Metric(otlp.Metric{Name: name, Numbers: []otlp.NumberPoint{{Time: tick.Now, Value: value}}})
}

type areaScheduledWriter struct {
	*otlp.LogsSink
	marks []string
}

func (w *areaScheduledWriter) WriteScheduled(ctx context.Context, resources []otlp.LogResource, key string) error {
	w.marks = append(w.marks, key)
	return w.Write(ctx, resources)
}

func readAreaWire(r *http.Request) ([]string, error) {
	gz, err := gzip.NewReader(r.Body)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	data, err := io.ReadAll(gz)
	if err != nil {
		return nil, err
	}
	var got []string
	switch r.URL.Path {
	case "/v1/logs":
		var request logspb.ExportLogsServiceRequest
		if err := proto.Unmarshal(data, &request); err != nil {
			return nil, err
		}
		for _, resource := range request.ResourceLogs {
			for _, scope := range resource.ScopeLogs {
				for _, rec := range scope.LogRecords {
					got = append(got, rec.EventName)
				}
			}
		}
	case "/v1/metrics":
		var request metricspb.ExportMetricsServiceRequest
		if err := proto.Unmarshal(data, &request); err != nil {
			return nil, err
		}
		for _, resource := range request.ResourceMetrics {
			for _, scope := range resource.ScopeMetrics {
				for _, m := range scope.Metrics {
					points := m.GetGauge().GetDataPoints()
					if len(points) == 0 {
						return nil, fmt.Errorf("unexpected metric %q without gauge points", m.Name)
					}
					for _, point := range points {
						got = append(got, fmt.Sprintf("%s=%g", m.Name, point.GetAsDouble()))
					}
				}
			}
		}
	default:
		return nil, fmt.Errorf("unexpected request path %q", r.URL.Path)
	}
	if len(got) == 0 {
		return nil, fmt.Errorf("unexpected empty frame on %q", r.URL.Path)
	}
	return got, nil
}
