// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type observation struct {
	catalogue   inventory
	points      map[string][]map[string]string
	records     map[string][]logRow
	concealment [2][]map[string]string // actual 0 and 1 gauge points, not just the series name
}

type logRow struct {
	indexed, metadata map[string]string
}

func (i observation) witness(r requirement) (bool, error) {
	if r.expr == nil {
		return i.catalogue.catalogueWitness(r)
	}
	if r.context == nil {
		return false, fmt.Errorf("missing Grafana query context")
	}
	if len(r.selectors) == 0 {
		return false, fmt.Errorf("dashboard requirement has no selectors")
	}
	plans := map[*queryExpr]selectorNeed{}
	if err := planInputs(r.expr, nil, false, plans); err != nil {
		return false, err
	}
	for _, sel := range r.selectors {
		need, ok := plans[sel]
		if !ok {
			return false, fmt.Errorf("requirement selector absent from expression")
		}
		if need.unresolved || !i.selector(r, sel, need.keys) {
			return false, nil
		}
	}
	// The pinned unknown-concealment query uses `unless`: proving both inputs
	// exist does not prove absence of the report gauge in scope. This capture
	// has no witness for per-export negative presence; retain both obligations.
	return !strings.HasPrefix(r.id, "dashboard/teams/panel-112/C/"), nil
}

type selectorNeed struct {
	keys       []string
	unresolved bool
}

// Plan the positive evidence required of each input, not the result of the
// expression. In particular this does not evaluate vector matches, timestamps,
// lookback, range operators, numeric predicates, or a dashboard's selected pane.
func planInputs(x *queryExpr, required []string, unresolved bool, out map[*queryExpr]selectorNeed) error {
	if x.selector {
		if x.op == "stream" {
			for _, st := range x.stages {
				switch st.op {
				case "filter":
					if err := validateFilter(st.filter); err != nil {
						return err
					}
				case "keep", "drop", "label_format", "unwrap":
				default:
					return fmt.Errorf("unhandled pipeline stage %s", st.op)
				}
			}
		} else if x.typ != vector && x.typ != matrix {
			return fmt.Errorf("unhandled metric selector type %c", x.typ)
		}
		out[x] = selectorNeed{required, unresolved}
		return nil
	}
	if x.typ == scalar && len(x.args) == 0 || x.typ == quoted && len(x.args) == 0 {
		return nil
	}
	walk := func(arg *queryExpr, keys []string, blocked bool) error {
		return planInputs(arg, keys, unresolved || blocked, out)
	}
	plus := func(a, b []string) []string { return append(slices.Clone(a), b...) }
	if precedence[x.op] != 0 {
		if len(x.args) != 2 {
			return fmt.Errorf("unhandled binary structure %s", x.op)
		}
		// The left contributes the output labels except for or/group_right.
		// on() is an input obligation on both vectors, not a join result proof.
		for side, arg := range x.args {
			keys := x.on
			if (x.grouping == "group_left" && side == 1) || (x.grouping == "group_right" && side == 0) {
				keys = plus(keys, x.include)
			}
			output := side == 0 && x.args[0].typ == vector && x.grouping != "group_right" || side == 1 && (x.op == "or" || x.grouping == "group_right" || x.args[0].typ == scalar)
			if output && arg.typ == vector {
				keys = plus(keys, required)
			}
			// A one-to-one matching comparison/arithmetic operation projects onto on keys.
			lost := false
			if output && precedence[x.op] >= 3 && x.on != nil && x.grouping == "" {
				for _, k := range required {
					if !slices.Contains(x.on, k) {
						lost = true
					}
				}
			}
			if err := walk(arg, keys, lost); err != nil {
				return err
			}
		}
		return nil
	}
	var keys []string
	var blocked bool
	switch x.op {
	case "sum", "min", "max", "avg", "count", "topk":
		if x.op == "topk" {
			keys = plus(required, x.by)
		} else {
			keys = x.by
			for _, k := range required {
				if !slices.Contains(x.by, k) {
					blocked = true
				}
			}
		}
	case "min_over_time", "max_over_time":
		keys = required
		if x.by != nil {
			keys = x.by
			for _, k := range required {
				if !slices.Contains(x.by, k) {
					blocked = true
				}
			}
		}
	case "label_values":
		keys = plus(required, x.reads)
	case "label_join", "label_replace":
		keys = slices.Clone(required)
		for _, dest := range x.writes {
			if slices.Contains(keys, dest) {
				// The name is known, but a later consumer needs a proven derived label.
				blocked = true
			}
		}
		keys = plus(keys, x.reads)
	case "histogram_quantile":
		keys = plus(required, []string{"le"})
		blocked = slices.Contains(required, "le")
	case "increase", "rate", "round", "timestamp", "time", "year", "month", "day_of_month", "count_over_time":
		keys = required
	default:
		return fmt.Errorf("unhandled dashboard expression %q", x.op)
	}
	for _, arg := range x.args {
		if err := walk(arg, keys, blocked); err != nil {
			return err
		}
	}
	return nil
}

