// SPDX-License-Identifier: AGPL-3.0-only

package selfobsexporter

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// CollectorSource identifies a bound logical collector, not a family or event name.
type CollectorSource struct {
	TenantID  string
	Collector string
	Transport common.Transport
}

// TrafficClass is the source scheduler's attribution for an actual collector run.
type TrafficClass string

const (
	SteadyState       TrafficClass = "steady_state"
	ColdStartBackfill TrafficClass = "cold_start_backfill"
	ManualReplay      TrafficClass = "manual_replay"
)

// Attribution is the bounded key of a collector run's provider handoff.
type Attribution struct {
	CollectorSource
	TrafficClass TrafficClass
}

func (c CollectorSource) valid() bool {
	return c.TenantID != "" && c.Collector != "" && c.Transport.Valid()
}

func (c CollectorSource) attrs() map[string]any {
	return map[string]any{"tenant_id": c.TenantID, "io.m7kni.exporter.collector.name": c.Collector, "ingest_transport": string(c.Transport)}
}

func (a Attribution) valid() bool {
	return a.CollectorSource.valid() && (a.TrafficClass == SteadyState || a.TrafficClass == ColdStartBackfill || a.TrafficClass == ManualReplay)
}

// Projection accumulates tenant-attributed observations for one process lifetime.
// The caller serialises observations and reports, and supplies each observation once.
type Projection struct {
	start    time.Time
	counters map[counterKey]uint64
	ordered  []counterKey
	lag      map[CollectorSource]lagSeries
}

// NewProjection starts the projection at the nonzero simulated process start time.
func NewProjection(start time.Time) *Projection {
	return &Projection{start: start, counters: make(map[counterKey]uint64), lag: make(map[CollectorSource]lagSeries)}
}

const emittedPoints = "graph2otel.ingest.emitted_points"
const overHorizon = "graph2otel.event.over_horizon"

type counterKey struct {
	name      string
	collector CollectorSource
	traffic   TrafficClass
	dimension string
}

// ObserveHandoff counts actual points in one collector-bound handoff, after
// policy and stamping. It counts neither the values in points nor downstream
// sends, and must not be fed periodic re-exports of SDK cumulative state.
func (p *Projection) ObserveHandoff(a Attribution, metrics []otlp.Metric, logs []otlp.LogRecord) error {
	if !a.valid() || p.start.IsZero() {
		return fmt.Errorf("graph2otel handoff: missing process start or collector attribution")
	}
	var n uint64
	checkTenant := func(attrs map[string]any) error {
		if attrs["tenant_id"] != a.TenantID {
			return fmt.Errorf("graph2otel handoff: point does not belong to collector tenant")
		}
		return nil
	}
	for _, m := range metrics {
		if err := forMetricPoints(m, func(attrs map[string]any) error {
			n++
			return checkTenant(attrs)
		}); err != nil {
			return err
		}
	}
	var admitted uint64
	for _, log := range logs {
		if err := checkTenant(log.Attrs); err != nil {
			return err
		}
		if !common.OverEventHorizon(log.Time, log.ObservedTime) {
			admitted++
		}
	}
	add := make(map[counterKey]uint64, 2)
	if n != 0 {
		add[counterKey{emittedPoints, a.CollectorSource, a.TrafficClass, "metric"}] = n
	}
	if admitted != 0 {
		add[counterKey{emittedPoints, a.CollectorSource, a.TrafficClass, "log"}] = admitted
	}
	return p.addCounters(add)
}

func (p *Projection) addCounters(add map[counterKey]uint64) error {
	for key, n := range add {
		if math.MaxUint64-p.counters[key] < n {
			return fmt.Errorf("graph2otel self-observability: %q counter overflow", key.name)
		}
	}
	for key, n := range add {
		p.counters[key] += n
	}
	return nil
}

// TenantMetrics reports cumulative points with explicit tenant attribution.
// The publisher must preserve that attribution rather than stamping the owner.
func (p *Projection) TenantMetrics(at time.Time) []otlp.Metric {
	var out []otlp.Metric
	if len(p.lag) != 0 {
		out = append(out, p.lagMetric(at))
	}
	// Cumulative counters only gain keys. Keep their report order until
	// an observation introduces a new outcome, phase or collector.
	if len(p.ordered) != len(p.counters) {
		p.ordered = slices.AppendSeq(p.ordered[:0], maps.Keys(p.counters))
		slices.SortFunc(p.ordered, func(a, b counterKey) int {
			return cmp.Or(cmp.Compare(a.name, b.name), compareSource(a.collector, b.collector), cmp.Compare(a.traffic, b.traffic), cmp.Compare(a.dimension, b.dimension))
		})
	}
	for _, key := range p.ordered {
		if len(out) == 0 || out[len(out)-1].Name != key.name {
			out = append(out, counterMetric(key.name))
		}
		m := &out[len(out)-1]
		m.Numbers = append(m.Numbers, otlp.NumberPoint{Attrs: key.attrs(), Start: p.start, Time: at, Value: float64(p.counters[key])})
	}
	return out
}

func (k counterKey) attrs() map[string]any {
	attrs := k.collector.attrs()
	if k.traffic != "" {
		attrs["traffic_class"] = string(k.traffic)
	}
	switch k.name {
	case emittedPoints:
		attrs["signal"] = k.dimension
	case recordOutcomes:
		attrs["outcome"] = k.dimension
	case collectionOutcomes:
		attrs["result"] = k.dimension
	}
	return attrs
}

func counterMetric(name string) otlp.Metric {
	m := otlp.Metric{Name: name, Kind: otlp.MetricSum, Monotonic: true, Temporality: otlp.TemporalityCumulative}
	// Pinned graph2otel internal/telemetry/capacity.go and internal/collector/selfobs.go.
	switch name {
	case overHorizon:
		m.Unit, m.Description = "{record}", "Log records dropped because their event time was older than the fixed 165h emit horizon; some may still have been accepted."
	case emittedPoints:
		m.Unit, m.Description = "{point}", "Exact metric and log points emitted after cardinality limiting and handed to the OpenTelemetry SDK."
	case sourceRecords:
		m.Unit, m.Description = "{record}", "Count of logical source records fetched by completed collector runs, classified by traffic phase."
	case recordOutcomes:
		m.Unit, m.Description = "{record}", "Count of source records by processing outcome."
	case collectionOutcomes:
		m.Unit, m.Description = "{run}", "Count of collector runs by reconciled record outcome."
	}
	return m
}

func compareSource(a, b CollectorSource) int {
	return cmp.Or(cmp.Compare(a.TenantID, b.TenantID), cmp.Compare(a.Collector, b.Collector), cmp.Compare(a.Transport, b.Transport))
}
