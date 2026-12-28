// SPDX-License-Identifier: AGPL-3.0-only

package graph2otel

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/semconv"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const scopeName = "github.com/rknightion/graph2otel"

// discardEmitter lets a muted family advance source state without staging any
// output. It also discards scheduled logs via the ordinary Log fallback.
type discardEmitter struct{}

func (discardEmitter) Log(common.Transport, otlp.LogRecord) {}
func (discardEmitter) StartupLog(otlp.LogRecord)            {}
func (discardEmitter) Metric(otlp.Metric)                   {}
func (discardEmitter) ProcessMetric(otlp.Metric)            {}
func (discardEmitter) CollectorInterval(common.Collector)   {}
func (discardEmitter) SeriesTotal()                         {}

// emitter builds this tick's native OTLP batch. Families supply only sourced
// event names, instrument descriptors, and attributes, not resource identity.
type emitter struct {
	tenantID        string
	now             time.Time
	logs            map[string][]otlp.LogRecord
	metrics         map[string]otlp.Metric
	intervals       map[string]time.Duration
	wantSeriesTotal bool
	observer        *common.ExportObserver
	polls           *common.PollBatch
	startupOffered  *bool
	stagedStartup   bool
	scheduleKey     string
	marked          bool
	err             error
}

func newEmitter(tenantID string, now time.Time, startupOffered *bool) *emitter {
	return &emitter{tenantID: tenantID, now: now, startupOffered: startupOffered, logs: make(map[string][]otlp.LogRecord), metrics: make(map[string]otlp.Metric)}
}

// Log buffers one typed event. Source Time is not rewritten; ObservedTime is the
// collection tick. A zero source timestamp stays absent for inventory that never
// reported an event time. The supplied transport and tenant identity win over attrs.
func (e *emitter) Log(transport common.Transport, record otlp.LogRecord) {
	e.collectorLog(transport, record)
}

func (e *emitter) collectorLog(transport common.Transport, record otlp.LogRecord) bool {
	if !transport.Valid() || record.EventName == "graph2otel.startup" {
		e.err = errors.Join(e.err, fmt.Errorf("graph2otel: invalid collector transport %q for %q", transport, record.EventName))
		return false
	}
	return e.log(transport, record)
}

// ScheduledLog stages the witness with the ordinary log shape and marks only
// the enclosing write. An invalid record prevents the entire write as usual.
func (e *emitter) ScheduledLog(key string, transport common.Transport, record otlp.LogRecord) {
	if key == "" || key != e.scheduleKey || e.marked {
		e.err = errors.Join(e.err, errors.New("graph2otel: invalid native log schedule mark"))
		return
	}
	e.marked = e.collectorLog(transport, record)
}

// StartupLog carries the only tenant-stamped log which does not come from a collector.
func (e *emitter) StartupLog(record otlp.LogRecord) {
	if record.EventName != "graph2otel.startup" {
		e.err = errors.Join(e.err, fmt.Errorf("graph2otel: %q is not the startup event", record.EventName))
		return
	}
	if !*e.startupOffered && !e.stagedStartup {
		e.stagedStartup = e.log("", record)
	}
}

func (e *emitter) log(transport common.Transport, record otlp.LogRecord) bool {
	if record.EventName == "" || record.Time.After(e.now) {
		e.err = errors.Join(e.err, fmt.Errorf("graph2otel: invalid event %q or event time %v at collection %v", record.EventName, record.Time, e.now))
		return false
	}
	record.Attrs = e.stamp(record.Attrs, true)
	if transport != "" {
		record.Attrs["ingest_transport"] = string(transport)
	} else {
		delete(record.Attrs, "ingest_transport")
	}
	record.ObservedTime = e.now
	if h := e.polls.Offered(); h != nil {
		// The observer measures lag even for events that cannot be sent.
		h.Logs = append(h.Logs, record)
	}
	if common.OverEventHorizon(record.Time, e.now) {
		return false
	}
	domain := eventDomain(record.EventName)
	e.logs[domain] = append(e.logs[domain], record)
	return true
}

// eventDomain matches the explicit first-segment routing in graph2otel's
// internal/telemetry/eventdomain.go at a9f64b76.
func eventDomain(name string) string {
	domain, _, ok := strings.Cut(name, ".")
	if ok {
		switch domain {
		case "defender", "entra", "graph2otel", "intune", "m365", "mdca", "purview", "teams":
			return domain
		}
	}
	return "other"
}

// Metric buffers a tenant-scoped native OTLP instrument. The series owner
// supplies cumulative values and stable start times, not interval increments.
func (e *emitter) Metric(metric otlp.Metric) { e.metric(metric, true) }

