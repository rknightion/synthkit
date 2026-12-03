// SPDX-License-Identifier: AGPL-3.0-only

// Package m365teams owns the graph2otel m365-teams family.
package m365teams

import (
	"context"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the m365-teams family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant m365-teams family.
func (c Config) Build() (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	collectors := []common.Collector{
		{Name: censusCollector, Transport: common.TransportGraph, Interval: censusCadence},
		{Name: usageCollector, Transport: common.TransportGraph, Interval: usageCadence},
	}
	var state *snapshots
	return common.Family{
		RuntimeObservable: true,
		Collectors:        collectors,
		Signals:           []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit: func(ctx context.Context, tick *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if state == nil {
				state = newSnapshots(tick.World)
			}
			for _, collector := range collectors {
				tick.Emitter.CollectorInterval(collector)
			}
			state.emit(tick)
			return nil
		},
	}, nil
}
