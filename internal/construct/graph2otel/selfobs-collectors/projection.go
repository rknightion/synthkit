// SPDX-License-Identifier: AGPL-3.0-only

package selfobscollectors

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const attrCollector = "io.m7kni.exporter.collector.name"

// Pinned graph2otel internal/collector/selfobs.go collectorDurationBounds.
var collectorDurationBounds = [...]float64{0.1, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 900, 1800, 3600}

type durationSeries struct {
	buckets       [len(collectorDurationBounds) + 1]uint64
	count         uint64
	sum, min, max float64
}

type collectorSpec struct {
	name, transport string
	interval        time.Duration
}

type collectorState struct {
	collectorSpec
	lastSuccess   time.Time
	lastSucceeded time.Time
	finished      time.Time
	watermark     time.Time
	duration      time.Duration
	staleness     time.Duration
	success       float64
	state         string
	reason        string
	durations     map[string]durationSeries
	outcomes      map[string]uint64
	errors        map[string]uint64
}

// projection consumes scheduled completion and checkpoint observations, not
// export ticks or log counts. A retry can be unhealthy while the last durable
// window stays unchanged, and a drained empty window can advance the cursor.
type projection struct {
	tenant     string
	started    time.Time
	collectors []*collectorState
	byName     map[string]*collectorState
}

func newProjection(tenant string, started time.Time, specs []collectorSpec) *projection {
	p := &projection{tenant: tenant, started: started, byName: make(map[string]*collectorState, len(specs))}
	for _, spec := range specs {
		if _, exists := p.byName[spec.name]; exists {
			continue
		}
		c := &collectorState{
			collectorSpec: spec, lastSuccess: started, state: "starting", reason: "no_completed_run",
			durations: make(map[string]durationSeries), outcomes: make(map[string]uint64), errors: make(map[string]uint64),
		}
		p.byName[spec.name] = c
		p.collectors = append(p.collectors, c)
	}
	return p
}

func (p *projection) observePoll(now time.Time, poll common.CompletedPoll, active bool) error {
	c := p.byName[poll.Collector]
	if c == nil {
		return fmt.Errorf("unregistered completed poll %q", poll.Collector)
	}
	if poll.Finished.IsZero() || poll.Finished.After(now) || poll.Finished.Before(p.started) || !poll.Finished.After(c.finished) || poll.Duration < 0 {
		return fmt.Errorf("invalid or repeated poll timing for %q", poll.Collector)
	}
	var state, reason string
	healthy := false
	switch poll.Result {
	case common.PollEmpty:
		state, reason, healthy = "healthy_empty", "empty", true
	case common.PollSuccess:
		state, reason, healthy = "healthy", "success", true
	case common.PollPartial:
		state, reason = "degraded", availabilityReason(poll.Cause)
	case common.PollFailure:
		state, reason = "failed", availabilityReason(poll.Cause)
		if reason == "permission_denied" {
			state = "blocked"
		}
	default:
		return fmt.Errorf("invalid poll result %q for %q", poll.Result, poll.Collector)
	}
	c.state, c.reason = state, reason
	c.finished, c.duration = poll.Finished, poll.Duration
	c.success = 1
	if !healthy {
		c.success = 0
	}
	// Latest health follows every real completion. Lifetime cumulative series
	// record only completions from collectors with an active contributor on this tick.
	if active {
		c.outcomes[string(poll.Result)]++
		errorType := ""
		if !healthy {
			errorType = collectionErrorType(poll)
			c.errors[errorType]++
		}
		sec := poll.Duration.Seconds()
		h := c.durations[errorType]
		if h.count == 0 {
			h.min, h.max = sec, sec
		} else {
			h.min, h.max = min(h.min, sec), max(h.max, sec)
		}
		h.buckets[sort.SearchFloat64s(collectorDurationBounds[:], sec)]++
		h.count++
		h.sum += sec
		c.durations[errorType] = h
	}
	// The shared last-success timestamp tracks only real healthy completions.
	// A source refusal handled without a run error refreshes the staleness clock
	// without making the run healthy or claiming a last success.
	if healthy {
		c.lastSucceeded = poll.Finished
	}
	if healthy || (reason == "permission_denied" && poll.Err == nil && !poll.Panicked) {
		c.lastSuccess = poll.Finished
	}
	c.staleness = max(0, poll.Finished.Sub(c.lastSuccess))
	if poll.Watermark != nil {
		c.watermark = *poll.Watermark
	}
	return nil
}

func availabilityReason(cause string) string {
	switch cause {
	case "permission_denied", "source_error", "decode_error", "mapping_error", "missing_event_time", "timeout", "panic", "accounting_mismatch":
		return cause
	default:
		return "accounting_mismatch"
	}
}

func collectionErrorType(poll common.CompletedPoll) string {
	switch {
	case poll.Panicked:
		return "panic"
	case errors.Is(poll.Err, context.DeadlineExceeded) || (poll.Err == nil && poll.Cause == "timeout"):
		return "timeout"
	default:
		return "error"
	}
}

