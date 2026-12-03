// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

type dashboardQuery struct {
	site, title, lang, expr string
}

type dashboard struct {
	panels                          int
	targets, variables, annotations []dashboardQuery
	contexts                        map[string]*queryContext
}

type object = map[string]any

func obj(v any) object  { out, _ := v.(object); return out }
func text(v any) string { out, _ := v.(string); return out }
func array(v any) []any { out, _ := v.([]any); return out }

func readDashboard(data []byte) (dashboard, error) {
	root, err := strictJSON(data)
	if err != nil {
		return dashboard{}, err
	}
	spec := obj(obj(root)["spec"])
	if obj(root)["kind"] != "Dashboard" || obj(root)["apiVersion"] != "dashboard.grafana.app/v2" || spec == nil {
		return dashboard{}, fmt.Errorf("expected a Grafana v2 dashboard")
	}
	elements := obj(spec["elements"])
	if len(elements) == 0 || array(spec["variables"]) == nil || array(spec["annotations"]) == nil {
		return dashboard{}, fmt.Errorf("missing panels, variable list or annotation list")
	}
	// Keep the full v2 variable definitions, including raw query configuration,
	// interpolation modes, selected/default and All values, and static options.
	variables := map[string]object{}
	for _, raw := range array(spec["variables"]) {
		v := obj(raw)
		name := text(obj(v["spec"])["name"])
		if name == "" || variables[name] != nil {
			return dashboard{}, fmt.Errorf("missing or duplicated variable name %q", name)
		}
		variables[name] = v
	}
	out := dashboard{contexts: map[string]*queryContext{}}
	seen := map[string]bool{}
	add := func(list *[]dashboardQuery, raw any, wrapper, options object, site, title string) error {
		q := obj(raw)
		s := obj(q["spec"])
		if q["kind"] != "DataQuery" || q["version"] != "v0" || s == nil {
			return fmt.Errorf("%s (%s): expected DataQuery v0", site, title)
		}
		lang := text(q["group"])
		var field string
		switch {
		case lang == "prometheus" && strings.HasPrefix(site, "variable/"):
			field = "query"
		case lang == "prometheus" || lang == "loki":
			field = "expr"
		default:
			return fmt.Errorf("%s (%s): unsupported data query language %q", site, title, lang)
		}
		expr := text(s[field])
		if strings.TrimSpace(expr) == "" || (field == "query" && s["expr"] != nil) || (field == "expr" && s["query"] != nil) {
			return fmt.Errorf("%s (%s): missing or ambiguous %s", site, title, field)
		}
		if seen[site] {
			return fmt.Errorf("duplicate query site %s", site)
		}
		ctx := &queryContext{query: q, wrapper: wrapper, queryOptions: options, timeSettings: obj(spec["timeSettings"]), variables: variables}
		switch {
		case field == "query": // Grafana's label_values metadata query is neither instant nor range.
		case lang == "prometheus":
			instant, iok := s["instant"].(bool)
			rangeQuery, rok := s["range"].(bool)
			if !iok || !rok || !instant && !rangeQuery {
				return fmt.Errorf("%s (%s): unsupported Prometheus query mode", site, title)
			}
			ctx.instant, ctx.rangeQuery = instant, rangeQuery
		case lang == "loki":
			ctx.instant, ctx.rangeQuery = s["queryType"] == "instant", s["queryType"] == "range"
			if !ctx.instant && !ctx.rangeQuery {
				return fmt.Errorf("%s (%s): unsupported Loki query mode", site, title)
			}
		}
		seen[site] = true
		out.contexts[site] = ctx
		*list = append(*list, dashboardQuery{site, title, lang, expr})
		return nil
	}
	for _, key := range slices.Sorted(maps.Keys(elements)) {
		p := obj(elements[key])
		ps := obj(p["spec"])
		title := text(ps["title"])
		group := obj(ps["data"])
		gs := obj(group["spec"])
		queries := array(gs["queries"])
		if p["kind"] != "Panel" || group["kind"] != "QueryGroup" || queries == nil || title == "" {
			return dashboard{}, fmt.Errorf("%s: invalid panel or query group", key)
		}
		out.panels++
		for _, raw := range queries {
			target := obj(raw)
			qs := obj(target["spec"])
			ref := text(qs["refId"])
			if target["kind"] != "PanelQuery" || ref == "" || text(obj(obj(qs["query"])["spec"])["refId"]) != ref {
				return dashboard{}, fmt.Errorf("%s (%s): invalid panel query reference", key, title)
			}
			if err := add(&out.targets, qs["query"], target, obj(gs["queryOptions"]), key+"/"+ref, title); err != nil {
				return dashboard{}, err
			}
		}
	}
	for _, raw := range array(spec["variables"]) {
		v := obj(raw)
		vs := obj(v["spec"])
		name := text(vs["name"])
		switch v["kind"] {
		case "QueryVariable":
			if name == "" {
				return dashboard{}, fmt.Errorf("unnamed query variable")
			}
			if err := add(&out.variables, vs["query"], v, nil, "variable/"+name, name); err != nil {
				return dashboard{}, err
			}
		case "DatasourceVariable", "TextVariable", "CustomVariable":
			// These types have no backend query. A nested DataQuery still trips the census below.
		default:
			return dashboard{}, fmt.Errorf("variable %q: unsupported Grafana variable type", name)
		}
	}
	for i, raw := range array(spec["annotations"]) {
		a := obj(raw)
		as := obj(a["spec"])
		if a["kind"] != "AnnotationQuery" {
			return dashboard{}, fmt.Errorf("annotation %d: unsupported kind", i)
		}
		if err := add(&out.annotations, as["query"], a, nil, fmt.Sprintf("annotation/%d", i), text(as["name"])); err != nil {
			return dashboard{}, err
		}
	}
	// Independently census the entire file, including layouts, hidden targets and future locations.
	// The admitted paths above are disjoint and can only add real DataQuery objects.
	if got := countDataQueries(root); got != len(seen) {
		return dashboard{}, fmt.Errorf("%d DataQuery objects, %d at supported locations; an unhandled query is present", got, len(seen))
	}
	return out, nil
}

func countDataQueries(v any) int {
	var n int
	switch v := v.(type) {
	case object:
		if v["kind"] == "DataQuery" {
			n++
		}
		for _, child := range v {
			n += countDataQueries(child)
		}
	case []any:
		for _, child := range v {
			n += countDataQueries(child)
		}
	}
	return n
}

func strictJSON(data []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	out, err := jsonValue(d, 0)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing JSON at byte %d", d.InputOffset())
	}
	return out, nil
}

func jsonValue(d *json.Decoder, depth int) (any, error) {
	if depth > 128 {
		return nil, fmt.Errorf("JSON nesting exceeds limit")
	}
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		out := object{}
		for d.More() {
			name, err := d.Token()
			if err != nil {
				return nil, err
			}
			key := name.(string) // The JSON decoder requires a string object key.
			if _, exists := out[key]; exists {
				return nil, fmt.Errorf("duplicate JSON key at byte %d", d.InputOffset())
			}
			out[key], err = jsonValue(d, depth+1)
			if err != nil {
				return nil, err
			}
		}
		_, err := d.Token()
		return out, err
	case json.Delim('['):
		out := []any{}
		for d.More() {
			item, err := jsonValue(d, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, item)
		}
		_, err := d.Token()
		return out, err
	default:
		return token, nil
	}
}
