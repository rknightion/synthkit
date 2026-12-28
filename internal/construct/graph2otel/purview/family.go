// SPDX-License-Identifier: AGPL-3.0-only

// Package purview owns the graph2otel purview family.
package purview

import (
	"context"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Config gates the purview family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant purview family.
func (c Config) Build() (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	collectors := []common.Collector{
		{Name: "purview.dlp_policies", Transport: common.TransportGraph, Interval: time.Hour},
		{Name: "purview.ediscovery_cases", Transport: common.TransportGraph, Interval: time.Hour},
		{Name: "purview.ediscovery_case_health", Transport: common.TransportGraph, Interval: time.Hour},
		{Name: "purview.retention_labels", Transport: common.TransportGraph, Interval: time.Hour},
		{Name: "purview.sensitivity_labels", Transport: common.TransportGraph, Interval: time.Hour},
	}
	var next time.Time
	var inventory Inventory
	var gauges []otlp.Metric
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit: func(_ context.Context, tick *common.Tick) error {
			for _, c := range collectors {
				tick.Emitter.CollectorInterval(c)
			}
			if next.IsZero() {
				inventory = tenantInventory(tick.World, tick.Now.UTC())
				next = tick.Now
			}
			if !tick.Now.Before(next) {
				next = tick.Now.Add(time.Hour - tick.Now.Sub(next)%time.Hour)
				cache := &snapshotEmitter{Emitter: tick.Emitter, tick: tick}
				poll := *tick
				poll.Emitter = cache
				ProjectInventory(&poll, inventory)
				gauges = cache.gauges
				for _, c := range collectors {
					result := common.PollSuccess
					if inventory.empty(c.Name) {
						result = common.PollEmpty
					}
					tick.RecordCompletedPoll(common.CompletedPoll{Collector: c.Name, Finished: tick.Now, Result: result})
				}
			}
			// Observable gauges retain the last poll's values, including policy age.
			for _, m := range gauges {
				m.Numbers = slices.Clone(m.Numbers)
				for i := range m.Numbers {
					m.Numbers[i].Time = tick.Now
				}
				tick.RestoreGauge(m)
				tick.Emitter.Metric(m)
			}
			return nil
		},
	}, nil
}

type snapshotEmitter struct {
	common.Emitter
	tick   *common.Tick
	gauges []otlp.Metric
}

func (e *snapshotEmitter) Metric(m otlp.Metric) {
	e.tick.RememberGauge(m)
	e.gauges = append(e.gauges, m)
}

func (v Inventory) empty(name string) bool {
	switch name {
	case "purview.dlp_policies":
		return len(v.Policies) == 0
	case "purview.ediscovery_cases", "purview.ediscovery_case_health":
		return len(v.Cases) == 0
	case "purview.retention_labels":
		return len(v.RetentionLabels)+len(v.RetentionEventTypes) == 0
	default:
		return len(v.SensitivityLabels) == 0
	}
}
