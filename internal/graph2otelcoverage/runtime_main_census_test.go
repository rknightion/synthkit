// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"errors"
	"io/fs"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	mainTeamsTotalID = "dashboard/main/panel-357/A/metric/m365.teams.total"
	mainTeamsTotal   = "m365.teams.total"
)

type mainCensusInputs struct {
	picker, totals []otlp.NumberPoint
	at, from, to   time.Time
}

func captureMainCensus(t *testing.T, frames []otlp.MetricResource, at time.Time) mainCensusInputs {
	t.Helper()
	i := mainCensusInputs{at: at, from: at.Add(-time.Second), to: at}
	for _, frame := range frames {
		for _, m := range frame.Metrics {
			var dst *[]otlp.NumberPoint
			var unit string
			switch m.Name {
			case "graph2otel.collector.availability":
				dst, unit = &i.picker, "{collector}"
			case mainTeamsTotal:
				dst, unit = &i.totals, "1"
			default:
				continue
			}
			if kind, err := metricKind(m); err != nil || kind != "gauge" || m.Unit != unit {
				t.Fatalf("%s: expected native gauge with unit %q, got %q/%q (%v)", m.Name, unit, kind, m.Unit, err)
			}
			for _, point := range m.Numbers {
				if point.Time.Equal(at) {
					*dst = append(*dst, point)
				}
			}
		}
	}
	return i
}

func (i mainCensusInputs) hasTenantOption(tenant string) bool {
	return tenant != "" && slices.ContainsFunc(i.picker, func(p otlp.NumberPoint) bool {
		return p.Time.Equal(i.at) && p.Start.IsZero() && p.Value == 1 && p.Attrs["tenant_id"] == tenant
	})
}

// Only Main 357/A may use this bounded evidence. An explicit literal tenant
// must be an observed option, never a saved selection, blank or wildcard.
// Native point times do not establish Prometheus lookback or aggregation.
func (i mainCensusInputs) witness(c catalogue, tenant string, option func(string) bool, fallback inputWitness) inputWitness {
	return func(r requirement) (bool, error) {
		if r.id != mainTeamsTotalID {
			return fallback(r)
		}
		ctx := r.context
		const expression = `avg by (tenant_id, visibility) (m365_teams_total_ratio{tenant_id=~"$tenant"})`
		if ctx == nil || !ctx.rangeQuery || ctx.instant || len(ctx.queryOptions) != 0 || obj(ctx.query["spec"])["expr"] != expression ||
			ctx.wrapper["kind"] != "PanelQuery" || obj(ctx.wrapper["spec"])["hidden"] != false {
			return false, nil
		}
		picker := ctx.variables["tenant"]
		pickerSpec := obj(picker["spec"])
		current := obj(pickerSpec["current"])
		if current["value"] != "" || current["text"] != "" {
			return false, nil
		}
		source := text(obj(ctx.query["datasource"])["name"])
		targetSource := obj(obj(ctx.wrapper["spec"])["datasource"])
		if source == "" || targetSource["type"] != "prometheus" || targetSource["uid"] != source ||
			pickerSpec["hide"] != "dontHide" || obj(obj(pickerSpec["query"])["datasource"])["name"] != source {
			return false, nil
		}
		root, key, err := scopedVariablePlan(c, picker)
		if errors.Is(err, errScopedVariableUnsupported) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if root.op != mainTenantSeries || root.typ != vector || root.window != "" || len(root.matchers) != 0 || key != "tenant_id" || tenant == "" || !option(tenant) {
			return false, nil
		}
		seen := map[string]bool{}
		for _, p := range i.totals {
			if p.Time.Before(i.from) || p.Time.After(i.to) || p.Attrs["tenant_id"] != tenant {
				continue
			}
			visibility, _ := p.Attrs["visibility"].(string)
			if !p.Time.Equal(i.at) || !p.Start.IsZero() || len(p.Attrs) != 2 || seen[visibility] || p.Value < 0 || math.IsInf(p.Value, 0) || p.Value != math.Trunc(p.Value) {
				return false, nil
			}
			seen[visibility] = true
		}
		return len(seen) == 3 && seen["hiddenMembership"] && seen["private"] && seen["public"], nil
	}
}

func checkMainCensusRemovals(t *testing.T, c catalogue, pending fs.FS, reqs []requirement, baseline inputWitness, captured mainCensusInputs, other queueInventoryInputs) {
	t.Helper()
	if !other.hasTenantOption(voiceTenant) || voiceTenant == fixtureTenant {
		t.Fatal("wrong-tenant control needs a different tenant with independently observed availability")
	}
	t.Logf("Main 357/A: selected fixture tenant from native availability at %s; census range [%s, %s]; other tenant option observed at %s", captured.at, captured.from, captured.to, other.pickerAt)
	for _, p := range captured.totals {
		t.Logf("native census gauge: time=%s start=%s visibility=%s value=%g", p.Time, p.Start, p.Attrs["visibility"], p.Value)
	}
	for _, name := range []string{"without_census_gauge", "without_picker_gauge", "other_observed_tenant", "outside_census_range"} {
		t.Run("main_teams_census/"+name, func(t *testing.T) {
			i, tenant := captured, fixtureTenant
			switch name {
			case "without_census_gauge":
				i.totals = nil
			case "without_picker_gauge":
				i.picker = nil
			case "other_observed_tenant":
				tenant = voiceTenant
			case "outside_census_range":
				i.from, i.to = i.from.Add(time.Minute), i.to.Add(time.Minute)
			}
			option := i.hasTenantOption
			if name == "other_observed_tenant" {
				// The other picker option comes from the independent queue
				// receiver capture. No availability or census point is relabelled.
				option = other.hasTenantOption
			}
			problems := checkPending(pending, reqs, i.witness(c, tenant, option, baseline))
			want := mainTeamsTotalID + " (Teams total): uncovered and not pending in m365-teams.json"
			if len(problems) != 1 || problems[0].Error() != want {
				t.Fatalf("want exactly %q, got %v", want, problems)
			}
			t.Log(problems[0])
		})
	}
}
