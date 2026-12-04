// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

const mainServiceHealthID = "dashboard/main/panel-381/A/metric/m365.service_health.status"
const teamsHealthService = "Microsoft Teams"

type mainServiceHealthInputs struct {
	picker, status     []*metricspb.NumberDataPoint
	pickerAt, from, to time.Time
}

func captureMainServiceHealth(t *testing.T, raw []byte, start time.Time) mainServiceHealthInputs {
	t.Helper()
	reg := runner.Catalog()
	bp, err := blueprint.Load(raw, reg)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var received collector.ExportMetricsServiceRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/metrics" {
			http.NotFound(w, r)
			return
		}
		gz, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer gz.Close()
		payload, err := io.ReadAll(gz)
		if err == nil {
			mu.Lock()
			err = (proto.UnmarshalOptions{Merge: true}).Unmarshal(payload, &received)
			mu.Unlock()
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	run := runner.New(runner.Sinks{OTLPMetrics: otlp.NewMetrics(srv.URL, "", "", false)}, reg,
		runner.Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	// These are actual polling ticks from the existing fixture's natural
	// operational, degraded and recovered progression. No model override.
	degraded := start.Add(26*time.Hour + 30*time.Minute)
	recovered := start.Add(32*time.Hour + 45*time.Minute)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, at := range []time.Time{start, degraded, recovered} {
		if err := run.RunOnce(ctx, at); err != nil {
			t.Fatalf("health poll at %s: %v", at, err)
		}
	}
	i := mainServiceHealthInputs{pickerAt: degraded, from: degraded.Add(-time.Second), to: degraded}
	mu.Lock()
	defer mu.Unlock()
	for _, frame := range received.ResourceMetrics {
		for _, scope := range frame.ScopeMetrics {
			for _, m := range scope.Metrics {
				var dst *[]*metricspb.NumberDataPoint
				var unit string
				switch m.Name {
				case "graph2otel.collector.availability":
					dst, unit = &i.picker, "{collector}"
				case "m365.service_health.status":
					dst, unit = &i.status, "1"
				default:
					continue
				}
				if scope.GetScope().GetName() != exporterScope || teamsCadenceAttr(frame.GetResource().GetAttributes(), "service.name") != "graph2otel" ||
					m.Unit != unit || m.GetGauge() == nil {
					t.Fatalf("%s: wrong native resource, scope, unit or type", m.Name)
				}
				*dst = append(*dst, m.GetGauge().DataPoints...)
			}
		}
	}
	for _, tick := range []struct {
		at   time.Time
		code float64
	}{{start, 0}, {degraded, 4}, {recovered, 0}} {
		var n int
		for _, p := range i.status {
			if p.TimeUnixNano == uint64(tick.at.UnixNano()) && teamsCadenceAttr(p.Attributes, "service") == teamsHealthService {
				if !nativeTeamsHealth(p, fixtureTenant, tick.code) {
					t.Fatalf("wrong Teams status at %s: %v", tick.at, p)
				}
				n++
			}
		}
		if n != 1 {
			t.Fatalf("at %s: want one native Teams health status, got %d", tick.at, n)
		}
		t.Logf("native Teams health status: time=%s code=%g", tick.at, tick.code)
	}
	return i
}

func nativeTeamsHealth(p *metricspb.NumberDataPoint, tenant string, code float64) bool {
	value, ok := p.Value.(*metricspb.NumberDataPoint_AsDouble)
	return ok && value.AsDouble == code && p.StartTimeUnixNano == 0 && len(p.Attributes) == 2 &&
		teamsCadenceAttr(p.Attributes, "tenant_id") == tenant && teamsCadenceAttr(p.Attributes, "service") == teamsHealthService
}

func (i mainServiceHealthInputs) hasTenantOption(tenant string) bool {
	return tenant != "" && slices.ContainsFunc(i.picker, func(p *metricspb.NumberDataPoint) bool {
		return p.TimeUnixNano == uint64(i.pickerAt.UnixNano()) && p.StartTimeUnixNano == 0 && p.GetAsDouble() == 1 &&
			teamsCadenceAttr(p.Attributes, "tenant_id") == tenant
	})
}

// The fixed capture interval selects one actual observation. The pinned query
// is instant; the interval does not stand for a Prometheus lookback window.
func (i mainServiceHealthInputs) witness(c catalogue, tenant string, option func(string) bool, fallback inputWitness) inputWitness {
	return func(r requirement) (bool, error) {
		if r.id != mainServiceHealthID {
			return fallback(r)
		}
		ctx := r.context
		const expression = `avg by (tenant_id, service) (m365_service_health_status_ratio{tenant_id=~"$tenant"})`
		if ctx == nil || ctx.rangeQuery || !ctx.instant || len(ctx.queryOptions) != 0 || obj(ctx.query["spec"])["expr"] != expression ||
			ctx.wrapper["kind"] != "PanelQuery" || obj(ctx.wrapper["spec"])["hidden"] != false {
			return false, nil
		}
		picker := ctx.variables["tenant"]
		pickerSpec := obj(picker["spec"])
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
		return slices.ContainsFunc(i.status, func(p *metricspb.NumberDataPoint) bool {
			at := time.Unix(0, int64(p.TimeUnixNano))
			return !at.Before(i.from) && !at.After(i.to) && nativeTeamsHealth(p, tenant, 4)
		}), nil
	}
}

func checkMainServiceHealthRemovals(t *testing.T, c catalogue, pending fs.FS, reqs []requirement, baseline inputWitness, captured mainServiceHealthInputs, other queueInventoryInputs) {
	t.Helper()
	if voiceTenant == fixtureTenant || !other.hasTenantOption(voiceTenant) || !captured.hasTenantOption(fixtureTenant) {
		t.Fatal("health inputs and wrong-tenant control need independent observed picker options")
	}
	t.Logf("Main 381/A: observed tenant availability at %s; native Teams gauge interval [%s, %s]", captured.pickerAt, captured.from, captured.to)
	for _, name := range []string{"without_health_gauge", "without_service_dimension", "without_picker_gauge", "other_observed_tenant", "outside_health_interval"} {
		t.Run("main_service_health/"+name, func(t *testing.T) {
			i, tenant := captured, fixtureTenant
			switch name {
			case "without_health_gauge":
				i.status = nil
			case "without_service_dimension":
				i.status = slices.Clone(i.status)
				for n, p := range i.status {
					if p.TimeUnixNano != uint64(i.pickerAt.UnixNano()) || !nativeTeamsHealth(p, fixtureTenant, 4) {
						continue
					}
					clone := proto.CloneOf(p)
					clone.Attributes = slices.DeleteFunc(clone.Attributes, func(a *commonpb.KeyValue) bool { return a.Key == "service" })
					i.status[n] = clone
				}
			case "without_picker_gauge":
				i.picker = nil
			case "other_observed_tenant":
				tenant = voiceTenant
			case "outside_health_interval":
				i.from, i.to = i.from.Add(time.Minute), i.to.Add(time.Minute)
			}
			option := i.hasTenantOption
			if name == "other_observed_tenant" {
				option = other.hasTenantOption
			}
			problems := checkPending(pending, reqs, i.witness(c, tenant, option, baseline))
			want := mainServiceHealthID + " (Service health status ladder): uncovered and not pending in m365-health.json"
			if len(problems) != 1 || problems[0].Error() != want {
				t.Fatalf("want exactly %q, got %v", want, problems)
			}
			t.Log(problems[0])
		})
	}
}
