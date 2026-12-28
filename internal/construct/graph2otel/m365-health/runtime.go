// SPDX-License-Identifier: AGPL-3.0-only

package m365health

import (
	"context"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	messageInterval   = time.Hour
	activityInterval  = 6 * time.Hour
	messageCollector  = "m365.servicemessages"
	activityCollector = "m365.collaboration_activity"
)

func buildFamily(enabled bool) common.Family {
	if !enabled {
		return common.Family{}
	}
	tenant := tenantPolls{serviceHealth: common.Collector{
		Name: "m365.servicehealth", Transport: common.TransportGraph, Interval: 15 * time.Minute,
	}}
	return common.Family{
		Collectors: []common.Collector{
			tenant.serviceHealth,
			{Name: messageCollector, Transport: common.TransportGraph, Interval: messageInterval},
			{Name: activityCollector, Transport: common.TransportGraph, Interval: activityInterval},
		},
		Signals: []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit:    tenant.emit,
	}
}

type tenantPolls struct {
	serviceHealth                         common.Collector
	health                                healthHistory
	lastHealth, lastMessage, lastActivity time.Time
	healthMetrics, activityMetrics        []otlp.Metric
	messageMetric                         otlp.Metric
}

func (p *tenantPolls) emit(ctx context.Context, tick *common.Tick) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The source facts are dated in wall time, even when a ticker supplies
	// a monotonic reading. Never repoll history or offer a future cache on
	// a backdated call to this instance.
	now, world := tick.Now.Round(0), tick.World
	if now.Before(p.lastHealth) || now.Before(p.lastMessage) || now.Before(p.lastActivity) {
		return nil
	}
	log := func(r otlp.LogRecord) { tick.Emitter.Log(common.TransportGraph, r) }

	// These are modeled operation durations, not polling intervals. A healthy
	// expanded health response still contains one row per service, without logs.
	const snapshotDuration = time.Second
	if due(p.lastHealth, now, p.serviceHealth.Interval) {
		tick.Source(p.serviceHealth.Name)
		p.healthMetrics = p.health.poll(world.Seed, now, log, log)
		p.lastHealth = now
		recordSnapshotPoll(tick, p.serviceHealth.Name, snapshotDuration, len(services))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if due(p.lastMessage, now, messageInterval) {
		tick.Source(messageCollector)
		records, metric := messageSnapshot(world.Seed, now)
		for _, r := range records {
			log(r)
		}
		p.lastMessage, p.messageMetric = now, metric
		recordSnapshotPoll(tick, messageCollector, snapshotDuration, len(records))
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if due(p.lastActivity, now, activityInterval) {
		tick.Source(activityCollector)
		var metrics []otlp.Metric
		var rows int
		workloads := [...]string{"teams", "sharepoint", "onedrive"}
		for _, workload := range workloads {
			report := newActivityReport(workload, now)
			for _, user := range world.Users {
				if err := ctx.Err(); err != nil {
					return err
				}
				log(report.addUser(world.Seed, user.ID, user.UPN))
				rows++
			}
			metrics = append(metrics, report.metrics(now)...)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		p.lastActivity, p.activityMetrics = now, metrics
		// One collector makes three sequential requests, each redirecting to
		// a small CSV. Allow two seconds per report in the model.
		const reportDuration = 2 * time.Second
		recordSnapshotPoll(tick, activityCollector, time.Duration(len(workloads))*reportDuration, rows)
	}

	// Preserve the service-health registration gauge even without collector self-observability.
	tick.Emitter.CollectorInterval(p.serviceHealth)

	// Each export observes the latest snapshot values, whether fresh or
	// cached. Only the gauge points get the export time; logs keep source time.
	tick.FreshSource(p.serviceHealth.Name)
	for _, m := range p.healthMetrics {
		emitSnapshot(tick, m)
	}
	tick.FreshSource(messageCollector)
	emitSnapshot(tick, p.messageMetric)
	tick.FreshSource(activityCollector)
	for _, m := range p.activityMetrics {
		emitSnapshot(tick, m)
	}
	return nil
}

func recordSnapshotPoll(tick *common.Tick, collector string, duration time.Duration, sourceRows int) {
	result := common.PollEmpty
	if sourceRows > 0 {
		result = common.PollSuccess
	}
	tick.Rows(sourceRows)
	tick.RecordCompletedPoll(common.CompletedPoll{
		Collector: collector, Finished: tick.Now, Duration: duration, Result: result,
	})
}

func due(last, now time.Time, interval time.Duration) bool {
	return last.IsZero() || now.Sub(last) >= interval
}

func emitSnapshot(tick *common.Tick, m otlp.Metric) {
	m.Numbers = slices.Clone(m.Numbers)
	for i := range m.Numbers {
		m.Numbers[i].Time = tick.Now
	}
	tick.Emitter.Metric(m)
}
