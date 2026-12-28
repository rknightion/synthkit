// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"log"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/semconv"
	"github.com/rknightion/synthkit/internal/sink/loki"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"github.com/rknightion/synthkit/internal/sink/promrw"
	pyroscope "github.com/rknightion/synthkit/internal/sink/pyroscope"
)

// BlueprintLabel is the selector label key stamped on blueprint-scoped series/streams/
// spans. Stamped HERE and only here (ARCHITECTURE I17); constructs never stamp it.
const BlueprintLabel = "blueprint"

// seriesBudget is the per-blueprint data-point allowance for one fixed-minute window (I7). Each
// repeated high-DPM sample consumes the allowance again. The remote-write sink also applies
// SERIES_CAP to each batch after sharding.
type seriesBudget struct {
	mu   sync.Mutex
	cap  int // <=0 = unlimited
	used int
}

func newSeriesBudget(cap int) *seriesBudget { return &seriesBudget{cap: cap} }

// take reserves up to n series, returning how many are allowed this window.
func (b *seriesBudget) take(n int) int {
	if b == nil || b.cap <= 0 {
		return n
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	remain := b.cap - b.used
	if remain <= 0 {
		return 0
	}
	if n > remain {
		n = remain
	}
	b.used += n
	return n
}

func (b *seriesBudget) reset() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.used = 0
	b.mu.Unlock()
}

// stampedMetrics is the scoped metric writer: clones labels before stamping (Collect()
// output aliases live cumulative state — I17) and enforces the per-blueprint budget.
type stampedMetrics struct {
	sink              core.MetricWriter
	label             string // "" = substrate: never stamp
	bp                string // blueprint name, for log attribution
	budget            *seriesBudget
	inv               *constructInv
	producer          string
	allowListVersion  string
	allowListVariant  string
	recordSuppression func(MetricSuppression)
}

func (w *stampedMetrics) Write(ctx context.Context, batch []promrw.Series) error {
	// Record inventory from the UNSTAMPED source (before blueprint label is added) so the
	// blueprint label this writer adds is not counted as part of the construct's own labels.
	for _, s := range batch {
		w.inv.recordMetric(s.Name, sortedLabelPairs(s.Labels))
	}
	stamped := make([]promrw.Series, len(batch))
	for i, s := range batch {
		s.Producer = metricProducer(w.producer, s.Labels["job"])
		s.ProducerAllowListVersion = w.allowListVersion
		s.ProducerAllowListVariant = w.allowListVariant
		if w.label != "" {
			lbls := make(map[string]string, len(s.Labels)+1)
			maps.Copy(lbls, s.Labels)
			lbls[BlueprintLabel] = w.label
			s.Labels = lbls
		}
		// Exemplars pass through unstamped — never aliased; no blueprint label on exemplars.
		stamped[i] = s
	}
	batch = stamped
	if allowed := w.budget.take(len(batch)); allowed < len(batch) {
		log.Printf("runner: blueprint %q over series budget — dropping %d of %d series this window", w.bp, len(batch)-allowed, len(batch))
		batch = batch[:allowed]
	}
	if len(batch) == 0 {
		return nil
	}
	return w.sink.Write(ctx, batch)
}

// metricProducer uses the synthetic series' declared job, which is already
// public in the same dry-run inventory. This is not the live-capture privacy
// boundary: restricting these synthetic jobs to an unrelated reader vocabulary
// would erase valid configurable producer identities.
func metricProducer(transport, job string) string {
	transport = strings.TrimSpace(transport)
	job = strings.TrimSpace(job)
	if transport == "" || job == "" {
		return transport
	}
	return transport + "/" + job
}

// RecordMetricSuppression implements core.MetricSuppressionRecorder. The
// construct supplies only the direct allow-list decision; this composition-root
// writer adds the catalog-declared producer identity.
func (w *stampedMetrics) RecordMetricSuppression(name, allowListVersion, allowListVariant string) {
	if w.recordSuppression == nil {
		return
	}
	w.recordSuppression(MetricSuppression{
		Name: name, Producer: w.producer,
		AllowListVersion: allowListVersion, AllowListVariant: allowListVariant,
	})
}

// stampedLogs stamps the blueprint label onto STREAM labels for blueprint-scoped
// instances (cloned); substrate streams pass through untouched.
type stampedLogs struct {
	sink  core.LogWriter
	label string
	inv   *constructInv
}

