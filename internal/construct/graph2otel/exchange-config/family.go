// SPDX-License-Identifier: AGPL-3.0-only

// Package exchangeconfig owns the graph2otel exchange-config family.
package exchangeconfig

import (
	"context"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the exchange-config family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build schedules Exchange Online configuration snapshots for the admitted world.
func (c Config) Build(world *common.World) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	if world == nil || world.TenantID == "" {
		return common.Family{}, fmt.Errorf("a materialised tenant world is required")
	}
	const interval = time.Hour
	const mailboxes = "m365.exchange_mailboxes"
	// The pinned Graph2otel default OTLP reader observes snapshots every minute,
	// independently of the hourly Exchange collectors (internal/telemetry/provider.go).
	const metricInterval = time.Minute
	collectors := []common.Collector{
		{Name: "m365.exchange_accepted_domains", Transport: common.TransportExchangeOnline, Interval: interval},
		{Name: "m365.exchange_dkim", Transport: common.TransportExchangeOnline, Interval: interval},
		{Name: "m365.exchange_audit_config", Transport: common.TransportExchangeOnline, Interval: interval},
		{Name: "m365.exchange_org_config", Transport: common.TransportExchangeOnline, Interval: interval},
		{Name: "m365.exchange_connectors", Transport: common.TransportExchangeOnline, Interval: interval},
		{Name: mailboxes, Transport: common.TransportExchangeOnline, Interval: interval},
	}
	facts := fictionalInventory(world)
	gauges := inventoryGauges(world)
	var nextPoll, nextObservation, lastTick time.Time
	return common.Family{
		RuntimeObservable: true,
		Collectors:        collectors,
		Signals:           []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit: func(ctx context.Context, tick *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			resumed := tick.AreaMode == common.AreaResumed
			if tick.Now.After(lastTick) {
				lastTick = tick.Now
			} else if resumed {
				// A resume observation must not repeat or precede an accepted tick.
				return nil
			}
			pollDue := !tick.Now.Before(nextPoll)
			if pollDue {
				nextPoll = tick.Now.Add(interval)
				// The snapshot reads immutable source facts even when muted.
				// Only the mailbox census can be empty. Model one second per
				// logical inventory read, independent of rendering and export.
				for _, collector := range collectors {
					result := common.PollSuccess
					if collector.Name == mailboxes && len(world.Users) == 0 {
						result = common.PollEmpty
					}
					tick.RecordCompletedPoll(common.CompletedPoll{
						Collector: collector.Name, Finished: tick.Now, Duration: time.Second, Result: result,
					})
				}
			}
			observationDue := !tick.Now.Before(nextObservation)
			if observationDue {
				if nextObservation.IsZero() {
					nextObservation = tick.Now
				}
				// Keep the reader's phase on odd ticks and skip missed exports.
				nextObservation = tick.Now.Add(metricInterval - tick.Now.Sub(nextObservation)%metricInterval)
			}
			if tick.AreaMode == common.AreaMuted {
				return nil
			}
			for _, collector := range collectors {
				tick.Emitter.CollectorInterval(collector)
			}
			if pollDue || resumed {
				projectInventoryLogs(tick, facts)
			}
			if observationDue || resumed {
				observeInventory(tick, gauges)
			}
			return nil
		},
	}, nil
}