// ProcessMetric buffers a sourced process-scoped instrument with no tenant ID.
func (e *emitter) ProcessMetric(metric otlp.Metric) { e.metric(metric, false) }

func (e *emitter) metric(m otlp.Metric, tenant bool) {
	if m.Temporality != otlp.TemporalityCumulative {
		e.err = errors.Join(e.err, fmt.Errorf("graph2otel: %q must use cumulative temporality", m.Name))
		return
	}
	dst, exists := e.metrics[m.Name]
	if !exists {
		dst = otlp.Metric{Name: m.Name, Unit: m.Unit, Description: m.Description, Kind: m.Kind, Monotonic: m.Monotonic, Temporality: m.Temporality}
	} else if dst.Unit != m.Unit || dst.Description != m.Description || dst.Kind != m.Kind || dst.Monotonic != m.Monotonic {
		e.err = errors.Join(e.err, fmt.Errorf("graph2otel: conflicting descriptors for instrument %q", m.Name))
		return
	}
	n, b, x := len(dst.Numbers), len(dst.Histograms), len(dst.ExpHistograms)
	switch m.Kind {
	case otlp.MetricGauge, otlp.MetricSum:
		for _, p := range m.Numbers {
			p.Attrs = e.stamp(p.Attrs, tenant)
			dst.Numbers = append(dst.Numbers, p)
		}
	case otlp.MetricHistogram:
		for _, p := range m.Histograms {
			p.Attrs = e.stamp(p.Attrs, tenant)
			p.Bounds, p.BucketCounts = slices.Clone(p.Bounds), slices.Clone(p.BucketCounts)
			dst.Histograms = append(dst.Histograms, p)
		}
	case otlp.MetricExponentialHistogram:
		for _, p := range m.ExpHistograms {
			p.Attrs = e.stamp(p.Attrs, tenant)
			p.Positive.BucketCounts = slices.Clone(p.Positive.BucketCounts)
			p.Negative.BucketCounts = slices.Clone(p.Negative.BucketCounts)
			dst.ExpHistograms = append(dst.ExpHistograms, p)
		}
	default:
		e.err = errors.Join(e.err, fmt.Errorf("graph2otel: unsupported metric kind %v for %q", m.Kind, m.Name))
		return
	}
	if h := e.polls.Offered(); h != nil {
		added := dst
		added.Numbers, added.Histograms, added.ExpHistograms = dst.Numbers[n:], dst.Histograms[b:], dst.ExpHistograms[x:]
		h.Metrics = append(h.Metrics, added)
	}
	e.metrics[m.Name] = dst
}

func (e *emitter) stamp(attrs map[string]any, tenant bool) map[string]any {
	out := make(map[string]any, len(attrs)+1)
	maps.Copy(out, attrs)
	if tenant {
		out["tenant_id"] = e.tenantID
	} else {
		delete(out, "tenant_id")
	}
	return out
}

// CollectorInterval adds the sourced configuration gauge, deduped by logical
// collector name even when several enabled families share it.
func (e *emitter) CollectorInterval(c common.Collector) {
	if e.intervals == nil {
		e.intervals = make(map[string]time.Duration)
	}
	e.intervals[c.Name] = c.Interval
}

func (e *emitter) emitIntervals() {
	if len(e.intervals) == 0 {
		return
	}
	points := make([]otlp.NumberPoint, 0, len(e.intervals))
	for _, name := range slices.Sorted(maps.Keys(e.intervals)) {
		points = append(points, otlp.NumberPoint{Time: e.now, Value: e.intervals[name].Seconds(), Attrs: map[string]any{"io.m7kni.exporter.collector.name": name}})
	}
	// Pinned graph2otel internal/collector/expectedinterval.go.
	e.Metric(otlp.Metric{
		Name: "graph2otel.collector.expected_interval", Unit: "s", Kind: otlp.MetricGauge,
		Description: "Effective poll interval, in seconds, the scheduler uses for each registered collector — the value actually applied after a non-positive override fell back to the collector's own default, never the raw config value.",
		Numbers:     points,
	})
}

// SeriesTotal enables the process-scoped count of distinct series seen in this
// modelled export interval. Report after all projectors, not per emitter call.
func (e *emitter) SeriesTotal() { e.wantSeriesTotal = true }

