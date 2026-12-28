// SPDX-License-Identifier: AGPL-3.0-only

package m365teams

import (
	"maps"
	"slices"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	censusCollector = "m365.teams"
	usageCollector  = "m365.teams_usage"
	censusCadence   = time.Hour
	usageCadence    = 6 * time.Hour
)

type snapshots struct {
	estate                      *model
	censusDue, usageDue         time.Time
	refresh                     time.Time
	report                      usage
	censusMetrics, usageMetrics []otlp.Metric
}

func newSnapshots(world *common.World) *snapshots {
	users := make([]tenantUser, len(world.Users))
	for i, user := range world.Users {
		users[i] = tenantUser{id: user.ID, upn: user.UPN, site: user.SiteID}
	}
	return &snapshots{estate: newModel(world.TenantID, world.Domain, users)}
}

func (s *snapshots) emit(tick *common.Tick) {
	now := tick.Now
	var log func(otlp.LogRecord)
	if tick.AreaMode != common.AreaMuted {
		log = func(record otlp.LogRecord) { tick.Emitter.Log(common.TransportGraph, record) }
	}
	censusDue := due(now, &s.censusDue, censusCadence)
	// Resume re-observes current inventory, without claiming a scheduled poll.
	if censusDue || tick.AreaMode == common.AreaResumed {
		tick.Source(censusCollector)
		s.censusMetrics = nil
		projectCensus(now, &s.estate.inventory, projection{log: log, metric: func(metric otlp.Metric) {
			s.censusMetrics = append(s.censusMetrics, metric)
		}})
		if censusDue {
			// The pinned teams collector records one row per team, installed
			// app and channel. Each team has three subresource reads.
			teams := s.estate.inventory.teams
			rows := len(teams)
			for _, team := range teams {
				rows += len(team.apps) + len(team.channels)
			}
			if h := tick.Polls.Offered(); h != nil {
				h.ExtraGraphGETs = 3 * len(teams)
			}
			recordSnapshot(tick, censusCollector, rows)
		}
	}
	s.observeUsage(tick, log)
	if tick.AreaMode != common.AreaMuted {
		tick.FreshSource(censusCollector)
		emitGauges(tick, s.censusMetrics)
		tick.FreshSource(usageCollector)
		emitGauges(tick, s.usageMetrics)
	}
}

func (s *snapshots) observeUsage(tick *common.Tick, log func(otlp.LogRecord)) {
	scheduled := due(tick.Now, &s.usageDue, usageCadence)
	resumed := tick.AreaMode == common.AreaResumed
	if !scheduled && !resumed {
		return
	}
	// The report publishes daily, two UTC calendar days behind collection
	// in this model. The report's activity days use a separate clock.
	utc := tick.Now.UTC()
	refresh := time.Date(utc.Year(), utc.Month(), utc.Day()-2, 0, 0, 0, 0, time.UTC)
	fresh := refresh.After(s.refresh)
	if !scheduled && !fresh {
		return
	}
	tick.Source(usageCollector)
	if fresh {
		// Track materialisation, even when muted or when the image has no logs.
		s.refresh = refresh
		s.report = s.estate.makeUsage(refresh)
	}
	if resumed && !fresh {
		// A genuine scheduled poll still updates gauges and completion, but
		// a resume never replays usage rows for an already observed source date.
		log = nil
	}
	s.usageMetrics = nil
	projectUsage(tick.Now, &s.report, projection{log: log, metric: func(metric otlp.Metric) {
		s.usageMetrics = append(s.usageMetrics, metric)
	}})
	if scheduled {
		// D30 calendar rows are processed even when all mapped counts are zero.
		recordSnapshot(tick, usageCollector, len(s.report.devices)+len(s.report.teams)+len(s.report.trend))
	}
}

func due(now time.Time, next *time.Time, interval time.Duration) bool {
	if next.IsZero() {
		*next = now.Add(interval)
		return true
	}
	if now.Before(*next) {
		return false
	}
	// Coalesce skipped polls without moving the first poll's cadence grid.
	*next = now.Add(interval - now.Sub(*next)%interval)
	return true
}

func recordSnapshot(tick *common.Tick, collector string, rows int) {
	result := common.PollSuccess
	if rows == 0 {
		result = common.PollEmpty
	}
	// These modelled runs are instantaneous. A report date is not a cursor.
	tick.Rows(rows)
	tick.RecordCompletedPoll(common.CompletedPoll{Collector: collector, Finished: tick.Now, Result: result})
}

func emitGauges(tick *common.Tick, metrics []otlp.Metric) {
	for _, metric := range metrics {
		metric.Numbers = slices.Clone(metric.Numbers)
		for i := range metric.Numbers {
			p := &metric.Numbers[i]
			p.Time = tick.Now
			p.Attrs = maps.Clone(p.Attrs)
		}
		tick.Emitter.Metric(metric)
	}
}
