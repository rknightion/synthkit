// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// ExportObserver belongs to the single process writer. The batch is read
// before publication. A writer callback can only affect the next report.
type ExportObserver struct {
	Series    func(time.Time, ...[]otlp.Metric) ([]otlp.Metric, error)
	Delivered func(string)
}

// Handoff holds a source's logical observations separately from the actual
// stamped points handed to the provider on this tick.
type Handoff struct {
	Rows, Filtered, Dropped int
	ExtraGraphGETs          uint64
	GraphBatches            uint64
	HuntQueries             []string
	report                  *reportArchive
	Metrics                 []otlp.Metric
	Logs                    []otlp.LogRecord
}

// GraphLookups adds successful per-entity reads beyond the fixed snapshot.
func (t *Tick) GraphLookups(n int) {
	if h := t.Polls.Offered(); h != nil && n > 0 {
		h.ExtraGraphGETs += uint64(n)
	}
}

// GraphBatch records one POST per group of up to 20 device lookups.
func (t *Tick) GraphBatch(devices int) {
	if h := t.Polls.Offered(); h != nil && devices > 0 {
		h.GraphBatches += (uint64(devices) + 19) / 20
	}
}

// HuntQuery records a bounded query label for one observed twin cohort.
func (t *Tick) HuntQuery(label string) {
	if h := t.Polls.Offered(); h != nil {
		h.HuntQueries = append(h.HuntQueries, label)
	}
}

// Source binds subsequent offers to the poll that produced them. An empty
// name ends the handoff before standing values are read from the cache.
func (t *Tick) Source(name string) {
	if b := t.Polls; b != nil {
		b.current = nil
		if name != "" {
			if b.reads == nil {
				b.reads = make(map[string]*sourceRead)
			}
			if b.reads[name] == nil {
				b.reads[name] = &sourceRead{}
			}
			b.current = b.reads[name]
		}
	}
	if t.Handoffs == nil || t.AreaMode == AreaMuted {
		return
	}
	t.Polls.source = nil
	if name == "" {
		return
	}
	if t.Handoffs[name] == nil {
		t.Handoffs[name] = &Handoff{}
	}
	t.Polls.source = t.Handoffs[name]
}

// Rows records the logical input rows mapped by the current poll. Multiple
// points (or no log twin) may be produced for a single row.
func (t *Tick) Rows(n int) {
	if b := t.Polls; b != nil && b.current != nil && n > 0 {
		b.current.populated = true
	}
	if t.Polls != nil && t.Polls.source != nil {
		t.Polls.source.Rows += n
	}
}

// Offered returns the current collector binding, if volume accounting is enabled.
func (b *PollBatch) Offered() *Handoff {
	if b == nil {
		return nil
	}
	return b.source
}

// FreshSource restores the binding for a gauge cache only on its refresh tick.
func (t *Tick) FreshSource(name string) {
	if t.Handoffs[name] == nil {
		name = ""
	}
	t.Source(name)
}

// EmitCumulative exports every retained counter or histogram in order. Only
// series observed in this poll contribute to its metric handoff. Leave the
// logical read and its binding intact for subsequent observations. The caller
// supplies one flag per point in the same order as the metric.
func (t *Tick) EmitCumulative(m otlp.Metric, observed []bool) {
	source := t.Polls.Offered()
	if source == nil || !slices.Contains(observed, false) {
		t.Emitter.Metric(m)
		return
	}
	for i, fresh := range observed {
		t.Polls.source = source
		if !fresh {
			t.Polls.source = nil
		}
		part := m
		if m.Kind == otlp.MetricHistogram {
			part.Histograms = m.Histograms[i : i+1]
		} else {
			part.Numbers = m.Numbers[i : i+1]
		}
		t.Emitter.Metric(part)
	}
	t.Polls.source = source
}

// RememberGauge retains a snapshot's originating collector through a cache.
func (t *Tick) RememberGauge(m otlp.Metric) {
	if t.Handoffs != nil {
		if t.Polls.gauges == nil {
			t.Polls.gauges = map[string]*Handoff{}
		}
		t.Polls.gauges[m.Name] = t.Polls.source
	}
}

// RestoreGauge binds a snapshot only if it was refreshed on this tick.
func (t *Tick) RestoreGauge(m otlp.Metric) {
	if t.Handoffs != nil {
		t.Polls.source = t.Polls.gauges[m.Name]
	}
}
