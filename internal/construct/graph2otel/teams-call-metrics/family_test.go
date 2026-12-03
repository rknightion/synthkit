// SPDX-License-Identifier: AGPL-3.0-only

package teamscallmetrics

import (
	"slices"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

type intervalCapture struct {
	common.Emitter // Fail on any emission other than the expected interval.
	intervals      []common.Collector
}

func (c *intervalCapture) CollectorInterval(collector common.Collector) {
	c.intervals = append(c.intervals, collector)
}

func TestBuildKeepsCallMetricsPassive(t *testing.T) {
	t.Run("default_off", func(t *testing.T) {
		family, err := (Config{}).Build()
		if err != nil {
			t.Fatal(err)
		}
		if family.Emit != nil || len(family.Collectors) != 0 || len(family.Signals) != 0 {
			t.Fatal("default configuration registered a collector, signal or emitter")
		}
	})
	t.Run("explicit_enabled", func(t *testing.T) {
		family, err := (Config{Enabled: true}).Build()
		if err != nil {
			t.Fatal(err)
		}
		want := []common.Collector{{Name: "teams.call_records", Transport: common.TransportGraph, Interval: 5 * time.Minute}}
		if !slices.Equal(family.Collectors, want) || !slices.Equal(family.Signals, []core.SignalClass{core.OTLPMetrics}) || family.Emit == nil {
			t.Fatalf("expected the interval-only family, got collectors %v, signals %v, emitter present %t", family.Collectors, family.Signals, family.Emit != nil)
		}
		out := new(intervalCapture)
		if err := family.Emit(t.Context(), &common.Tick{Emitter: out}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(out.intervals, want) {
			t.Fatalf("expected exactly one configured interval %v, got %v", want, out.intervals)
		}
	})
}
