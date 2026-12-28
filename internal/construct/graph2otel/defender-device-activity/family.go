// SPDX-License-Identifier: AGPL-3.0-only

// Package defenderdeviceactivity owns the graph2otel defender-device-activity family.
package defenderdeviceactivity

import (
	"context"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
)

// Config gates the defender-device-activity family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

const (
	processEvent     = "defender.device_process"
	fileEvent        = "defender.device_file"
	certificateEvent = "defender.device_file_certificate"
	imageEvent       = "defender.device_image_load"
	registryEvent    = "defender.device_registry"
	pollInterval     = 15 * time.Minute
)

// Build exposes the standalone interval when no tenant roster is available.
// The runner uses BuildWithRoster for all five collectors.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "defender.device_process", Transport: common.TransportBlob, Interval: 15 * time.Minute,
	}), nil
}

// BuildWithRoster binds the family to selected devices from the tenant's shared roster.
// An empty selection opts out of device observations without disabling collector metadata.
func (c Config) BuildWithRoster(world *common.World, roster []devicefacts.Device) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	devices, err := bindEndpoints(world, roster)
	if err != nil {
		return common.Family{}, err
	}
	var tenant string
	var seed uint64
	signals := []core.SignalClass{core.OTLPMetrics}
	// A selected roster binds the tenant even when none of it is a Windows endpoint.
	bound := len(roster) > 0
	if bound {
		tenant, seed = world.TenantID, world.Seed
	}
	if len(devices) > 0 {
		signals = append(signals, core.OTLPLogs)
	}
	collectors := make([]common.Collector, 0, 5)
	for _, name := range []string{processEvent, fileEvent, certificateEvent, imageEvent, registryEvent} {
		collectors = append(collectors, common.Collector{Name: name, Transport: common.TransportBlob, Interval: pollInterval})
	}
	clock := common.Clock{Interval: pollInterval, PublicationLag: 3 * time.Minute}
	var lastPoll time.Time
	return common.Family{
		Collectors: collectors,
		Signals:    signals,
		Emit: func(ctx context.Context, tick *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if bound && (tick.World == nil || tick.World.TenantID != tenant || tick.World.Seed != seed) {
				return fmt.Errorf("defender device activity: tick does not match the bound tenant world")
			}
			for _, collector := range collectors {
				tick.Emitter.CollectorInterval(collector)
			}
			if len(devices) == 0 {
				return nil
			}
			_, end := clock.EventWindow(tick.Now)
			if !end.After(lastPoll) {
				return nil
			}
			if err := observe(ctx, tick, devices, end, clock.CollectionTime(end).Unix()/int64(pollInterval/time.Second)); err != nil {
				return err
			}
			for _, c := range collectors {
				tick.Source(c.Name)
				tick.CompleteSource(ctx, c.Name, nil)
			}
			lastPoll = end
			return nil
		},
	}, nil
}