func (w *stampedLogs) Write(ctx context.Context, streams []loki.Stream) error {
	// Record inventory from the UNSTAMPED source before blueprint label is added.
	for _, st := range streams {
		keys := slices.AppendSeq(make([]string, 0, len(st.Labels)), maps.Keys(st.Labels))
		w.inv.recordLog(st.Labels["source"], keys)
	}
	if w.label != "" {
		stamped := make([]loki.Stream, len(streams))
		for i, st := range streams {
			lbls := make(map[string]string, len(st.Labels)+1)
			maps.Copy(lbls, st.Labels)
			lbls[BlueprintLabel] = w.label
			stamped[i] = loki.Stream{Labels: lbls, Lines: st.Lines}
		}
		streams = stamped
	}
	return w.sink.Write(ctx, streams)
}

// stampedTraces stamps the blueprint label as a RESOURCE attribute (cloned).
type stampedTraces struct {
	sink  core.TraceWriter
	label string
	inv   *constructInv
}

func (w *stampedTraces) Write(ctx context.Context, resources []otlp.Resource) error {
	// Record inventory from the UNSTAMPED source before blueprint label is added.
	for _, res := range resources {
		svc, _ := res.Attrs[semconv.AttrServiceName].(string) // "" if absent/non-string — safe
		spanNames := make([]string, 0, len(res.Spans))
		// Deduplicate before taking the inventory lock; the snapshot sorts the keys.
		attrKeys := make([]string, 0, len(res.Attrs))
		seen := make(map[string]struct{}, len(res.Attrs))
		for k := range res.Attrs {
			attrKeys = append(attrKeys, k)
			seen[k] = struct{}{}
		}
		for _, sp := range res.Spans {
			spanNames = append(spanNames, sp.Name)
			for k := range sp.Attrs {
				if _, ok := seen[k]; !ok {
					seen[k] = struct{}{}
					attrKeys = append(attrKeys, k)
				}
			}
		}
		w.inv.recordTrace(svc, spanNames, attrKeys)
	}
	if w.label != "" {
		stamped := make([]otlp.Resource, len(resources))
		for i, r := range resources {
			attrs := make(map[string]any, len(r.Attrs)+1)
			maps.Copy(attrs, r.Attrs)
			attrs[BlueprintLabel] = w.label
			stamped[i] = otlp.Resource{Attrs: attrs, Spans: r.Spans}
		}
		resources = stamped
	}
	return w.sink.Write(ctx, resources)
}

// sortedLabelPairs returns [key,value] pairs sorted by key, used for stable metric
// signature hashing (values are hashed but never stored/exposed).
func sortedLabelPairs(m map[string]string) [][2]string {
	out := make([][2]string, 0, len(m))
	for k, v := range m {
		out = append(out, [2]string{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0] < out[j][0] })
	return out
}

// stampedOTLPMetrics stamps the blueprint label as a RESOURCE attribute on OTLP metric blocks
// (cloned before stamping; the emitter's resource attrs alias nothing the writer mutates).
// Substrate instances share the blueprint budget but get no label.
type stampedOTLPMetrics struct {
	sink     core.OTLPMetricWriter
	bp       string
	budget   *seriesBudget
	label    string
	producer string
	inv      *constructInv
}

func (w *stampedOTLPMetrics) Write(ctx context.Context, resources []otlp.MetricResource) error {
	stamped := make([]otlp.MetricResource, len(resources))
	for i, r := range resources {
		r.Producer = w.producer
		if w.label != "" {
			attrs := make(map[string]any, len(r.Attrs)+1)
			maps.Copy(attrs, r.Attrs)
			attrs[BlueprintLabel] = w.label
			r.Attrs = attrs
		}
		stamped[i] = r
	}
	if w.budget != nil && w.budget.cap > 0 {
		total := 0
		for _, r := range stamped {
			for i := range r.Metrics {
				total += otlpPointCount(&r.Metrics[i])
			}
		}
		if allowed := w.budget.take(total); allowed < total {
			log.Printf("runner: blueprint %q over series budget — dropping %d of %d OTLP metric points this window", w.bp, total-allowed, total)
			if allowed == 0 {
				return nil
			}
			stamped = otlpPointPrefix(stamped, allowed)
		}
	}
	return w.sink.Write(ctx, stamped)
}

// Match the OTLP encoder: only the slice for the declared instrument kind counts.
func otlpPointCount(m *otlp.Metric) int {
	switch m.Kind {
	case otlp.MetricGauge, otlp.MetricSum:
		return len(m.Numbers)
	case otlp.MetricHistogram:
		return len(m.Histograms)
	case otlp.MetricExponentialHistogram:
		return len(m.ExpHistograms)
	case otlp.MetricSummary:
		return len(m.Summaries)
	default:
		return 0
	}
}

