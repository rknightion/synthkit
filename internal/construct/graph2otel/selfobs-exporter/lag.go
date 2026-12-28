// SPDX-License-Identifier: AGPL-3.0-only

package selfobsexporter

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Pinned graph2otel internal/telemetry/eventlag.go.
var eventLagBounds = [...]float64{1, 5, 15, 30, 60, 300, 900, 3600, 21600, 86400}

type lagSeries struct {
	buckets       [len(eventLagBounds) + 1]uint64
	count         uint64
	sum, min, max float64
}

// ObserveLogOffer records elapsed time from source event to collector handoff
// attempt, before horizon or attribute policy. Undated events are not samples.
func (p *Projection) ObserveLogOffer(source CollectorSource, at time.Time, log otlp.LogRecord) error {
	if !source.valid() || p.start.IsZero() || at.Before(p.start) || log.EventName == "" || log.EventName == "graph2otel.startup" {
		return fmt.Errorf("graph2otel event lag: missing collector attribution, event or offer time")
	}
	if log.Time.IsZero() {
		return nil
	}
	if stamped, ok := log.Attrs["ingest_transport"].(string); ok && stamped != "" {
		source.Transport = common.Transport(stamped)
		if !source.Transport.Valid() {
			return fmt.Errorf("graph2otel event lag: unsupported event transport %q", stamped)
		}
	}
	age := max(0, at.Sub(log.Time).Seconds())
	h := p.lag[source]
	if h.count == math.MaxUint64 {
		return fmt.Errorf("graph2otel event lag: histogram count overflow")
	}
	if h.count == 0 {
		h.min, h.max = age, age
	} else {
		h.min, h.max = min(h.min, age), max(h.max, age)
	}
	h.buckets[sort.SearchFloat64s(eventLagBounds[:], age)]++
	h.count++
	h.sum += age
	p.lag[source] = h
	if common.OverEventHorizon(log.Time, at) {
		return p.addCounters(map[counterKey]uint64{{name: overHorizon, collector: source}: 1})
	}
	return nil
}

func (p *Projection) lagMetric(at time.Time) otlp.Metric {
	m := otlp.Metric{
		Name: "graph2otel.event.lag", Unit: "s", Kind: otlp.MetricHistogram, Temporality: otlp.TemporalityCumulative,
		Description: "Age of a source event when graph2otel handed its log record to the telemetry emitter.",
	}
	for _, source := range slices.SortedFunc(maps.Keys(p.lag), compareSource) {
		h := p.lag[source]
		m.Histograms = append(m.Histograms, otlp.HistogramPoint{
			Attrs: source.attrs(), Start: p.start, Time: at, Count: h.count, Sum: h.sum,
			Bounds: slices.Clone(eventLagBounds[:]), BucketCounts: slices.Clone(h.buckets[:]),
			Min: h.min, Max: h.max, HasMinMax: true,
		})
	}
	return m
}
