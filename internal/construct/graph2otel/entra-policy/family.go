// SPDX-License-Identifier: AGPL-3.0-only

// Package entrapolicy owns the graph2otel entra-policy family.
package entrapolicy

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Config gates the entra-policy family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// The collector defaults at graph2otel 752c2ae apply independently. Use
// the same projections for the complete inventory and scheduled snapshots.
var sources = [...]struct {
	name     string
	interval time.Duration
	project  func(snapshot)
}{
	{"entra.agreements", 15 * time.Minute, agreements},
	{"entra.auth_methods_policy", 15 * time.Minute, authenticationMethods},
	{"entra.auth_strength", 15 * time.Minute, authenticationStrength},
	{"entra.conditional_access", 15 * time.Minute, conditionalAccess},
	{"entra.cross_tenant_access", 15 * time.Minute, crossTenantAccess},
	{"entra.gsa", 6 * time.Hour, globalSecureAccess},
	{"entra.related_tenants", 6 * time.Hour, relatedTenants},
	{"entra.tenant_policy", 6 * time.Hour, tenantPolicy},
}

// Build schedules policy snapshots for one tenant supplied at tick time.
func (c Config) Build() (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	collectors := make([]common.Collector, len(sources))
	for i, source := range sources {
		collectors[i] = common.Collector{Name: source.name, Interval: source.interval, Transport: common.TransportGraph}
	}
	var gauges [len(sources)][]otlp.Metric
	var tenant string
	var first, last time.Time
	return common.Family{
		RuntimeObservable: true,
		Collectors:        collectors,
		Signals:           []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit: func(ctx context.Context, tick *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if tick.World == nil || tick.World.TenantID == "" || tenant != "" && tenant != tick.World.TenantID {
				return errors.New("entra-policy requires the same tenant world on every tick")
			}
			initial := tenant == ""
			if initial {
				first, tenant = tick.Now, tick.World.TenantID
			} else if !tick.Now.After(last) {
				return nil
			}
			// Crossing a boundary takes one current snapshot even after a gap.
			// A resume takes an extra snapshot without shifting the regular grid.
			due := func(interval time.Duration) bool {
				return tick.AreaMode == common.AreaResumed || initial ||
					tick.Now.Sub(first)/interval > last.Sub(first)/interval
			}
			for i, source := range sources {
				tick.Emitter.CollectorInterval(collectors[i])
				if !due(source.interval) {
					continue
				}
				tick.Source(source.name)
				out := &snapshotEmitter{Emitter: tick.Emitter}
				source.project(snapshot{tick: tick, World: tick.World, Now: tick.Now, Emitter: out})
				gauges[i] = out.metrics
				tick.RecordCompletedPoll(common.CompletedPoll{Collector: source.name, Finished: tick.Now, Result: common.PollSuccess})
			}
			// The SDK reader observes standing gauges every 60 seconds
			// (graph2otel internal/telemetry/provider.go), independently of polls.
			if due(time.Minute) {
				for i, group := range gauges {
					tick.FreshSource(sources[i].name)
					for _, m := range group {
						m.Numbers = slices.Clone(m.Numbers)
						for j := range m.Numbers {
							m.Numbers[j].Time = tick.Now
						}
						tick.Emitter.Metric(m)
					}
				}
			}
			last = tick.Now
			return nil
		},
	}, nil
}

// Logs go straight to the poll's emitter. Only gauges survive until the next read.
type snapshotEmitter struct {
	common.Emitter
	metrics []otlp.Metric
}

func (e *snapshotEmitter) Metric(m otlp.Metric) { e.metrics = append(e.metrics, m) }