func validateFilter(f *labelFilter) error {
	if f == nil {
		return fmt.Errorf("missing label filter")
	}
	switch f.op {
	case "":
		if f.match.key == "" {
			return fmt.Errorf("missing label matcher")
		}
	case "or", "and":
		if len(f.args) != 2 {
			return fmt.Errorf("missing binary filter operand")
		}
		for _, arg := range f.args {
			if err := validateFilter(arg); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unhandled label filter %q", f.op)
	}
	return nil
}

func (i observation) selector(r requirement, sel *queryExpr, keys []string) bool {
	if sel.op == "stream" {
		for _, row := range i.records[r.signal.name] {
			if !matchAll(sel.matchers, row.indexed, r.context) {
				continue
			}
			labels := maps.Clone(row.indexed)
			maps.Copy(labels, row.metadata)
			if witnessStages(sel.stages, labels, r.context) && hasFields(labels, keys) {
				return true
			}
		}
		return false
	}
	rows := i.points[sel.op]
	// The pinned report concealment query has distinct visible and concealed
	// branches. Require a matching native reading for each; do not infer one
	// from the other or evaluate the aggregate.
	switch r.id {
	case "dashboard/teams/panel-112/A/metric/m365.teams_usage.names_concealed":
		rows = i.concealment[1]
	case "dashboard/teams/panel-112/B/metric/m365.teams_usage.names_concealed":
		rows = i.concealment[0]
	}
	for _, labels := range rows {
		if hasFields(labels, keys) && matchAll(sel.matchers, labels, r.context) {
			return true
		}
	}
	return false
}

func hasFields(labels map[string]string, keys []string) bool {
	for _, k := range keys {
		if _, ok := labels[k]; !ok {
			return false
		}
	}
	return true
}

func matchAll(matchers []matcher, labels map[string]string, c *queryContext) bool {
	for _, m := range matchers {
		yes, known := matchInput(m, labels, c)
		if !known || !yes {
			return false
		}
	}
	return true
}

var variablePattern = regexp.MustCompile(`\$(?:\{[^}]+\}|[a-zA-Z_][a-zA-Z_0-9]*)`)

// Only the explicit All regex in the pinned current selection is resolved here.
// Query-derived selections, pivots and formatted/compound macros are unknown, not wildcard matches.
func matcherValue(m matcher, c *queryContext) (string, bool) {
	v := m.value
	ref := variablePattern.FindString(v)
	if ref == "" {
		return v, true
	}
	if v != ref || strings.HasPrefix(v, "${") || c == nil || m.op != "=~" && m.op != "!~" {
		return "", false
	}
	vs := obj(c.variables[v[1:]]["spec"])
	if vs["includeAll"] != true || obj(vs["current"])["value"] != "$__all" {
		return "", false
	}
	all := text(vs["allValue"])
	return all, all != "" && variablePattern.FindString(all) == ""
}

func matchInput(m matcher, labels map[string]string, c *queryContext) (bool, bool) {
	value, known := matcherValue(m, c)
	actual, present := labels[m.key]
	// Even when the backend would match a missing field as empty, it is not positive
	// evidence that the intended named field was emitted on this point or record.
	if !known || !present {
		return false, false
	}
	switch m.op {
	case "=":
		return actual == value, true
	case "!=":
		return actual != value, true
	case "=~", "!~":
		re, err := regexp.Compile("^(?:" + value + ")$")
		if err != nil {
			return false, false
		}
		return re.MatchString(actual) == (m.op == "=~"), true
	}
	return false, false
}

func witnessFilter(f *labelFilter, labels map[string]string, c *queryContext) (bool, bool) {
	if f.op == "" {
		return matchInput(f.match, labels, c)
	}
	a, ka := witnessFilter(f.args[0], labels, c)
	b, kb := witnessFilter(f.args[1], labels, c)
	if !ka || !kb {
		return false, false
	} // both named operands must be witnessed
	if f.op == "or" {
		return a || b, true
	}
	return a && b, true
}

func witnessStages(stages []logStage, labels map[string]string, c *queryContext) bool {
	for _, st := range stages {
		switch st.op {
		case "filter":
			matched, known := witnessFilter(st.filter, labels, c)
			if !known || !matched {
				return false
			}
		case "keep":
			if !hasFields(labels, st.keys) {
				return false
			}
			for k := range labels {
				if !slices.Contains(st.keys, k) {
					delete(labels, k)
				}
			}
		case "drop":
			// Removing a label is legal even if the label is absent.
			for _, k := range st.keys {
				delete(labels, k)
			}
		case "unwrap":
			if !hasFields(labels, st.keys) {
				return false
			}
			v, err := strconv.ParseFloat(labels[st.keys[0]], 64)
			if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
				return false
			}
			delete(labels, st.keys[0]) // the sample value is not a witnessed output label
		case "label_format":
			for _, f := range st.formats {
				if !hasFields(labels, f.sources) {
					return false
				}
				switch {
				case f.rename:
					v := labels[f.value]
					delete(labels, f.value)
					labels[f.dest] = v
				case !strings.Contains(f.value, "{{") && variablePattern.FindString(f.value) == "":
					labels[f.dest] = f.value
				default:
					// The parsed reads identify the inputs, but an unevaluated
					// template might error or change labels used later in the query.
					return false
				}
			}
		}
	}
	return true
}

