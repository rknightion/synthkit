// SPDX-License-Identifier: AGPL-3.0-only

package teamscallmetrics

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	calls = iota
	streams
	rtt
	jitter
	packetLoss
	transport
	feedback
	failures
	transitions
	skipped
	clientVersions
	instrumentCount
)

var (
	latencyBounds = []float64{0.001, 0.003, 0.01, 0.02, 0.03, 0.05, 0.1, 0.2, 0.5, 1, 2, 5}
	lossBounds    = []float64{0, 0.001, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1}
	mediaAttrs    = []string{"media", "direction", "site", "connection_type"}
)

// Descriptors and ordered attribute keys are sourced from the pinned callrecords mapper.
var instruments = [instrumentCount]struct {
	name, unit, description string
	keys                    []string
	bounds                  []float64
}{
	calls: {"teams.calls", "{call}", "Teams calls by health and modalities in their first accepted complete version.",
		[]string{"type", "call_health", "has_video", "has_sharing", "has_pstn"}, nil},
	streams: {"teams.streams", "{stream}", "Dated directional Teams media streams from first accepted call versions.",
		[]string{"media", "direction", "site", "connection_type", "stream_health", "stream_health_cause", "transport", "platform"}, nil},
	rtt:        {"teams.stream.rtt", "s", "Distribution of observed Teams stream average round-trip time.", mediaAttrs, latencyBounds},
	jitter:     {"teams.stream.jitter", "s", "Distribution of observed Teams stream average jitter.", mediaAttrs, latencyBounds},
	packetLoss: {"teams.stream.packet_loss", "1", "Distribution of observed Teams stream average packet loss fractions.", mediaAttrs, lossBounds},
	transport: {"teams.stream.transport", "{stream}", "Dated Teams audio streams with observed sender TCP or UDP, for site transport share.",
		[]string{"site", "transport"}, nil},
	feedback: {"teams.stream.feedback", "{rating}", "Teams endpoint feedback once per session side and media in a first accepted call version.",
		[]string{"media", "rating"}, nil},
	failures: {"teams.call.failures", "{call}", "Teams calls with session or segment failure evidence, once per stage and reason bucket.",
		[]string{"failure_stage", "reason_bucket"}, nil},
	transitions: {"teams.call.health_transitions", "{transition}", "Health changes between successive accepted versions of an already counted Teams call.",
		[]string{"from_health", "to_health"}, nil},
	skipped: {"teams.call.metrics_skipped", "{call}", "Completed Teams call versions omitted from call metrics despite log delivery.",
		[]string{"reason_bucket"}, nil},
	clientVersions: {"teams.client_versions", "{call}", "First accepted Teams calls since process start with a client in the bucket, in the latest 60 call-end minutes.",
		[]string{"platform", "product_family", "version_bucket"}, nil},
}

// Each instrument has a fixed key order and at most eight dimensions. Keeping
// values in the key avoids rebuilding attribute maps for every observation.
type labels [8]string

func sortedKeys[V any](series map[labels]V) []labels {
	return slices.SortedFunc(maps.Keys(series), func(a, b labels) int {
		return slices.Compare(a[:], b[:])
	})
}

func attrs(index int, values labels) map[string]any {
	out := make(map[string]any, len(instruments[index].keys))
	for i, name := range instruments[index].keys {
		out[name] = values[i]
	}
	return out
}

type series struct {
	count    uint64
	observed uint64
	sum      float64
	min, max float64
	buckets  []uint64
}

type cumulative [instrumentCount]map[labels]*series

func (c *cumulative) get(index int, key labels) *series {
	if c[index] == nil {
		c[index] = make(map[labels]*series)
	}
	p := c[index][key]
	if p == nil {
		p = &series{}
		c[index][key] = p
	}
	return p
}

func (c *cumulative) inc(index int, key labels) { c.get(index, key).count++ }

func (c *cumulative) observe(index int, key labels, value *float64, scale, upper float64) {
	if value == nil || math.IsNaN(*value) || *value < 0 || *value > upper {
		return
	}
	v := *value * scale
	p := c.get(index, key)
	bounds := instruments[index].bounds
	if p.count == 0 {
		p.min, p.max = v, v
		p.buckets = make([]uint64, len(bounds)+1)
	}
	p.count++
	p.sum += v
	p.min, p.max = min(p.min, v), max(p.max, v)
	b, _ := slices.BinarySearch(bounds, v)
	p.buckets[b]++
}

func (c *cumulative) emit(tick *common.Tick, start time.Time) {
	for index, seriesByKey := range c {
		if len(seriesByKey) == 0 {
			continue
		}
		d := instruments[index]
		m := otlp.Metric{Name: d.name, Unit: d.unit, Description: d.description}
		keys := sortedKeys(seriesByKey)
		if len(d.bounds) == 0 {
			m.Kind, m.Monotonic = otlp.MetricSum, true
			m.Numbers = make([]otlp.NumberPoint, 0, len(keys))
			for _, key := range keys {
				m.Numbers = append(m.Numbers, otlp.NumberPoint{Attrs: attrs(index, key), Start: start, Time: tick.Now, Value: float64(seriesByKey[key].count)})
			}
		} else {
			m.Kind = otlp.MetricHistogram
			m.Histograms = make([]otlp.HistogramPoint, 0, len(keys))
			for _, key := range keys {
				p := seriesByKey[key]
				m.Histograms = append(m.Histograms, otlp.HistogramPoint{
					Attrs: attrs(index, key), Start: start, Time: tick.Now, Count: p.count, Sum: p.sum,
					Bounds: slices.Clone(d.bounds), BucketCounts: slices.Clone(p.buckets), Min: p.min, Max: p.max, HasMinMax: true,
				})
			}
		}
		if tick.Handoffs == nil {
			tick.Emitter.Metric(m)
			continue
		}
		// Both counters and histograms advance their sample count on each
		// observation. Export every point in order, binding only changed ones.
		for i, key := range keys {
			p := seriesByKey[key]
			if p.count != p.observed {
				tick.FreshSource(recordCollector)
				p.observed = p.count
			} else {
				tick.Source("")
			}
			point := m
			if m.Kind == otlp.MetricSum {
				point.Numbers = m.Numbers[i : i+1]
			} else {
				point.Histograms = m.Histograms[i : i+1]
			}
			tick.Emitter.Metric(point)
		}
	}
}

const unknown = "unknown"

func enum(value string, allowed ...string) string {
	value = strings.ToLower(value)
	if slices.Contains(allowed, value) {
		return value
	}
	return unknown
}

func platform(raw string) string {
	return enum(raw, "windows", "macos", "ios", "android", "web", "ipphone", "roomsystem", "surfacehub", "hololens")
}

func direction(raw string) string {
	switch strings.ToLower(raw) {
	case "callertocallee":
		return "caller_to_callee"
	case "calleetocaller":
		return "callee_to_caller"
	default:
		return unknown
	}
}

func callType(raw string) string {
	switch strings.ToLower(raw) {
	case "groupcall":
		return "group_call"
	case "peertopeer":
		return "peer_to_peer"
	default:
		return unknown
	}
}

func presence(found, known bool) string {
	if found {
		return "true"
	}
	if known {
		return "false"
	}
	return unknown
}

func streamCause(cause string) string { return cmp.Or(cause, "none") }
