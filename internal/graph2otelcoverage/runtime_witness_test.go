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
	exponential map[string][]map[string]string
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
	// A native stream site does not certify the two query-derived site pickers.
	// The pinned unknown-concealment query similarly needs negative presence,
	// not just both positive inputs. Keep these exact obligations pending.
	switch r.id {
	case "dashboard/teams/variable/site/metric/teams.streams", "dashboard/teams/variable/sites/metric/teams.streams":
		return false, nil
	}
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
	case "first_over_time", "min_over_time", "max_over_time":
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
	// Prepare each static matcher once per selector, not once per observation.
	// The bounded voice fixture has many points in sparse conditional branches.
	matches := inputMatchers{context: r.context, prepared: map[matcher]func(string) bool{}}
	if sel.op == "stream" {
		// Pipeline stages mutate labels. Reset the selector's scratch map for
		// every candidate so a previous record cannot supply missing fields.
		labels := make(map[string]string)
		for _, row := range i.records[r.signal.name] {
			if !matches.all(sel.matchers, row.indexed) {
				continue
			}
			clear(labels)
			maps.Copy(labels, row.indexed)
			maps.Copy(labels, row.metadata)
			if matches.stages(sel.stages, labels) && hasFields(labels, keys) {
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
		if hasFields(labels, keys) && matches.all(sel.matchers, labels) {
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

type inputMatchers struct {
	context  *queryContext
	prepared map[matcher]func(string) bool
}

func (in inputMatchers) all(matchers []matcher, labels map[string]string) bool {
	for _, m := range matchers {
		yes, known := in.match(m, labels)
		if !known || !yes {
			return false
		}
	}
	return true
}

var variablePattern = regexp.MustCompile(`\$(?:\{[^}]+\}|[a-zA-Z_][a-zA-Z_0-9]*)`)

// A bound query only accepts the chosen literal on its corresponding field.
// Unbound legacy queries may still use a saved explicit All regex.
func matcherValue(m matcher, c *queryContext) (string, bool) {
	v := m.value
	ref := variablePattern.FindString(v)
	if ref == "" {
		return v, true
	}
	if c != nil && c.literals != nil {
		name := strings.TrimPrefix(ref, "$")
		value := c.literals[name]
		if v != ref || value == "" {
			return "", false
		}
		if m.op == "=~" && (name == "tenant" && m.key == "tenant_id" || name == "sites" && m.key == "site" || name == "collector" && m.key == collectorLabel) {
			return regexp.QuoteMeta(value), true
		}
		return value, m.op == "=" && textFields[m.key] == name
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

func (in inputMatchers) match(m matcher, labels map[string]string) (bool, bool) {
	actual, present := labels[m.key]
	// A missing field is never positive evidence, even for a negative matcher.
	if !present {
		return false, false
	}
	pred, prepared := in.prepared[m]
	if !prepared {
		pred = prepareMatcher(m, in.context)
		in.prepared[m] = pred
	}
	return pred != nil && pred(actual), pred != nil
}

func prepareMatcher(m matcher, c *queryContext) func(string) bool {
	value, known := matcherValue(m, c)
	if !known {
		return nil
	}
	switch m.op {
	case "=":
		return func(actual string) bool { return actual == value }
	case "!=":
		return func(actual string) bool { return actual != value }
	case "=~", "!~":
		re, err := regexp.Compile("^(?:" + value + ")$")
		if err != nil {
			return nil
		}
		return func(actual string) bool { return re.MatchString(actual) == (m.op == "=~") }
	}
	return nil
}

func (in inputMatchers) filter(f *labelFilter, labels map[string]string) (bool, bool) {
	if f.op == "" {
		return in.match(f.match, labels)
	}
	a, ka := in.filter(f.args[0], labels)
	b, kb := in.filter(f.args[1], labels)
	if !ka || !kb {
		return false, false
	} // both named operands must be witnessed
	if f.op == "or" {
		return a || b, true
	}
	return a && b, true
}

func (in inputMatchers) stages(stages []logStage, labels map[string]string) bool {
	for _, st := range stages {
		switch st.op {
		case "filter":
			matched, known := in.filter(st.filter, labels)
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
				case in.textGate(f, labels):
					labels[f.dest] = "yes"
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

// Only the spelling of a projected key is shared across samples. Conflicts
// and values are checked on each individual point or record.
type labelProjector map[string]string

func (names labelProjector) project(attrs map[string]any, keys []string, out map[string]string) error {
	seen := make(map[string]bool, len(attrs))
	for _, key := range keys {
		label, ok := names[key]
		if !ok {
			label = unsafeLabel.ReplaceAllString(key, "_")
			names[key] = label
		}
		if seen[label] {
			return fmt.Errorf("conflicting projected attribute %q", label)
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
	return nil
}

const exponentialHistogramKind = "exponential_histogram"

// The pinned graph2otel provider overrides only these instruments. The
// catalogue calls both histogram encodings "histogram".
func graphActivityExponential(name string) bool {
	return name == "entra.graph_activity.request.duration" || name == "entra.graph_activity.response.size"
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
	case otlp.MetricExponentialHistogram:
		if graphActivityExponential(m.Name) && m.Temporality == otlp.TemporalityCumulative {
			return exponentialHistogramKind, nil
		}
	}
	return "", fmt.Errorf("%s: unsupported metric kind or temporality", m.Name)
}
