// SPDX-License-Identifier: AGPL-3.0-only

package selfobscollectors

import (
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
	if want["graph2otel.scrape.outcomes"].Value != 1 || !want["graph2otel.scrape.outcomes"].Start.Equal(start) ||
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
			if p.Attrs["collector"] == collector {
				out[m.Name] = p
			}
		}
	}
	return out
}
