// SPDX-License-Identifier: AGPL-3.0-only

// Package intuneanalytics owns the graph2otel intune-analytics family.
package intuneanalytics

import (
	"context"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
)

// Config gates the intune-analytics family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

var collector = common.Collector{Name: "intune.endpoint_analytics", Transport: common.TransportGraph, Interval: time.Hour}

// Build retains interval-only registration until composition supplies a roster.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, collector), nil
}

// BuildWithRoster binds Endpoint Analytics to the selected devices of an admitted tenant.
// Composition supplies the shared roster once. An empty selection does not create a fleet.
func (c Config) BuildWithRoster(world *common.World, roster []devicefacts.Device) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	devices, err := selectDevices(world, roster)
	if err != nil {
		return common.Family{}, err
	}
	tenant, seed := world.TenantID, world.Seed
	var nextPoll time.Time
	var histograms histogramSeries
	var gauges common.GaugeSnapshot
	var report *reportSnapshot
	return common.Family{
		Collectors: []common.Collector{collector},
		Signals:    []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit: func(ctx context.Context, tick *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if tick == nil || tick.World == nil || tick.World.TenantID != tenant || tick.World.Seed != seed {
				return fmt.Errorf("intune analytics tick does not match the admitted tenant world")
			}
			tick.Emitter.CollectorInterval(collector)
			if tick.Now.Before(nextPoll) {
				gauges.Observe(tick)
				return nil
			}
			// Poll immediately on start. After an outage collect the current
			// snapshot once, rather than simulating historical collector runs.
			nextPoll = tick.Now.Add(collector.Interval)
			// Model yesterday's complete UTC day becoming available at 06:00
			// UTC. This publication delay is a synthetic assumption, not a
			// promise about Graph's report refresh schedule.
			cutoff := tick.Now.UTC().Add(-6 * time.Hour).Truncate(24 * time.Hour)
			if report == nil || !report.cutoff.Equal(cutoff) {
				fresh := makeReport(devices, seed, cutoff)
				report = &fresh
			}
			tick.Source(collector.Name)
			// Filter startup-process requests by the selected managed devices.
			tick.GraphBatch(len(report.devices))
			render(gauges.Poll(tick), report, &histograms)
			tick.CompleteSource(ctx, collector.Name, nil)
			return nil
		},
	}, nil
}
