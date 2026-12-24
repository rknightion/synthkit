// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

var errScopedVariableUnsupported = errors.New("unsupported scoped variable witness")

type variableTenantSelection uint8

const (
	variableTenantUnbound variableTenantSelection = iota
	variableTenantExact
	variableTenantSavedAll
)

// scopedLabelValues returns observed string options, not a Grafana result or a
// claim about a selected value. Empty evidence is not a saved or static option.
func (i observation) scopedLabelValues(c catalogue, ctx *queryContext, tenant string, choice variableTenantSelection) ([]string, error) {
	if tenant == "" {
		return nil, fmt.Errorf("scoped variable requires a declared tenant")
	}
	if ctx == nil {
		return nil, fmt.Errorf("scoped variable requires Grafana query context")
	}
	sel, key, err := scopedVariablePlan(c, ctx.wrapper)
	if err != nil {
		return nil, err
	}
	matchers := sel.matchers
	if slices.ContainsFunc(matchers, usesVariable) {
		matchers = slices.Clone(matchers)
		for j, m := range matchers {
			if !usesVariable(m) {
				continue
			}
			if m != (matcher{"tenant_id", "=~", "$tenant"}) {
				return nil, fmt.Errorf("%w: only an exact $tenant dependency can be bound", errScopedVariableUnsupported)
			}
			matchers[j] = matcher{"tenant_id", "=", tenant}
		}
		if err := i.bindScopedTenant(c, ctx, tenant, choice); err != nil {
			return nil, err
		}
	}
	return i.collectScopedOptions(sel.op, key, tenant, matchers)
}

// This admits one dependency from the same dashboard and data source. Even the
// pinned All wildcard is only a witness for the explicitly scoped tenant, not
// for other tenants or unlabelled points. Blank current values never bind it.
func (i observation) bindScopedTenant(c catalogue, ctx *queryContext, tenant string, choice variableTenantSelection) error {
	root := ctx.variables["tenant"]
	vs := obj(root["spec"])
	switch choice {
	case variableTenantExact:
		// A caller explicitly chose this tenant, not a blank saved selection.
	case variableTenantSavedAll:
		if vs["includeAll"] != true || obj(vs["current"])["value"] != "$__all" || vs["allValue"] != ".*" {
			return fmt.Errorf("%w: no pinned explicit All selection", errScopedVariableUnsupported)
		}
	default:
		return fmt.Errorf("%w: no explicit tenant selection", errScopedVariableUnsupported)
	}
	datasource := func(variable object) string {
		return text(obj(obj(obj(variable["spec"])["query"])["datasource"])["name"])
	}
	if name := datasource(root); name == "" || name != datasource(ctx.wrapper) {
		return fmt.Errorf("%w: tenant picker and query require the same data source", errScopedVariableUnsupported)
	}
	sel, key, err := scopedVariablePlan(c, root)
	if err != nil {
		return err
	}
	if key != "tenant_id" || slices.ContainsFunc(sel.matchers, usesVariable) {
		return fmt.Errorf("%w: tenant picker is not a static tenant_id query", errScopedVariableUnsupported)
	}
	got, err := i.collectScopedOptions(sel.op, key, tenant, sel.matchers)
	if err != nil {
		return err
	}
	if !slices.Equal(got, []string{tenant}) {
		return fmt.Errorf("%w: tenant picker did not observe the selected tenant", errScopedVariableUnsupported)
	}
	return nil
}

