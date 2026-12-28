// SPDX-License-Identifier: AGPL-3.0-only

package selfobsexporter

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// SeriesMetrics projects one process's completed report window from stamped
// metric points at the provider boundary. Callers supply only batches observed
// by that process, after any limiting; report instruments never count themselves.
func SeriesMetrics(at time.Time, batches ...[]otlp.Metric) ([]otlp.Metric, error) {
	series := make(map[string]*seriesSet)
	for _, batch := range batches {
		for _, m := range batch {
			if strings.HasPrefix(m.Name, "graph2otel.series.") {
				continue
			}
			set := series[m.Name]
			if set == nil {
				set = &seriesSet{hint: len(m.Numbers) + len(m.Histograms) + len(m.ExpHistograms)}
			}
			if err := forMetricPoints(m, set.add); err != nil {
				return nil, fmt.Errorf("graph2otel series: %q: %w", m.Name, err)
			}
			if set.len() > 0 {
				series[m.Name] = set
			}
		}
	}

	// Pinned graph2otel internal/telemetry/cardinality.go and limit.go.
	total := 0
	active := otlp.Metric{
		Numbers: make([]otlp.NumberPoint, 0, len(series)),
		Name:    "graph2otel.series.active", Unit: "{series}", Kind: otlp.MetricGauge,
		Description: "Distinct active time series emitted for `metric.name` during the last export interval, after cardinality limiting.",
	}
	for _, name := range slices.Sorted(maps.Keys(series)) {
		n := series[name].len()
		total += n
		active.Numbers = append(active.Numbers, otlp.NumberPoint{Time: at, Value: float64(n), Attrs: map[string]any{"metric.name": name}})
	}
	m := otlp.Metric{
		Name: "graph2otel.series.total", Unit: "{series}", Kind: otlp.MetricGauge,
		Description: "Total distinct active time series across every metric during the last export interval, against cardinality.global_limit.",
		Numbers:     []otlp.NumberPoint{{Time: at, Value: float64(total)}},
	}
	if len(active.Numbers) == 0 {
		return []otlp.Metric{m}, nil
	}
	return []otlp.Metric{active, m}, nil
}

// Most collector instruments repeat the same small set of string keys.
// Key order only needs to stay fixed within one instrument and export.
// Exact tuples need neither quoting nor a separate string allocation.
type seriesSet struct {
	hint    int
	keys    []string
	strings map[[5]string]struct{}
	other   map[string]struct{}
}

func (s *seriesSet) len() int { return len(s.strings) + len(s.other) }

func (s *seriesSet) add(attrs map[string]any) error {
	var values [5]string
	if s.strings == nil && len(attrs) <= len(values) {
		s.keys = slices.Collect(maps.Keys(attrs))
		s.strings = make(map[[5]string]struct{}, s.hint)
	}
	if len(attrs) == len(s.keys) && s.strings != nil {
		for i, k := range s.keys {
			v, ok := attrs[k].(string)
			if !ok {
				return s.addOther(attrs)
			}
			values[i] = v
		}
		s.strings[values] = struct{}{}
		return nil
	}
	return s.addOther(attrs)
}

// A different key set or a non-string value can never equal an entry
// in strings. All such points share the typed encoder across batches.
func (s *seriesSet) addOther(attrs map[string]any) error {
	key, err := seriesKey(attrs)
	if err != nil {
		return err
	}
	if s.other == nil {
		s.other = make(map[string]struct{})
	}
	s.other[key] = struct{}{}
	return nil
}

func forMetricPoints(m otlp.Metric, visit func(map[string]any) error) error {
	if m.Name == "" {
		return fmt.Errorf("missing instrument name")
	}
	switch m.Kind {
	case otlp.MetricGauge, otlp.MetricSum:
		for _, p := range m.Numbers {
			if err := visit(p.Attrs); err != nil {
				return err
			}
		}
	case otlp.MetricHistogram:
		for _, p := range m.Histograms {
			if err := visit(p.Attrs); err != nil {
				return err
			}
		}
	case otlp.MetricExponentialHistogram:
		for _, p := range m.ExpHistograms {
			if err := visit(p.Attrs); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unsupported point kind %v", m.Kind)
	}
	return nil
}

// Use the admitted scalar and string-list metric attribute types. Quote both
// keys and strings so embedded separators cannot alias a different series.
func seriesKey(attrs map[string]any) (string, error) {
	var b []byte
	for _, key := range slices.Sorted(maps.Keys(attrs)) {
		b = strconv.AppendQuote(b, key)
		switch v := attrs[key].(type) {
		case string:
			b = strconv.AppendQuote(append(b, 's'), v)
		case bool:
			b = strconv.AppendBool(append(b, 'b'), v)
		case int:
			b = strconv.AppendInt(append(b, 'i'), int64(v), 10)
		case int64:
			b = strconv.AppendInt(append(b, 'i'), v, 10)
		case float64:
			b = strconv.AppendFloat(append(b, 'f'), v, 'g', -1, 64)
		case []string:
			b = append(b, '[')
			for _, item := range v {
				b = strconv.AppendQuote(b, item)
			}
			b = append(b, ']')
		default:
			return "", fmt.Errorf("unsupported attribute type %T for %q", v, key)
		}
		b = append(b, ';')
	}
	return string(b), nil
}
