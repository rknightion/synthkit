// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

type queryContext struct {
	query, wrapper, timeSettings, queryOptions object
	variables                                  map[string]object
	literals                                   map[string]string
	instant, rangeQuery                        bool
}

type requirement struct {
	explained bool
	context   *queryContext
	id, title string
	signal    signalSpec
	expr      *queryExpr
	selectors []*queryExpr
}

func dashboardRequirements(board string, d dashboard, c catalogue) ([]requirement, error) {
	var out []requirement
	for _, group := range [][]dashboardQuery{d.targets, d.variables, d.annotations} {
		for _, q := range group {
			r, err := queryRequirements(board, q, c)
			if err != nil {
				return nil, fmt.Errorf("dashboard %s %s (%s): %w", board, q.site, q.title, err)
			}
			for i := range r {
				r[i].context = d.contexts[q.site]
			}
			out = append(out, r...)
		}
	}
	return out, nil
}

func queryRequirements(board string, q dashboardQuery, c catalogue) ([]requirement, error) {
	x, err := parseQuery(q.lang, q.expr)
	if err != nil {
		return nil, err
	}
	if (x.op == "label_values") != strings.HasPrefix(q.site, "variable/") {
		return nil, fmt.Errorf("query variable needs label_values in this dashboard dialect")
	}
	byID := map[string]requirement{}
	add := func(kind string, signal signalSpec, leaf *queryExpr) {
		id := fmt.Sprintf("dashboard/%s/%s/%s/%s", board, q.site, kind, signal.name)
		r := byID[id]
		r.id, r.title, r.signal, r.expr = id, q.title, signal, x
		r.selectors = append(r.selectors, leaf)
		byID[id] = r
	}
	var visit func(*queryExpr) error
	visit = func(x *queryExpr) error {
		if x.selector {
			if q.lang == "prometheus" {
				m, ok := c.prom[x.op]
				if !ok {
					return fmt.Errorf("uncatalogued series %s", x.op)
				}
				add("metric", m, x)
			} else {
				events, err := logEvents(x, c)
				if err != nil {
					return err
				}
				for _, l := range events {
					add("log", l, x)
				}
			}
		}
		for _, arg := range x.args {
			if err := visit(arg); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(x); err != nil {
		return nil, err
	}
	if len(byID) == 0 {
		return nil, fmt.Errorf("query has no scoped signal requirements")
	}
	var out []requirement
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		out = append(out, byID[id])
	}
	return out, nil
}

var eventName = regexp.MustCompile(`^[a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)+$`)
var escapedEventName = regexp.MustCompile(`^[a-z][a-z0-9_]*(?:\\\.[a-z][a-z0-9_]*)+$`)

func logEvents(x *queryExpr, c catalogue) ([]signalSpec, error) {
	var service bool
	var domain string
	for _, m := range x.matchers {
		switch m.key {
		case "service_name":
			if service || m.op != "=" || m.value != "graph2otel" {
				return nil, fmt.Errorf("unscoped log stream: expected the graph2otel service")
			}
			service = true
		case "graph2otel_event_domain":
			if domain != "" || m.op != "=" || m.value == "" {
				return nil, fmt.Errorf("unsupported stream domain matcher")
			}
			domain = m.value
		default:
			return nil, fmt.Errorf("unsupported stream label %s", m.key)
		}
	}
	if !service || len(x.stages) == 0 || x.stages[0].filter == nil || x.stages[0].filter.match.key != "event_name" {
		return nil, fmt.Errorf("unscoped log stream: first filter must positively select event_name")
	}
	m := x.stages[0].filter.match
	var names []string
	switch m.op {
	case "=":
		if !eventName.MatchString(m.value) {
			return nil, fmt.Errorf("invalid literal event name")
		}
		names = []string{m.value}
	case "=~":
		if !strings.HasPrefix(m.value, "^(") || !strings.HasSuffix(m.value, ")$") {
			return nil, fmt.Errorf("event regex is not an anchored literal list")
		}
		for _, escaped := range strings.Split(m.value[2:len(m.value)-2], "|") {
			if !escapedEventName.MatchString(escaped) {
				return nil, fmt.Errorf("event regex is not an anchored literal list")
			}
			names = append(names, strings.ReplaceAll(escaped, `\.`, "."))
		}
	default:
		return nil, fmt.Errorf("event_name filter must positively select explicit events")
	}
	if !distinct(names) {
		return nil, fmt.Errorf("duplicate event names")
	}
	var out []signalSpec
	for _, name := range names {
		l, ok := c.logs[name]
		if !ok {
			return nil, fmt.Errorf("uncatalogued event %s", name)
		}
		if domain != "" && domain != l.domain {
			return nil, fmt.Errorf("conflicting stream domain for %s", name)
		}
		out = append(out, l)
	}
	return out, nil
}