const (
	availabilityMetric = iota
	watermarkMetric
	durationMetric
	lastSuccessMetric
	successMetric
	lastTimestampMetric
	stalenessMetric
	budgetMetric
	errorsMetric
	outcomesMetric
)

func (p *projection) metrics(now time.Time, active func(string) bool) []otlp.Metric {
	batch := []otlp.Metric{
		availabilityMetric:  {Name: "graph2otel.collector.availability", Unit: "{collector}", Description: "Current bounded availability state for each logical collector."},
		watermarkMetric:     {Name: "graph2otel.collector.watermark_timestamp", Unit: "s", Description: "Unix epoch seconds of each window collector's durable checkpoint watermark."},
		durationMetric:      {Name: "io.m7kni.exporter.collector.duration", Unit: "s", Description: "Time one collection took, whether it succeeded or failed.", Kind: otlp.MetricHistogram, Temporality: otlp.TemporalityCumulative},
		lastSuccessMetric:   {Name: "io.m7kni.exporter.collector.last_success.timestamp", Unit: "s", Description: "Unix time at which the collector last finished a collection without failing."},
		successMetric:       {Name: "graph2otel.collection.success", Unit: "1", Description: "1 if the last collection result was empty or success; 0 for partial or failure."},
		lastTimestampMetric: {Name: "graph2otel.collection.last_timestamp", Unit: "s", Description: "Unix time, in seconds, at which the most recent collection finished."},
		stalenessMetric:     {Name: "graph2otel.collection.staleness", Unit: "s", Description: "Seconds elapsed since this collector's last successful collection."},
		budgetMetric:        {Name: "graph2otel.collection.budget", Unit: "1", Description: "Last collection's duration as a fraction of the collector's poll interval."},
		errorsMetric:        {Name: "io.m7kni.exporter.collector.errors", Unit: "{error}", Description: "Errors a collector met, including those that did not fail the whole collection.", Kind: otlp.MetricSum, Monotonic: true},
		outcomesMetric:      {Name: "graph2otel.collection.outcomes", Unit: "{run}", Description: "Count of collector runs by reconciled record outcome.", Kind: otlp.MetricSum, Monotonic: true},
	}
	for _, c := range p.collectors {
		if active != nil && !active(c.name) {
			continue
		}
		baseAttrs := func(extra map[string]any) map[string]any {
			if extra == nil {
				extra = make(map[string]any, 2)
			}
			extra[attrCollector] = c.name
			if p.tenant != "" {
				extra["tenant_id"] = p.tenant
			}
			return extra
		}
		add := func(index int, value float64, attrs map[string]any) {
			point := otlp.NumberPoint{Attrs: baseAttrs(attrs), Time: now, Value: value}
			if batch[index].Kind == otlp.MetricSum {
				point.Start = p.started
			}
			batch[index].Numbers = append(batch[index].Numbers, point)
		}
		add(availabilityMetric, 1, map[string]any{"collector.transport": c.transport, "state": c.state, "reason": c.reason})
		if !c.watermark.IsZero() {
			add(watermarkMetric, float64(c.watermark.Unix()), nil)
		}
		if c.finished.IsZero() {
			continue
		}
		for _, kind := range [...]string{"", "error", "panic", "timeout"} {
			h, ok := c.durations[kind]
			if !ok || h.count == 0 {
				continue
			}
			var extra map[string]any
			if kind != "" {
				extra = map[string]any{"error.type": kind}
			}
			batch[durationMetric].Histograms = append(batch[durationMetric].Histograms, otlp.HistogramPoint{
				Attrs: baseAttrs(extra), Start: p.started, Time: now, Count: h.count, Sum: h.sum,
				Bounds: slices.Clone(collectorDurationBounds[:]), BucketCounts: slices.Clone(h.buckets[:]),
				Min: h.min, Max: h.max, HasMinMax: true,
			})
		}
		if !c.lastSucceeded.IsZero() {
			add(lastSuccessMetric, float64(c.lastSucceeded.Unix()), nil)
		}
		add(successMetric, c.success, nil)
		add(lastTimestampMetric, float64(c.finished.Unix()), nil)
		add(stalenessMetric, c.staleness.Seconds(), nil)
		if c.interval > 0 {
			add(budgetMetric, c.duration.Seconds()/c.interval.Seconds(), nil)
		}
		for _, kind := range [...]string{"error", "panic", "timeout"} {
			if n := c.errors[kind]; n > 0 {
				add(errorsMetric, float64(n), map[string]any{"error.type": kind})
			}
		}
		for _, result := range [...]string{"empty", "success", "partial", "failure"} {
			if n := c.outcomes[result]; n > 0 {
				add(outcomesMetric, float64(n), map[string]any{"result": result, "ingest_transport": c.transport})
			}
		}
	}
	out := batch[:0]
	for _, m := range batch {
		if len(m.Numbers) > 0 || len(m.Histograms) > 0 {
			out = append(out, m)
		}
	}
	return out
}