// Most instruments repeat one set of string keys across all number points.
// With a fixed key order, length-prefixed string values identify precisely the
// same series as JSON. Fall back for the entire instrument on any exception,
// including invalid UTF-8 which JSON normalises.
func stringSeriesCount(points []otlp.NumberPoint) (int, bool) {
	if len(points) == 0 || points[0].Attrs == nil {
		return 0, false
	}
	keys := slices.Sorted(maps.Keys(points[0].Attrs))
	for _, key := range keys {
		if !utf8.ValidString(key) {
			return 0, false
		}
	}
	seen := make(map[string]struct{}, len(points))
	var buf []byte
	for _, p := range points {
		if p.Attrs == nil || len(p.Attrs) != len(keys) {
			return 0, false
		}
		buf = buf[:0]
		for _, key := range keys {
			value, ok := p.Attrs[key].(string)
			if !ok || !utf8.ValidString(value) {
				return 0, false
			}
			buf = binary.AppendUvarint(buf, uint64(len(value)))
			buf = append(buf, value...)
		}
		seen[string(buf)] = struct{}{}
	}
	return len(seen), true
}

func (e *emitter) emitSeriesTotal() {
	if !e.wantSeriesTotal {
		return
	}
	total := 0
	for name, m := range e.metrics {
		if strings.HasPrefix(name, "graph2otel.series.") {
			continue
		}
		if len(m.Histograms) == 0 && len(m.ExpHistograms) == 0 {
			if n, ok := stringSeriesCount(m.Numbers); ok {
				total += n
				continue
			}
		}
		seen := make(map[string]bool)
		add := func(attrs map[string]any) {
			key, err := json.Marshal(attrs)
			if err != nil {
				e.err = errors.Join(e.err, fmt.Errorf("graph2otel: invalid series attributes for %q: %w", name, err))
				return
			}
			seen[string(key)] = true
		}
		for _, p := range m.Numbers {
			add(p.Attrs)
		}
		for _, p := range m.Histograms {
			add(p.Attrs)
		}
		for _, p := range m.ExpHistograms {
			add(p.Attrs)
		}
		total += len(seen)
	}
	// Pinned graph2otel internal/telemetry/limit.go; count active series,
	// not sends, acknowledgements or the configured limit.
	e.ProcessMetric(otlp.Metric{
		Name: "graph2otel.series.total", Unit: "{series}", Kind: otlp.MetricGauge,
		Description: "Total distinct active time series across every metric during the last export interval, against cardinality.global_limit.",
		Numbers:     []otlp.NumberPoint{{Time: e.now, Value: float64(total)}},
	})
}

// flush submits one resource per log domain and a single metrics resource.
// Resource identity stays independent of the calling blueprint.
func (e *emitter) flush(ctx context.Context, w *core.World) error {
	e.emitIntervals()
	if e.observer != nil {
		report, err := e.observer.Series(e.now, slices.Collect(maps.Values(e.metrics)))
		if err != nil {
			return err
		}
		for _, m := range report {
			e.ProcessMetric(m)
		}
	} else {
		e.emitSeriesTotal()
	}
	if e.err != nil {
		return e.err
	}
	var logErr, metricErr error
	if w.OTLPLogs != nil && len(e.logs) != 0 {
		resources := make([]otlp.LogResource, 0, len(e.logs))
		for _, domain := range slices.Sorted(maps.Keys(e.logs)) {
			resources = append(resources, otlp.LogResource{
				Attrs:   map[string]any{semconv.AttrServiceName: "graph2otel", "graph2otel.event_domain": domain},
				Scope:   otlp.Scope{Name: scopeName},
				Records: e.logs[domain],
			})
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.stagedStartup {
			// One offer to the log writer, not one acknowledged delivery.
			*e.startupOffered = true
		}
		if writer, ok := w.OTLPLogs.(core.ScheduledOTLPLogWriter); ok && e.marked {
			logErr = writer.WriteScheduled(ctx, resources, e.scheduleKey)
		} else {
			logErr = w.OTLPLogs.Write(ctx, resources)
		}
		if logErr == nil && e.observer != nil {
			e.observer.Delivered("logs")
		}
	}
	if w.OTLPMetrics != nil && len(e.metrics) != 0 {
		metrics := make([]otlp.Metric, 0, len(e.metrics))
		for _, name := range slices.Sorted(maps.Keys(e.metrics)) {
			metrics = append(metrics, e.metrics[name])
		}
		if err := ctx.Err(); err != nil {
			return errors.Join(logErr, err)
		}
		metricErr = w.OTLPMetrics.Write(ctx, []otlp.MetricResource{{
			Attrs: map[string]any{semconv.AttrServiceName: "graph2otel"}, Scope: otlp.Scope{Name: scopeName}, Metrics: metrics,
		}})
		if metricErr == nil && e.observer != nil {
			e.observer.Delivered("metrics")
		}
	}
	return errors.Join(logErr, metricErr)
}