// otlpPointPrefix keeps the first n points in write order. The stamped resources
// are private, but their metric slices still belong to the emitter.
func otlpPointPrefix(resources []otlp.MetricResource, n int) []otlp.MetricResource {
	for i := range resources {
		r := &resources[i]
		for j := range r.Metrics {
			count := otlpPointCount(&r.Metrics[j])
			if n > count {
				n -= count
				continue
			}
			r.Metrics = r.Metrics[:j+1]
			if n < count {
				r.Metrics = slices.Clone(r.Metrics)
				m := &r.Metrics[j]
				switch m.Kind {
				case otlp.MetricGauge, otlp.MetricSum:
					m.Numbers = m.Numbers[:n]
				case otlp.MetricHistogram:
					m.Histograms = m.Histograms[:n]
				case otlp.MetricExponentialHistogram:
					m.ExpHistograms = m.ExpHistograms[:n]
				case otlp.MetricSummary:
					m.Summaries = m.Summaries[:n]
				}
			}
			return resources[:i+1]
		}
	}
	return resources
}

// RecordCloudWatchMetricStreamReport keeps withheld CloudWatch bases visible in the live
// construct inventory. The report is source-side bookkeeping and is never stamped on the wire.
func (w *stampedOTLPMetrics) RecordCloudWatchMetricStreamReport(report core.CloudWatchMetricStreamReport) {
	if w == nil || w.inv == nil {
		return
	}
	w.inv.recordCloudWatchMetricStreamReport(report.SkippedBases)
}

// stampedOTLPLogs stamps the blueprint label as a RESOURCE attribute on OTLP log blocks
// (cloned before stamping). Substrate instances (label "") — which is every k8s_cluster —
// pass through untouched. Mirrors stampedOTLPMetrics.
type stampedOTLPLogs struct {
	sink      core.OTLPLogWriter
	label     string
	scheduled bool
	dryRun    bool
	legacy    func(error)
}

func (w *stampedOTLPLogs) Write(ctx context.Context, resources []otlp.LogResource) error {
	return w.write(ctx, resources, "")
}

func (w *stampedOTLPLogs) WriteScheduled(ctx context.Context, resources []otlp.LogResource, key string) error {
	return w.write(ctx, resources, key)
}

func (w *stampedOTLPLogs) write(ctx context.Context, resources []otlp.LogResource, key string) error {
	if w.label != "" {
		stamped := make([]otlp.LogResource, len(resources))
		for i, r := range resources {
			attrs := make(map[string]any, len(r.Attrs)+1)
			maps.Copy(attrs, r.Attrs)
			attrs[BlueprintLabel] = w.label
			stamped[i] = otlp.LogResource{Attrs: attrs, Scope: r.Scope, Records: r.Records, CollectorProfile: r.CollectorProfile}
		}
		resources = stamped
	}
	if q, ok := w.sink.(interface {
		WriteObserved(context.Context, []otlp.LogResource, func(error)) error
	}); ok && !w.dryRun && slices.ContainsFunc(resources, func(r otlp.LogResource) bool { return len(r.Records) != 0 }) {
		if !w.scheduled {
			return q.WriteObserved(ctx, resources, w.legacy)
		}
		if tick, ok := ctx.Value(logTickKey{}).(*logTick); ok {
			return q.WriteObserved(ctx, resources, tick.receipt(key))
		}
	}
	return w.sink.Write(ctx, resources)
}

// stampedProfiles stamps the blueprint label onto Pyroscope series labels for blueprint-scoped
// instances (cloned); substrate series pass through untouched.
type stampedProfiles struct {
	sink  core.PyroscopeWriter
	label string
}

func (s *stampedProfiles) Write(ctx context.Context, series []pyroscope.Series) error {
	if s.label == "" {
		return s.sink.Write(ctx, series)
	}
	out := make([]pyroscope.Series, len(series))
	for i, ser := range series {
		labels := make([]pyroscope.LabelPair, len(ser.Labels), len(ser.Labels)+1)
		copy(labels, ser.Labels) // clone before stamping (don't alias caller's slice)
		labels = append(labels, pyroscope.LabelPair{Name: BlueprintLabel, Value: s.label})
		out[i] = pyroscope.Series{Labels: labels, Profile: ser.Profile}
	}
	return s.sink.Write(ctx, out)
}
