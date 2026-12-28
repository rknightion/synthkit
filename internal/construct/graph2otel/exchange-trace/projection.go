// SPDX-License-Identifier: AGPL-3.0-only

package exchangetrace

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// NewProjection prepares one tenant's offline projection of explicitly supplied
// episodes. Without a source, it registers
// nothing. The poll window restricts observations; it does not schedule mail.
func NewProjection(source EpisodeSource) common.Family {
	if source == nil {
		return common.Family{}
	}
	m := model{totals: make(map[string]volume), source: source, seen: make(map[string]time.Time)}
	return common.Family{
		Collectors: []common.Collector{collector},
		Signals:    []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit:       m.emit,
	}
}

const traceEvent = "m365.message_trace"

var (
	collector = common.Collector{Name: traceEvent, Transport: common.TransportExchangeOnline, Interval: 10 * time.Minute}
	clock     = common.Clock{Interval: collector.Interval, PublicationLag: 15 * time.Minute}
)

type volume struct {
	messages float64
	bytes    float64
}

type model struct {
	lastWindow time.Time
	start      time.Time
	totals     map[string]volume
	source     EpisodeSource
	seen       map[string]time.Time
}

func (m *model) emit(ctx context.Context, tick *common.Tick) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tick.Emitter.CollectorInterval(collector)
	from, to := clock.EventWindow(tick.Now)
	fresh := make(map[string]bool)
	if to.After(m.lastWindow) {
		tick.Source(collector.Name)
		m.lastWindow = to
		if m.start.IsZero() {
			m.start = from
		}
		if !tick.Shape.Paused() {
			m.projectEpisodes(tick.World.TenantID, from, to, func(row traceRow) {
				tick.Rows(1)
				tick.Emitter.Log(collector.Transport, row.log())
				// The pinned emitVolume seeds both counters for each accepted
				// status, including a missing status or an unobserved size.
				if tick.Handoffs != nil {
					fresh[row.status] = true
				}
				x := m.totals[row.status]
				x.messages++
				if row.hasSize {
					x.bytes += row.size
				}
				m.totals[row.status] = x
			})
		}
		// Message trace checkpoints the drained boundary even on an empty read.
		tick.CompleteSource(ctx, collector.Name, &to)
	}
	// Sample known cumulative series between source polls, without adding rows.
	tick.Source("")
	if len(m.totals) != 0 {
		statuses := slices.Sorted(maps.Keys(m.totals))
		m.emitCounter(tick, statuses, fresh, "m365.message_trace.messages", "{message}",
			"Messages ingested from the Exchange Online message trace, by delivery status. Per-message detail (sender, recipient, subject, message id) is on the m365.message_trace log twin, never here.",
			func(x volume) float64 { return x.messages })
		m.emitCounter(tick, statuses, fresh, "m365.message_trace.bytes", "By",
			"Total size of the messages ingested from the Exchange Online message trace, by delivery status.",
			func(x volume) float64 { return x.bytes })
	}
	return nil
}

func (m *model) emitCounter(tick *common.Tick, statuses []string, fresh map[string]bool, name, unit, description string, value func(volume) float64) {
	metric := otlp.Metric{
		Name: name, Unit: unit, Description: description, Kind: otlp.MetricSum,
		Monotonic: true, Temporality: otlp.TemporalityCumulative,
		Numbers: make([]otlp.NumberPoint, 0, len(m.totals)),
	}
	for _, status := range statuses {
		point := otlp.NumberPoint{Start: m.start, Time: tick.Now, Value: value(m.totals[status])}
		if status != "" {
			point.Attrs = map[string]any{"status": status}
		}
		metric.Numbers = append(metric.Numbers, point)
	}
	if len(fresh) == 0 {
		tick.Emitter.Metric(metric)
		return
	}
	// The tenant emitter appends points in order, retaining cached values
	// on the wire without attributing them to this poll.
	points := metric.Numbers
	for i, status := range statuses {
		if fresh[status] {
			tick.FreshSource(collector.Name)
		} else {
			tick.Source("")
		}
		metric.Numbers = points[i : i+1]
		tick.Emitter.Metric(metric)
	}
	tick.Source("")
}
