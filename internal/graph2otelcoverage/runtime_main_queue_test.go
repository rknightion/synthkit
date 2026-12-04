// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"errors"
	"io/fs"
	"slices"
	"testing"
	"time"

	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
)

const mainQueueCountID = "dashboard/main/panel-375/A/metric/teams.call_queue.count"

type queueInventoryInputs struct {
	picker, queues     []*metricspb.NumberDataPoint
	pickerAt, from, to time.Time
}

func captureMainQueueInventory(t *testing.T) queueInventoryInputs {
	t.Helper()
	start := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	const interval = 6 * time.Minute
	frames := checkRegisteredTeamsStandingGaugeCadence(t, start, []teamsCadenceTick{
		{after: 0, polls: 1},
		{after: interval, polls: 1},
	})
	at := start.Add(interval)
	i := queueInventoryInputs{pickerAt: at, from: at.Add(-time.Second), to: at}
	for _, frame := range frames {
		for _, scope := range frame.ScopeMetrics {
			for _, metric := range scope.Metrics {
				var dst *[]*metricspb.NumberDataPoint
				var unit string
				switch metric.Name {
				case "graph2otel.collector.availability":
					dst, unit = &i.picker, "{collector}"
				case "teams.call_queue.count":
					dst, unit = &i.queues, "{call_queue}"
				default:
					continue
				}
				if scope.GetScope().GetName() != exporterScope || teamsCadenceAttr(frame.GetResource().GetAttributes(), "service.name") != "graph2otel" ||
					metric.Unit != unit || metric.GetGauge() == nil {
					t.Fatalf("%s: wrong native resource, scope, unit or type", metric.Name)
				}
				*dst = append(*dst, metric.GetGauge().DataPoints...)
			}
		}
	}
	return i
}

func (i queueInventoryInputs) hasTenantOption(tenant string) bool {
	return tenant != "" && slices.ContainsFunc(i.picker, func(p *metricspb.NumberDataPoint) bool {
		return p.TimeUnixNano == uint64(i.pickerAt.UnixNano()) && teamsCadenceAttr(p.Attributes, "tenant_id") == tenant
	})
}

// This exact target alone opts in. The Main picker has no saved selection. A
// singleton drawn from its independent availability input binds $tenant as a
// literal, never as a wildcard. A timed row is evidence of input, not execution
// of the sum, the Prometheus lookback, or a visible Grafana result.
func (i queueInventoryInputs) witness(c catalogue, tenant string, fallback inputWitness) inputWitness {
	return func(r requirement) (bool, error) {
		if r.id != mainQueueCountID {
			return fallback(r)
		}
		ctx := r.context
		const query = `sum by (tenant_id, routing_method) (teams_call_queue_count{tenant_id=~"$tenant"})`
		if ctx == nil || !ctx.rangeQuery || ctx.instant || len(ctx.queryOptions) != 0 || obj(ctx.query["spec"])["expr"] != query ||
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
		if root.op != mainTenantSeries || root.typ != vector || root.window != "" || len(root.matchers) != 0 || key != "tenant_id" || !i.hasTenantOption(tenant) {
			return false, nil
		}
		var matched int
		for _, p := range i.queues {
			at := time.Unix(0, int64(p.TimeUnixNano))
			if at.Before(i.from) || at.After(i.to) || teamsCadenceAttr(p.Attributes, "tenant_id") != tenant {
				continue
			}
			// One configured queue in this fixture, with no declared routing mode.
			if p.StartTimeUnixNano != 0 || len(p.Attributes) != 2 || teamsCadenceAttr(p.Attributes, "routing_method") != "unknown" || p.GetAsDouble() != 1 {
				return false, nil
			}
			matched++
		}
		return matched == 1, nil
	}
}

func checkMainQueueRemovals(t *testing.T, c catalogue, pending fs.FS, reqs []requirement, baseline inputWitness, captured queueInventoryInputs) {
	t.Helper()
	if !captured.hasTenantOption(fixtureTenant) {
		t.Fatal("wrong-tenant control needs a separately observed picker option for the phone-only tenant")
	}
	t.Logf("Main 375/A native inputs: selected fixture voice tenant from availability at %s; queue range [%s, %s]", captured.pickerAt, captured.from, captured.to)
	for _, p := range captured.queues {
		t.Logf("native queue gauge: time=%s routing_method=%s value=%g", time.Unix(0, int64(p.TimeUnixNano)).UTC(), teamsCadenceAttr(p.Attributes, "routing_method"), p.GetAsDouble())
	}
	for _, tc := range []struct {
		name, tenant string
		alter        func(*queueInventoryInputs)
	}{
		{"without_queue_gauge", voiceTenant, func(i *queueInventoryInputs) { i.queues = nil }},
		{"without_picker_gauge", voiceTenant, func(i *queueInventoryInputs) { i.picker = nil }},
		{"other_observed_tenant", fixtureTenant, func(*queueInventoryInputs) {}},
		{"outside_queue_range", voiceTenant, func(i *queueInventoryInputs) {
			i.from, i.to = i.from.Add(time.Minute), i.to.Add(time.Minute)
		}},
	} {
		t.Run("main_queue_inventory/"+tc.name, func(t *testing.T) {
			changed := captured
			tc.alter(&changed)
			problems := checkPending(pending, reqs, changed.witness(c, tc.tenant, baseline))
			want := mainQueueCountID + " (Configured call queues by routing method (teams.admin_api)): uncovered and not pending in teams-voiceapps.json"
			if len(problems) != 1 || problems[0].Error() != want {
				t.Fatalf("want exactly %q, got %v", want, problems)
			}
			t.Log(problems[0])
		})
	}
}