func scopedVariablePlan(c catalogue, variable object) (*queryExpr, string, error) {
	vs := obj(variable["spec"])
	q := obj(vs["query"])
	if variable["kind"] != "QueryVariable" || q["kind"] != "DataQuery" || q["version"] != "v0" ||
		q["group"] != "prometheus" || vs["regex"] != "" {
		return nil, "", fmt.Errorf("%w: not a plain Prometheus query variable", errScopedVariableUnsupported)
	}
	x, err := parseQuery("prometheus", text(obj(q["spec"])["query"]))
	if err != nil {
		return nil, "", err
	}
	if x.op != "label_values" {
		return nil, "", fmt.Errorf("%w: not label_values", errScopedVariableUnsupported)
	}
	sel, key := x.args[0], x.reads[0]
	spec, ok := c.prom[sel.op]
	if !ok || !sel.selector || sel.offset != "" || !slices.Contains(spec.keys, "tenant_id") {
		return nil, "", fmt.Errorf("%w: not a named tenant series without modifiers", errScopedVariableUnsupported)
	}
	known := func(label string) bool {
		return slices.ContainsFunc(spec.keys, func(attr string) bool {
			return unsafeLabel.ReplaceAllString(attr, "_") == label
		})
	}
	if !known(key) || slices.ContainsFunc(sel.matchers, func(m matcher) bool { return !known(m.key) }) {
		return nil, "", fmt.Errorf("%w: label is not a catalogued point attribute", errScopedVariableUnsupported)
	}
	return sel, key, nil
}

func usesVariable(m matcher) bool {
	return variablePattern.MatchString(m.value) || strings.Contains(m.value, "[[")
}

func (i observation) collectScopedOptions(metric, key, tenant string, matchers []matcher) ([]string, error) {
	matches := make([]func(map[string]string) bool, 0, len(matchers))
	for _, m := range matchers {
		switch m.op {
		case "=", "!=":
			matches = append(matches, func(row map[string]string) bool {
				value, present := row[m.key]
				return present && (value == m.value) == (m.op == "=")
			})
		case "=~", "!~":
			// Prometheus anchors the whole regex and uses dot-all by default.
			re, err := regexp.Compile("^(?s:" + m.value + ")$")
			if err != nil {
				return nil, err
			}
			matches = append(matches, func(row map[string]string) bool {
				value, present := row[m.key]
				return present && re.MatchString(value) == (m.op == "=~")
			})
		default:
			return nil, fmt.Errorf("%w: unknown matcher operator", errScopedVariableUnsupported)
		}
	}
	options := map[string]struct{}{}
points:
	for _, row := range i.points[metric] {
		value := row[key]
		if row["tenant_id"] != tenant || value == "" {
			continue
		}
		for _, match := range matches {
			if !match(row) {
				continue points
			}
		}
		options[value] = struct{}{}
	}
	return slices.Sorted(maps.Keys(options)), nil
}

func variableProbe(expr string) *queryContext {
	q := object{"kind": "DataQuery", "version": "v0", "group": "prometheus",
		"datasource": object{"name": "${datasource}"}, "spec": object{"query": expr}}
	v := object{"kind": "QueryVariable", "spec": object{"query": q, "regex": ""}}
	return &queryContext{query: q, wrapper: v}
}

func TestScopedVariableInvalidSelector(t *testing.T) {
	c := pinnedCatalogue(t)
	i := observation{points: map[string][]map[string]string{"graph2otel_collector_availability": {
		{"tenant_id": fixtureTenant, "io_m7kni_exporter_collector_name": "teams.network_topology"},
	}}}
	for _, tc := range []struct {
		name, query string
		unsupported bool
	}{
		{"bad-regex", `label_values(graph2otel_collector_availability{io_m7kni_exporter_collector_name=~"["}, io_m7kni_exporter_collector_name)`, false},
		{"not-a-selector", `label_values(sum(graph2otel_collector_availability), io_m7kni_exporter_collector_name)`, false},
		{"offset", `label_values(graph2otel_collector_availability offset 1m, io_m7kni_exporter_collector_name)`, true},
		{"unknown-metric", `label_values(unknown_metric, io_m7kni_exporter_collector_name)`, true},
		{"unknown-label", `label_values(graph2otel_collector_availability, unknown_label)`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := i.scopedLabelValues(c, variableProbe(tc.query), fixtureTenant, variableTenantUnbound)
			if len(got) != 0 || err == nil || errors.Is(err, errScopedVariableUnsupported) != tc.unsupported {
				t.Fatalf("invalid selector: values=%v error=%v, want no values and unsupported=%v", got, err, tc.unsupported)
			}
		})
	}
}

