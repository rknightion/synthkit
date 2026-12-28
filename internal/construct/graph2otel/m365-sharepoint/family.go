// SPDX-License-Identifier: AGPL-3.0-only

// Package m365sharepoint owns the graph2otel m365-sharepoint family.
package m365sharepoint

import (
	"context"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Config gates the m365-sharepoint family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant m365-sharepoint family.
func (c Config) Build() (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	collectors := []common.Collector{
		{Name: "m365.sharepoint_settings", Transport: common.TransportGraph, Interval: time.Hour},
		{Name: "m365.storage", Transport: common.TransportGraph, Interval: 6 * time.Hour},
	}
	var settings, storage snapshot
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit: func(ctx context.Context, tick *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			settings.export(tick, collectors[0], func(e common.Emitter) common.PollResult {
				tick.Rows(1)
				ProjectSettings(tick.Now, e, policy())
				return common.PollSuccess
			})
			storage.export(tick, collectors[1], func(e common.Emitter) common.PollResult {
				report := usage(tick.World, tick.Now)
				tick.Rows(len(report.SharePoint) + len(report.OneDrive))
				// Each nonempty tenant report supplies one latest All row
				// in addition to the per-drive rows (storage.go).
				if report.SharePointUsed != nil {
					tick.Rows(1)
				}
				if report.OneDriveUsed != nil {
					tick.Rows(1)
				}
				ProjectStorage(tick.Now, e, report)
				if len(report.SharePoint)+len(report.OneDrive) == 0 {
					return common.PollEmpty
				}
				return common.PollSuccess
			})
			return nil
		},
	}, nil
}

type snapshot struct {
	next   time.Time
	gauges []otlp.Metric
}

// Keep only the observable gauges between polls. Forward log twins immediately.
type pollEmitter struct {
	common.Emitter
	*snapshot
}

func (e pollEmitter) Metric(m otlp.Metric) {
	e.gauges = append(e.gauges, m)
}

func (s *snapshot) export(t *common.Tick, c common.Collector, poll func(common.Emitter) common.PollResult) {
	t.Emitter.CollectorInterval(c)
	if s.next.IsZero() || !t.Now.Before(s.next) {
		s.gauges = nil
		t.Source(c.Name)
		result := poll(pollEmitter{t.Emitter, s})
		t.RecordCompletedPoll(common.CompletedPoll{Collector: c.Name, Finished: t.Now, Result: result})
		// Coalesce missed polls while keeping the first poll's cadence.
		if s.next.IsZero() {
			s.next = t.Now
		}
		s.next = t.Now.Add(c.Interval - t.Now.Sub(s.next)%c.Interval)
	}
	// Settings and storage refresh independently. Only a fresh snapshot
	// contributes points to its collector's handoff.
	t.FreshSource(c.Name)
	for _, m := range s.gauges {
		m.Numbers = slices.Clone(m.Numbers)
		for i := range m.Numbers {
			m.Numbers[i].Time = t.Now
		}
		t.Emitter.Metric(m)
	}
}
