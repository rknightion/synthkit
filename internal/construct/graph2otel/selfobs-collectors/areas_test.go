// SPDX-License-Identifier: AGPL-3.0-only

package selfobscollectors

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestPausedCollectorHealthIsHiddenButRetained(t *testing.T) {
	family, err := (Config{Enabled: true}).Build()
	if err != nil {
		t.Fatal(err)
	}
	const selected, sibling = "teams.phone_numbers", "teams.call_records"
	start := time.Unix(1_800_000_000, 0).UTC()
	collectors := []common.Collector{
		{Name: selected, Transport: common.TransportTeamsAdmin, Interval: time.Hour},
		{Name: sibling, Transport: common.TransportGraph, Interval: time.Minute},
	}
	project := func(now time.Time, pause bool, poll *common.CompletedPoll) *healthCapture {
		t.Helper()
		capture := &healthCapture{}
		tick := &common.Tick{
			World: &common.World{}, Now: now, Collectors: collectors, Emitter: capture,
			Polls: &common.PollBatch{}, Process: common.ExporterProcess{Started: start},
			CollectorPaused: func(name string) bool { return pause && name == selected },
		}
		if poll != nil {
			tick.RecordCompletedPoll(*poll)
		}
		if err := family.AccountPolls(tick); err != nil {
			t.Fatal(err)
		}
		if err := family.AfterPolls(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		return capture
	}
	first := start.Add(time.Minute)
	watermark := start.Add(-time.Minute)
	poll := common.CompletedPoll{Collector: selected, Finished: first, Duration: time.Second, Result: common.PollSuccess, Watermark: &watermark}
	baseline := project(first, false, &poll)
	paused := project(first.Add(time.Hour), true, nil)
	if !slices.Equal(paused.intervals, []string{sibling}) {
		t.Fatalf("paused intervals = %v, want only %s", paused.intervals, sibling)
	}
	if points := paused.collectorPoints(selected); len(points) != 0 {
		t.Fatalf("paused collector still emitted health: %v", points)
	}
	if points := paused.collectorPoints(sibling); points["graph2otel.collector.availability"].Attrs["state"] != "starting" {
		t.Fatalf("sibling availability disappeared or changed: %v", points)
	}
	resumed := project(first.Add(2*time.Hour), false, nil)
	if !slices.Equal(resumed.intervals, []string{selected, sibling}) {
		t.Fatalf("resumed intervals = %v", resumed.intervals)
	}
	want := baseline.collectorPoints(selected)
	if want["graph2otel.collection.outcomes"].Value != 1 || !want["graph2otel.collection.outcomes"].Start.Equal(start) ||
		want["graph2otel.collector.watermark_timestamp"].Value != float64(watermark.Unix()) {
		t.Fatalf("missing baseline outcome, start or watermark: %v", want)
	}
	for name, point := range want {
		point.Time = first.Add(2 * time.Hour)
		want[name] = point
	}
	if got := resumed.collectorPoints(selected); !reflect.DeepEqual(got, want) {
		t.Fatalf("resumed health changed state instead of only observation time: got %v, want %v", got, want)
	}
}

func TestMutedCompletionsRetainLatestHealthWithoutCounting(t *testing.T) {
	family, err := (Config{Enabled: true}).Build()
	if err != nil {
		t.Fatal(err)
	}
	const selected, shared = "teams.phone_numbers", "teams.call_records"
	start := time.Unix(1_800_000_000, 0).UTC()
	collectors := []common.Collector{
		{Name: selected, Transport: common.TransportTeamsAdmin, Interval: time.Hour},
		{Name: shared, Transport: common.TransportGraph, Interval: time.Minute},
	}
	project := func(minute int, muted bool, polls ...common.CompletedPoll) *healthCapture {
		t.Helper()
		capture := &healthCapture{}
		tick := &common.Tick{
			World: &common.World{}, Now: start.Add(time.Duration(minute) * time.Minute),
			Collectors: collectors, Emitter: capture, Polls: &common.PollBatch{},
			Process:         common.ExporterProcess{Started: start},
			CollectorPaused: func(name string) bool { return muted && name == selected },
		}
		for _, poll := range polls {
			tick.RecordCompletedPoll(poll)
		}
		if err := family.AccountPolls(tick); err != nil {
			t.Fatal(err)
		}
		if err := family.AfterPolls(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		return capture
	}
	poll := func(name string, minute int, result common.PollResult) common.CompletedPoll {
		return common.CompletedPoll{Collector: name, Finished: start.Add(time.Duration(minute) * time.Minute), Duration: 2 * time.Second, Result: result}
	}
	visibleFailure := poll(selected, 1, common.PollFailure)
	project(1, false, visibleFailure, poll(shared, 1, common.PollSuccess))
	warmSuccess := poll(selected, 2, common.PollSuccess)
	watermark := start.Add(time.Minute)
	warmSuccess.Watermark = &watermark
	project(2, true, warmSuccess, poll(shared, 2, common.PollSuccess))
	warmFailure := poll(selected, 3, common.PollFailure)
	warmFailure.Cause, warmFailure.Err = "timeout", context.DeadlineExceeded
	muted := project(3, true, warmFailure, poll(shared, 3, common.PollSuccess))
	if !slices.Equal(muted.intervals, []string{shared}) || len(muted.collectorPoints(selected)) != 0 ||
		muted.collectorPoints(shared)["graph2otel.collection.outcomes"].Value != 3 {
		t.Fatalf("muted output leaked or interrupted the active collector: %+v", muted)
	}

	assertSums := func(capture *healthCapture, n float64, at time.Time) {
		t.Helper()
		want := map[string]map[string]any{
			"io.m7kni.exporter.collector.errors": {attrCollector: selected, "error.type": "error"},
			"graph2otel.collection.outcomes":     {attrCollector: selected, "result": "failure", "ingest_transport": "teams_admin"},
		}
		for _, m := range capture.metrics {
			if m.Kind != otlp.MetricSum {
				continue
			}
			for _, point := range m.Numbers {
				if point.Attrs[attrCollector] != selected {
					continue
				}
				if point.Value != n || !point.Start.Equal(start) || !point.Time.Equal(at) || !reflect.DeepEqual(point.Attrs, want[m.Name]) {
					t.Fatalf("%s leaked hidden increments or changed start: %+v", m.Name, point)
				}
				delete(want, m.Name)
			}
		}
		if len(want) != 0 {
			t.Fatalf("missing retained sums: %v", want)
		}
		var sawHist bool
		for _, m := range capture.metrics {
			if m.Name != "io.m7kni.exporter.collector.duration" {
				continue
			}
			for _, h := range m.Histograms {
				if h.Attrs[attrCollector] != selected {
					continue
				}
				wantAttrs := map[string]any{attrCollector: selected, "error.type": "error"}
				if h.Count != uint64(n) || h.Sum != 2*n || !h.Start.Equal(start) || !h.Time.Equal(at) || !reflect.DeepEqual(h.Attrs, wantAttrs) {
					t.Fatalf("duration histogram leaked hidden increments or changed start: %+v", h)
				}
				sawHist = true
			}
		}
		if !sawHist {
			t.Fatalf("missing retained duration histogram for %s", selected)
		}
	}
	resumed := project(4, false)
	points := resumed.collectorPoints(selected)
	if !slices.Equal(resumed.intervals, []string{selected, shared}) ||
		points["graph2otel.collector.availability"].Attrs["state"] != "failed" || points["graph2otel.collector.availability"].Attrs["reason"] != "timeout" {
		t.Fatalf("did not resume the latest availability and roster: %+v", resumed)
	}
	for name, want := range map[string]float64{
		"graph2otel.collection.success": 0, "graph2otel.collection.budget": 2.0 / 3600, "graph2otel.collection.staleness": 60,
		"graph2otel.collection.last_timestamp":               float64(warmFailure.Finished.Unix()),
		"io.m7kni.exporter.collector.last_success.timestamp": float64(warmSuccess.Finished.Unix()),
		"graph2otel.collector.watermark_timestamp":           float64(watermark.Unix()),
	} {
		if got, ok := points[name]; !ok || got.Value != want || !got.Time.Equal(start.Add(4*time.Minute)) {
			t.Fatalf("%s = %+v, want latest value %v at resume", name, got, want)
		}
	}
	assertSums(resumed, 1, start.Add(4*time.Minute))
	assertSums(project(5, false, poll(selected, 5, common.PollFailure)), 2, start.Add(5*time.Minute))
}

type healthCapture struct {
	common.Emitter
	intervals []string
	metrics   []otlp.Metric
}

func (h *healthCapture) CollectorInterval(c common.Collector) {
	h.intervals = append(h.intervals, c.Name)
}
func (h *healthCapture) Metric(m otlp.Metric)    { h.metrics = append(h.metrics, m) }
func (*healthCapture) StartupLog(otlp.LogRecord) {}

func (h *healthCapture) collectorPoints(collector string) map[string]otlp.NumberPoint {
	out := make(map[string]otlp.NumberPoint)
	for _, m := range h.metrics {
		for _, p := range m.Numbers {
			if p.Attrs[attrCollector] == collector {
				out[m.Name] = p
			}
		}
	}
	return out
}
