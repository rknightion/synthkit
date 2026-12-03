// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	mainSubnetCoverageID = "dashboard/main/panel-376/A/metric/teams.network_subnet.csv_coverage"
	mainGatewayCountID   = "dashboard/main/panel-377/A/metric/teams.pstn_gateway.count"
	mainTenantSeries     = "graph2otel_collector_availability"
)

// fixtureWitness selects one declared fixture tenant. Only the two pinned Main
// network queries opt in; an unsupported form at either site must not fall back
// to the general selector witness (which can match literals or a saved All).
func (i observation) fixtureWitness(c catalogue, tenant string) func(requirement) (bool, error) {
	return func(r requirement) (bool, error) {
		switch r.id {
		case mainSubnetCoverageID:
			return i.mainNetworkInput(c, r, tenant, "coverage")
		case mainGatewayCountID:
			return i.mainNetworkInput(c, r, tenant, "enabled")
		default:
			return i.witness(r)
		}
	}
}

// Prove input rows only: one unmodified instant vector under sum by. Grafana's
// range query mode does not make this a range-vector expression. No query
// execution, aggregation, lookback or visibility of a result is inferred.
func (i observation) mainNetworkInput(c catalogue, r requirement, tenant, dimension string) (bool, error) {
	x, ctx := r.expr, r.context
	if tenant == "" || ctx == nil || x == nil || x.op != "sum" || len(x.args) != 1 || len(r.selectors) != 1 ||
		len(x.by) != 2 || !slices.Contains(x.by, "tenant_id") || !slices.Contains(x.by, dimension) {
		return false, nil
	}
	sel := x.args[0]
	if sel != r.selectors[0] || !sel.selector || sel.typ != vector || sel.offset != "" || sel.window != "" ||
		!slices.Equal(sel.matchers, []matcher{{"tenant_id", "=~", "$tenant"}}) {
		return false, nil
	}
	target := obj(ctx.wrapper["spec"])
	picker := ctx.variables["tenant"]
	pickerSpec := obj(picker["spec"])
	source := text(obj(ctx.query["datasource"])["name"])
	targetSource := obj(target["datasource"])
	if ctx.wrapper["kind"] != "PanelQuery" || target["hidden"] != false || pickerSpec["hide"] != "dontHide" ||
		source == "" || targetSource["type"] != "prometheus" || targetSource["uid"] != source ||
		obj(obj(pickerSpec["query"])["datasource"])["name"] != source {
		return false, nil
	}
	root, key, err := scopedVariablePlan(c, picker)
	if errors.Is(err, errScopedVariableUnsupported) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if root.op != mainTenantSeries || root.typ != vector || root.window != "" || key != "tenant_id" || len(root.matchers) != 0 {
		return false, nil
	}
	// The saved Main value is blank. This is an explicit singleton choice,
	// allowed only if the independent availability instrument supplies it.
	options, err := i.collectScopedOptions(root.op, key, tenant, nil)
	if err != nil || !slices.Equal(options, []string{tenant}) {
		return false, err
	}
	for _, row := range i.points[sel.op] {
		if row["tenant_id"] == tenant && row[dimension] != "" {
			return true, nil
		}
	}
	return false, nil
}

func TestMainNetworkWitnessRejectsUnsupportedInputs(t *testing.T) {
	c := pinnedCatalogue(t)
	var pinned requirement
	for _, r := range pinnedRequirements(t) {
		if r.id == mainSubnetCoverageID {
			pinned = r
			break
		}
	}
	if pinned.context == nil {
		t.Fatal("missing pinned Main subnet query")
	}
	series := pinned.selectors[0].op
	i := observation{points: map[string][]map[string]string{
		mainTenantSeries: {{"tenant_id": fixtureTenant}},
		series:           {{"tenant_id": fixtureTenant, "coverage": "covered"}},
	}}
	witness := i.fixtureWitness(c, fixtureTenant)
	if ok, err := witness(pinned); !ok || err != nil {
		t.Fatalf("valid input did not witness the pinned query: %t, %v", ok, err)
	}
	const selector = `sum by (tenant_id, coverage) (teams_network_subnet_csv_coverage{tenant_id=~"$tenant"})`
	for _, tc := range []struct{ name, expr string }{
		{"hidden target", selector},
		{"literal wildcard", strings.Replace(selector, `$tenant`, `.*`, 1)},
		{"literal tenant", strings.Replace(selector, `$tenant`, fixtureTenant, 1)},
		{"vector join", selector + ` + on(tenant_id) group_left graph2otel_collector_availability`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reqs, err := queryRequirements("main", dashboardQuery{site: "panel-376/A", lang: "prometheus", expr: tc.expr}, c)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range reqs {
				if r.id != pinned.id {
					continue
				}
				ctx := *pinned.context
				if tc.name == "hidden target" {
					ctx.wrapper = maps.Clone(ctx.wrapper)
					spec := maps.Clone(obj(ctx.wrapper["spec"]))
					spec["hidden"] = true
					ctx.wrapper["spec"] = spec
				}
				r.context = &ctx
				if ok, err := witness(r); ok || err != nil {
					t.Fatalf("unsupported input must remain pending: witnessed=%t, error=%v", ok, err)
				}
				return
			}
			t.Fatal("mutation dropped the requirement")
		})
	}
}

func checkMainNetworkRemovals(t *testing.T, c catalogue, pending fs.FS, reqs []requirement, baseline func(requirement) (bool, error), frames []otlp.MetricResource) {
	t.Helper()
	// Revalidate the selected native inputs, without rebuilding the rest of the
	// 72-hour capture for each removal. Other witnesses keep their baseline inputs.
	var metrics []otlp.MetricResource
	for _, frame := range frames {
		var selected []otlp.Metric
		for _, m := range frame.Metrics {
			switch m.Name {
			case "graph2otel.collector.availability", "teams.network_subnet.csv_coverage", "teams.pstn_gateway.count":
				selected = append(selected, m)
			}
		}
		if len(selected) != 0 {
			frame.Metrics = selected
			metrics = append(metrics, frame)
		}
	}
	for _, tc := range []struct {
		metric string
		want   []string
	}{
		{"graph2otel.collector.availability", []string{mainSubnetCoverageID, mainGatewayCountID}},
		{"teams.network_subnet.csv_coverage", []string{mainSubnetCoverageID}},
		{"teams.pstn_gateway.count", []string{mainGatewayCountID}},
	} {
		t.Run("actual_emitted_network_input_removal/"+tc.metric, func(t *testing.T) {
			without, err := observed(c, fixtureTenant, withoutMetric(metrics, tc.metric), nil)
			if err != nil {
				t.Fatal(err)
			}
			witness := without.fixtureWitness(c, fixtureTenant)
			problems := checkPending(pending, reqs, func(r requirement) (bool, error) {
				switch r.id {
				case mainSubnetCoverageID, mainGatewayCountID:
					return witness(r)
				default:
					return baseline(r)
				}
			})
			if len(problems) != len(tc.want) {
				t.Fatalf("network requirements after removing %s: got %v, want %v", tc.metric, problems, tc.want)
			}
			for n, id := range tc.want {
				msg := problems[n].Error()
				if !strings.HasPrefix(msg, id+" (") || !strings.HasSuffix(msg, ": uncovered and not pending in teams-network.json") {
					t.Fatal(msg)
				}
				t.Logf("removal correctly failed: %s", msg)
			}
		})
	}
}