var unsafeLabel = regexp.MustCompile(`[^a-zA-Z0-9_]`)

func projectLabels(attrs map[string]any) (map[string]string, error) {
	out := make(map[string]string, len(attrs))
	seen := make(map[string]bool, len(attrs))
	for _, key := range slices.Sorted(maps.Keys(attrs)) {
		label := unsafeLabel.ReplaceAllString(key, "_")
		if seen[label] {
			return nil, fmt.Errorf("conflicting projected attribute %q", label)
		}
		seen[label] = true
		switch v := attrs[key].(type) {
		case string:
			out[label] = v
		case bool:
			out[label] = strconv.FormatBool(v)
		case int, int32, int64, uint, uint32, uint64, float32, float64:
			out[label] = fmt.Sprint(v)
			// Array/map attributes may be retained in the catalogue but their backend
			// value representation cannot be assumed here.
		}
	}
	return out, nil
}

func metricKind(m otlp.Metric) (string, error) {
	switch m.Kind {
	case otlp.MetricGauge:
		return "gauge", nil
	case otlp.MetricSum:
		if m.Monotonic && m.Temporality == otlp.TemporalityCumulative {
			return "sum", nil
		}
	case otlp.MetricHistogram:
		if m.Temporality == otlp.TemporalityCumulative {
			return "histogram", nil
		}
	}
	return "", fmt.Errorf("%s: unsupported metric kind or temporality", m.Name)
}
