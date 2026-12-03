// SPDX-License-Identifier: AGPL-3.0-only

package teamsphone

import (
	"context"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// BuildWithInventory projects the tenant world and its one resolved voice
// inventory. The caller supplies the same inventory to the other voice families.
func (c Config) BuildWithInventory(world *common.World, voice *voicefacts.Inventory) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	inv, err := projectInventory(world, voice)
	if err != nil {
		return common.Family{}, err
	}
	collectors := []common.Collector{
		{Name: numbersCollector, Transport: common.TransportGraph, Interval: pollInterval},
		{Name: usersCollector, Transport: common.TransportGraph, Interval: pollInterval},
		{Name: devicesCollector, Transport: common.TransportGraph, Interval: pollInterval},
	}
	var polls poller
	var standing [2][]otlp.Metric
	var lastObservation time.Time
	return common.Family{
		RuntimeObservable: true,
		Collectors:        collectors,
		Signals:           []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit: func(_ context.Context, tick *common.Tick) error {
			for _, collector := range collectors {
				tick.Emitter.CollectorInterval(collector)
			}
			poll, due := polls.collect(tick.Now, inv)
			if due {
				standing = [2][]otlp.Metric{poll.numbers.metrics, poll.users.metrics}
				emitTwins(tick.Emitter, poll.numbers.logs)
				emitTwins(tick.Emitter, poll.users.logs)
				emitTwins(tick.Emitter, poll.devices)
				for _, completion := range poll.completed {
					tick.RecordCompletedPoll(completion)
				}
			}
			// Pinned GaugeSnapshot exposes the latest collector values to the
			// independent OTLP reader. Runner owns the effective exporter
			// cadence; reject only duplicate or older wall-clock point times.
			if !tick.Now.After(lastObservation) {
				return nil
			}
			lastObservation = tick.Now.Round(0)
			for _, snapshot := range standing {
				for _, metric := range snapshot {
					if len(metric.Numbers) == 0 {
						continue
					}
					metric.Numbers = slices.Clone(metric.Numbers)
					for i := range metric.Numbers {
						metric.Numbers[i].Time = tick.Now
					}
					tick.Emitter.Metric(metric)
				}
			}
			return nil
		},
	}, nil
}

func emitTwins(emitter common.Emitter, twins []twin) {
	for _, row := range twins {
		emitter.Log(common.TransportGraph, otlp.LogRecord{
			EventName: row.name, Body: row.body, Severity: otlp.SeverityInfo, Attrs: row.attrs,
		})
	}
}
