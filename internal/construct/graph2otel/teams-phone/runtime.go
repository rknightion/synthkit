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
			// The independent OTLP reader observes standing gauges on each
			// advancing exporter tick. A resume read also needs a fresh time.
			if !tick.Now.After(lastObservation) {
				return nil
			}
			lastObservation = tick.Now.Round(0)
			// Advance the regular clock independently of the resume edge. A
			// naturally due resume uses the same walk, and mute only discards
			// offers at the exporter boundary, not these source completions.
			if polls.advanceIfDue(tick.Now) || tick.AreaMode == common.AreaResumed {
				poll := collectInventory(tick.Now, inv)
				standing = [2][]otlp.Metric{poll.numbers.metrics, poll.users.metrics}
				tick.Source(numbersCollector)
				tick.Rows(len(inv.numbers))
				emitTwins(tick.Emitter, poll.numbers.logs)
				tick.Source(usersCollector)
				tick.Rows(len(inv.users))
				emitTwins(tick.Emitter, poll.users.logs)
				tick.Source(devicesCollector)
				tick.Rows(len(inv.devices))
				// CollectInventory walks the list, then reads each SIP device's health.
				if h := tick.Polls.Offered(); h != nil {
					h.ExtraGraphGETs = len(inv.devices)
				}
				emitTwins(tick.Emitter, poll.devices)
				for _, completion := range poll.completed {
					tick.RecordCompletedPoll(completion)
				}
			}
			for i, snapshot := range standing {
				tick.FreshSource(collectors[i].Name)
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