func TestScopedVariableNeedsSamePointAndTenant(t *testing.T) {
	c := pinnedCatalogue(t)
	ctx := variableProbe(`label_values(graph2otel_collector_availability{state=""}, io_m7kni_exporter_collector_name)`)
	for _, tc := range []struct {
		name string
		rows []map[string]string
		want []string
	}{
		{"absent", nil, nil},
		{"absent-is-not-equal-to-empty", []map[string]string{{"tenant_id": fixtureTenant, "io_m7kni_exporter_collector_name": "teams.network_topology"}}, nil},
		{"mixed-point", []map[string]string{{"tenant_id": fixtureTenant, "io_m7kni_exporter_collector_name": "teams.network_topology"}, {"tenant_id": fixtureTenant, "state": ""}}, nil},
		{"wrong-tenant", []map[string]string{{"tenant_id": "bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb", "state": "", "io_m7kni_exporter_collector_name": "teams.network_topology"}}, nil},
		{"missing-tenant", []map[string]string{{"state": "", "io_m7kni_exporter_collector_name": "teams.network_topology"}}, nil},
		{"exact-options", []map[string]string{
			{"tenant_id": fixtureTenant, "state": "", "io_m7kni_exporter_collector_name": "teams.sip_device_policy"},
			{"tenant_id": fixtureTenant, "state": "", "io_m7kni_exporter_collector_name": "teams.network_topology"},
			{"tenant_id": fixtureTenant, "state": "", "io_m7kni_exporter_collector_name": "teams.sip_device_policy"},
			{"tenant_id": fixtureTenant, "state": "covered", "io_m7kni_exporter_collector_name": "teams.pstn_gateways"},
			{"tenant_id": "bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb", "state": "", "io_m7kni_exporter_collector_name": "teams.pstn_gateways"},
			{"tenant_id": fixtureTenant, "state": "", "io_m7kni_exporter_collector_name": ""},
		}, []string{"teams.network_topology", "teams.sip_device_policy"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := observation{points: map[string][]map[string]string{"graph2otel_collector_availability": tc.rows}}
			got, err := i.scopedLabelValues(c, ctx, fixtureTenant, variableTenantUnbound)
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("values=%v error=%v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestScopedVariablePinnedSelections(t *testing.T) {
	boards := map[string]dashboard{}
	for _, b := range pinnedBoards {
		d, err := readDashboard(pinned(t, b.file, b.hash))
		if err != nil {
			t.Fatal(err)
		}
		boards[b.id] = d
	}
	c := pinnedCatalogue(t)
	const otherTenant = "bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb"
	availability := []map[string]string{
		{"tenant_id": fixtureTenant, "io_m7kni_exporter_collector_name": "teams.network_topology", "state": "healthy"},
		{"tenant_id": fixtureTenant, "io_m7kni_exporter_collector_name": "teams.pstn_gateways", "state": "covered"},
		{"tenant_id": fixtureTenant, "io_m7kni_exporter_collector_name": "teams.sip_device_policy"},
		{"tenant_id": otherTenant, "io_m7kni_exporter_collector_name": "teams.call_records", "state": "healthy"},
	}
	i := observation{points: map[string][]map[string]string{
		"graph2otel_collector_availability": availability,
		"teams_streams_total": {
			{"tenant_id": fixtureTenant, "site": "West"},
			{"tenant_id": fixtureTenant, "site": "North"},
			{"tenant_id": otherTenant, "site": "South"},
			{"site": "Unlabelled"},
		},
	}}
	main := boards["main"].contexts
	teams := boards["teams"].contexts
	check := func(ctx *queryContext, choice variableTenantSelection, want []string, unsupported bool) {
		t.Helper()
		if ctx == nil {
			t.Fatal("missing pinned query context")
		}
		got, err := i.scopedLabelValues(c, ctx, fixtureTenant, choice)
		if !slices.Equal(got, want) || unsupported && !errors.Is(err, errScopedVariableUnsupported) || !unsupported && err != nil {
			t.Errorf("selection %d: values=%v error=%v, want %v and unsupported=%v", choice, got, err, want, unsupported)
		}
	}
	check(teams["variable/tenant"], variableTenantUnbound, []string{fixtureTenant}, false)
	check(teams["variable/site"], variableTenantUnbound, []string{"North", "West"}, false)
	check(teams["variable/sites"], variableTenantSavedAll, []string{"North", "West"}, false)
	check(main["variable/has_m365"], variableTenantExact, []string{"teams.network_topology"}, false)
	check(main["variable/collector"], variableTenantUnbound, nil, true) // blank current is not All
	check(main["variable/collector"], variableTenantSavedAll, nil, true)
	check(main["panel-556/A"], variableTenantExact, nil, true) // blank device pivot is not a selection
	check(main["panel-557/B"], variableTenantExact, nil, true)

	// A wrongly scoped root option cannot bind the chain, even with usable downstream rows.
	i.points["graph2otel_collector_availability"] = availability[3:]
	check(teams["variable/sites"], variableTenantSavedAll, nil, true)
	// Same-tenant availability is not enough for the Teams root: its collector regex also matters.
	i.points["graph2otel_collector_availability"] = []map[string]string{{"tenant_id": fixtureTenant, "io_m7kni_exporter_collector_name": "entra.signin"}}
	check(teams["variable/sites"], variableTenantSavedAll, nil, true)
	i.points["graph2otel_collector_availability"] = availability
	root := obj(teams["variable/sites"].variables["tenant"]["spec"])
	root["allValue"] = "a^"
	check(teams["variable/sites"], variableTenantSavedAll, nil, true) // do not rewrite other custom All values
	root["allValue"] = ".*"
	obj(root["current"])["value"] = []any{"$__all"}
	check(teams["variable/sites"], variableTenantSavedAll, nil, true) // array is not the pinned scalar sentinel
	obj(root["current"])["value"] = "$__all"
	obj(obj(root["query"])["datasource"])["name"] = "different-source"
	check(teams["variable/sites"], variableTenantSavedAll, nil, true)

	delete(i.points, "teams_streams_total")
	check(teams["variable/site"], variableTenantUnbound, nil, false) // saved Any and static Any are not emitted sites
}

func TestScopedVariableNativeSample(t *testing.T) {
	raw, err := os.ReadFile("../../e2e/fixtures/graph2otel-coverage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := runner.Catalog()
	bp, err := blueprint.Load(raw, reg)
	if err != nil {
		t.Fatal(err)
	}
	metrics := otlp.NewMetrics("", "", "", true)
	metrics.Capture = true
	run := runner.New(runner.Sinks{OTLPMetrics: metrics}, reg, runner.Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := run.RunOnce(ctx, time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	// This probe query is not a pinned dashboard query. Availability and stream
	// metrics must not be inferred from the expected-interval gauge.
	const instrument = "graph2otel.collector.expected_interval"
	probe := variableProbe(`label_values(graph2otel_collector_expected_interval_seconds{io_m7kni_exporter_collector_name="teams.network_topology"}, io_m7kni_exporter_collector_name)`)
	c := pinnedCatalogue(t)
	check := func(frames []otlp.MetricResource, want []string) {
		t.Helper()
		i, err := observed(c, fixtureTenant, frames, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := i.scopedLabelValues(c, probe, fixtureTenant, variableTenantUnbound)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("native emitted options=%v error=%v, want %v", got, err, want)
		}
	}
	frames := metrics.Captured()
	check(frames, []string{"teams.network_topology"})
	check(withoutMetric(frames, instrument), nil)
}
