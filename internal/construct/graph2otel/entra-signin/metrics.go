// SPDX-License-Identifier: AGPL-3.0-only

package entrasignin

import (
	"maps"
	"math"
	"slices"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type signInLabels struct{ result, ca, risk, client string }

func (k signInLabels) attrs() map[string]any {
	return map[string]any{"result": k.result, "conditional_access_status": k.ca, "risk_level_during_sign_in": k.risk, "client_app_used": k.client}
}

type requestLabels struct {
	method, identityType string
	status               int64
	replay               bool
}

func (k requestLabels) attrs() map[string]any {
	return map[string]any{"request_method": k.method, "response_status_code": k.status, "identity_type": k.identityType, "is_replay": k.replay}
}

type endpointLabels struct{ path, method, statusClass string }

func (k endpointLabels) attrs() map[string]any {
	return map[string]any{"normalized_path": k.path, "request_method": k.method, "response_status_class": k.statusClass}
}

// Counter keys are typed and bounded. Keep insertion order for reproducible
// exports without sorting on every tick. Point attributes never mutate.
type labelKey interface {
	comparable
	attrs() map[string]any
}

type counter[K labelKey] struct {
	index   map[K]int
	points  []otlp.NumberPoint
	updated map[int]string
}

func (c *counter[K]) add(key K, at time.Time, sourceName string) {
	i, ok := c.index[key]
	if !ok {
		if c.index == nil {
			c.index = make(map[K]int)
		}
		i = len(c.points)
		c.index[key] = i
		c.points = append(c.points, otlp.NumberPoint{Attrs: key.attrs(), Start: at.Truncate(fiveMinutes)})
	}
	c.points[i].Value++
	if sourceName != "" {
		if c.updated == nil {
			c.updated = make(map[int]string)
		}
		c.updated[i] = sourceName
	}
}

func (c *counter[K]) emit(t *common.Tick, name, unit, description string) {
	if len(c.points) == 0 {
		return
	}
	points := slices.Clone(c.points)
	for i := range points {
		points[i].Time = t.Now
	}
	metric := otlp.Metric{Name: name, Unit: unit, Description: description, Kind: otlp.MetricSum, Monotonic: true,
		Temporality: otlp.TemporalityCumulative, Numbers: points}
	if len(c.updated) == 0 {
		t.Source("")
		t.Emitter.Metric(metric)
		return
	}
	// Several blob collectors update this shared counter. Its final value
	// belongs to the last update of the series. Cached points have no source.
	for i := range points {
		t.FreshSource(c.updated[i])
		metric.Numbers = points[i : i+1]
		t.Emitter.Metric(metric)
	}
}

type activityMetrics struct {
	signins  counter[signInLabels]
	requests counter[requestLabels]
	endpoint counter[endpointLabels]
	duration histograms
	size     histograms
}

func (m *activityMetrics) resetUpdates() {
	clear(m.signins.updated)
	clear(m.requests.updated)
	clear(m.endpoint.updated)
	for _, h := range m.duration {
		h.updated = ""
	}
	for _, h := range m.size {
		h.updated = ""
	}
}

func (m *activityMetrics) observe(r activityRecord, sourceName string) {
	m.requests.add(requestLabels{r.method, r.identityType(), r.status, r.replay}, r.at, sourceName)
	// The record and the template are chosen together from a fixed set; no
	// untrusted URI reaches a metric label or consumes a new path slot.
	m.endpoint.add(endpointLabels{r.template, r.method, statusClass(r.status)}, r.at, sourceName)
	m.duration.add(r.method, r.at, r.duration, sourceName)
	m.size.add(r.method, r.at, r.bytes, sourceName)
}

func statusClass(status int64) string {
	switch {
	case status >= 500:
		return "5xx"
	case status >= 400:
		return "4xx"
	case status >= 300:
		return "3xx"
	case status >= 200:
		return "2xx"
	default:
		return "other"
	}
}

func (m *activityMetrics) emit(tick *common.Tick) {
	tick.Source("")
	m.signins.emit(tick, "entra.signin.count", "{signin}", "Sign-ins against the tenant, by result, conditional access status, risk level, and client app used (#187).")
	m.requests.emit(tick, "entra.graph_activity.requests", "{request}", "Microsoft Graph API calls against the tenant, by method, response status, caller identity type, and replay flag (#128).")
	m.endpoint.emit(tick, "entra.graph_activity.endpoint_requests", "{request}", "Microsoft Graph API calls by normalized endpoint path, method, and status class (#185).")
	m.duration.emit(tick, "entra.graph_activity.request.duration", "ms", "Server-side duration of Microsoft Graph API calls against the tenant, by method (#186).")
	m.size.emit(tick, "entra.graph_activity.response.size", "By", "Response size of Microsoft Graph API calls against the tenant, by method (#186).")
	tick.Source("")
}

// The pinned graph2otel provider chooses Base2ExponentialHistogram with
// MaxSize 160 and MaxScale 20. Reduce scale only when a new positive value
// would exceed the dense span budget. This retains cumulative bucket mass.
const maxScale, maxBuckets = 20, 160

type distribution struct {
	updated          string
	start            time.Time
	count, zero      uint64
	sum, min, max    int64
	scale, low, high int32
	buckets          map[int32]uint64
}

func (h *distribution) add(v int64) {
	if h.count == 0 {
		h.min, h.max = v, v
	} else {
		h.min, h.max = min(h.min, v), max(h.max, v)
	}
	h.count++
	h.sum += v
	if v == 0 {
		h.zero++
		return
	}
	// OTLP bucket i is (base^i, base^(i+1)], including exact powers of two
	// in the lower bucket. All generated measurements are non-negative ints.
	index := int32(math.Ceil(math.Ldexp(math.Log2(float64(v)), int(h.scale)))) - 1
	if h.buckets == nil {
		h.buckets = make(map[int32]uint64)
		h.low, h.high = index, index
	}
	lo, hi := min(index, h.low), max(index, h.high)
	if hi-lo+1 > maxBuckets {
		var shift uint
		for hi-lo+1 > maxBuckets {
			lo, hi = lo>>1, hi>>1
			shift++
		}
		merged := make(map[int32]uint64, len(h.buckets))
		for k, n := range h.buckets {
			merged[k>>shift] += n
		}
		h.buckets = merged
		index >>= shift
		h.scale -= int32(shift)
	}
	h.low, h.high = lo, hi
	h.buckets[index]++
}

type histograms map[string]*distribution

func (hs *histograms) add(method string, at time.Time, value int64, sourceName string) {
	if *hs == nil {
		*hs = make(histograms)
	}
	h := (*hs)[method]
	if h == nil {
		h = &distribution{start: at.Truncate(fiveMinutes), scale: maxScale}
		(*hs)[method] = h
	}
	h.updated = sourceName
	h.add(value)
}

func (hs histograms) emit(t *common.Tick, name, unit, description string) {
	if len(hs) == 0 {
		return
	}
	points := make([]otlp.ExponentialHistogramPoint, 0, len(hs))
	methods := slices.Sorted(maps.Keys(hs))
	for _, method := range methods {
		h := hs[method]
		p := otlp.ExponentialHistogramPoint{Attrs: map[string]any{"request_method": method}, Start: h.start, Time: t.Now,
			Count: h.count, ZeroCount: h.zero, Sum: float64(h.sum), Min: float64(h.min), Max: float64(h.max), HasMinMax: true, Scale: h.scale}
		if len(h.buckets) > 0 {
			p.Positive.Offset = h.low
			p.Positive.BucketCounts = make([]uint64, h.high-h.low+1)
			for index, n := range h.buckets {
				p.Positive.BucketCounts[index-h.low] = n
			}
		}
		points = append(points, p)
	}
	metric := otlp.Metric{Name: name, Unit: unit, Description: description, Kind: otlp.MetricExponentialHistogram,
		Temporality: otlp.TemporalityCumulative, ExpHistograms: points}
	if t.Handoffs == nil {
		t.Emitter.Metric(metric)
		return
	}
	for i, method := range methods {
		t.FreshSource(hs[method].updated)
		metric.ExpHistograms = points[i : i+1]
		t.Emitter.Metric(metric)
	}
}
