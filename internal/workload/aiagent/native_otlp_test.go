// SPDX-License-Identifier: AGPL-3.0-only

package aiagent

import (
	"context"
	"math"
	"reflect"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/genai"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sigil"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"github.com/rknightion/synthkit/internal/sink/promrw"
	"github.com/rknightion/synthkit/internal/state"
)

type aiNativeMetricCapture struct {
	resources []otlp.MetricResource
}

func (c *aiNativeMetricCapture) Write(_ context.Context, resources []otlp.MetricResource) error {
	c.resources = append(c.resources, resources...)
	return nil
}

func aiNativeConfig(enabled bool) *Config {
	agent := codingAgent()
	cfg := &Config{
		Resource: ResourceID{
			ServiceName:      "ai-runtime",
			ServiceNamespace: "agents",
			ServiceVersion:   "2.0.0",
			Job:              "agents/ai-runtime",
		},
		Agents: []AgentDecl{agent},
	}
	if enabled {
		cfg.OTel = &OTelObs{Metrics: true}
	}
	return cfg
}

func buildAINative(t *testing.T, enabled bool) *Workload {
	t.Helper()
	w, err := build(aiNativeConfig(enabled), core.Binding{
		Name:    "ai-fleet",
		Env:     coretest.Env(),
		Cluster: coretest.Cluster(),
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	return w.(*Workload)
}

func aiNativeMetric(t *testing.T, resource otlp.MetricResource, name string) otlp.Metric {
	t.Helper()
	for _, metric := range resource.Metrics {
		if metric.Name == name {
			return metric
		}
	}
	t.Fatalf("native metric %q not found", name)
	return otlp.Metric{}
}

func populateAIMetrics(t *testing.T, w *Workload) {
	t.Helper()
	r := fixedReq("native-ai-conversation", 90*time.Second)
	r.Route = w.cfg.Agents[0].Name
	r.Provider = w.cfg.Agents[0].Provider
	r.Model = w.cfg.Agents[0].Models[0]
	world := &core.World{Shape: shape.New("", nil)}
	if err := w.ProjectBatch(context.Background(), time.Date(2026, 8, 28, 10, 0, 0, 0, time.UTC), world, []*ledger.Request{r}); err != nil {
		t.Fatalf("ProjectBatch: %v", err)
	}
}

func TestAINativePreservesSafeClientTagIdentity(t *testing.T) {
	cfg := aiNativeConfig(true)
	cfg.Agents[0].Tags = map[string]string{"team.name": "alpha", "team": "beta", " site.name ": " gamma "}
	built, err := Registration().Build(cfg, core.Binding{Name: "ai-fleet"})
	if err != nil {
		t.Fatal(err)
	}
	w := built.(*Workload)
	populateAIMetrics(t, w)
	capture := &aiNativeMetricCapture{}
	if err := w.Tick(context.Background(), time.Date(2026, 8, 28, 10, 1, 0, 0, time.UTC), &core.World{OTLPMetrics: capture}); err != nil {
		t.Fatal(err)
	}
	if len(capture.resources) == 0 {
		t.Fatal("no native metric resource")
	}
	for _, resource := range capture.resources {
		for _, metric := range resource.Metrics {
			for _, point := range metric.Histograms {
				for key, value := range map[string]string{"agento11y.tag.team.name": "alpha", "agento11y.tag.team": "beta", "agento11y.tag.site.name": "gamma"} {
					if point.Attrs[key] != value {
						t.Errorf("native client tag %s=%v, want %s", key, point.Attrs[key], value)
					}
				}
				if _, ok := point.Attrs["agento11y.tag.team_name"]; ok {
					t.Errorf("lossy key restored as dotted identity: %v", point.Attrs)
				}
			}
		}
	}
}

func TestAINativeSignalsFollowExplicitSwitch(t *testing.T) {
	off := buildAINative(t, false)
	if slices.Contains(off.Signals(), core.OTLPMetrics) {
		t.Fatal("absent otel.metrics switch must not declare native metrics")
	}

	on := buildAINative(t, true)
	if !slices.Contains(on.Signals(), core.OTLPMetrics) {
		t.Fatal("otel.metrics=true must declare native metrics")
	}

	cfg := aiNativeConfig(false)
	cfg.OTel = &OTelObs{Metrics: false}
	w, err := build(cfg, core.Binding{Name: "ai-fleet", Env: coretest.Env(), Cluster: coretest.Cluster()})
	if err != nil {
		t.Fatalf("build false switch: %v", err)
	}
	if slices.Contains(w.(*Workload).Signals(), core.OTLPMetrics) {
		t.Fatal("otel.metrics=false must not declare native metrics")
	}
}

func TestAINativeCoreFamiliesInvertDocumentedTranslation(t *testing.T) {
	w := buildAINative(t, true)
	populateAIMetrics(t, w)

	native := &aiNativeMetricCapture{}
	now := time.Date(2026, 8, 28, 10, 1, 0, 0, time.UTC)
	if err := w.Tick(context.Background(), now, &core.World{Shape: shape.New("", nil), OTLPMetrics: native}); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(native.resources) != 1 {
		t.Fatalf("native resources = %d, want one workload resource", len(native.resources))
	}
	resource := native.resources[0]
	if resource.Attrs["service.name"] != "ai-runtime" || resource.Attrs["service.namespace"] != "agents" {
		t.Fatalf("resource identity = %#v", resource.Attrs)
	}
	if resource.Attrs["deployment.environment.name"] != "prod" || resource.Attrs["k8s.cluster.name"] != "test-prod-use1" {
		t.Fatalf("binding resource identity = %#v", resource.Attrs)
	}
	if got := []string{resource.Metrics[0].Name, resource.Metrics[1].Name}; !reflect.DeepEqual(got, []string{metricTokenUsageOTLP, metricOpDurationOTLP}) {
		t.Fatalf("native metric names/order = %v, want [%s %s]", got, metricTokenUsageOTLP, metricOpDurationOTLP)
	}

	token := aiNativeMetric(t, resource, metricTokenUsageOTLP)
	if token.Kind != otlp.MetricHistogram || token.Unit != "{token}" || token.Temporality != otlp.TemporalityCumulative {
		t.Fatalf("token metric shape = %+v", token)
	}
	if len(token.Histograms) != 5 {
		t.Fatalf("token datapoints = %d, want input/output/cache_read/cache_write/reasoning", len(token.Histograms))
	}
	for _, point := range token.Histograms {
		if point.Start != now || point.Time != now {
			t.Errorf("token point times = start %s time %s, want %s", point.Start, point.Time, now)
		}
		switch point.Attrs[nativeTokenTypeAttr] {
		case "input", "output", "cache_read", "cache_write", "reasoning":
		default:
			t.Errorf("unexpected SDK token type: %v", point.Attrs)
		}
		if point.Attrs["gen_ai.agent.name"] != "claude-code" {
			t.Errorf("missing SDK agent identity: %v", point.Attrs)
		}
		assertNoAISigilAttrs(t, point.Attrs)
	}

	duration := aiNativeMetric(t, resource, metricOpDurationOTLP)
	if duration.Kind != otlp.MetricHistogram || duration.Unit != "s" || duration.Temporality != otlp.TemporalityCumulative {
		t.Fatalf("duration metric shape = %+v", duration)
	}
	if len(duration.Histograms) == 0 {
		t.Fatal("duration metric has no datapoints")
	}
	for _, point := range duration.Histograms {
		if point.Start != now || point.Time != now {
			t.Errorf("duration point times = start %s time %s, want %s", point.Start, point.Time, now)
		}
		if point.Attrs["gen_ai.operation.name"] == nil || point.Attrs["gen_ai.provider.name"] == nil || point.Attrs["gen_ai.request.model"] == nil {
			t.Errorf("duration point missing core semconv attrs: %#v", point.Attrs)
		}
		assertNoAISigilAttrs(t, point.Attrs)
	}
}

func assertNoAISigilAttrs(t *testing.T, attrs map[string]any) {
	t.Helper()
	for _, key := range []string{
		"agent_name", "agent_version", "gen_ai_tool_name", "error_category",
		"gen_ai_token_type", "gen_ai.cache_read", "gen_ai.cache_write", "gen_ai.reasoning",
	} {
		if _, ok := attrs[key]; ok {
			t.Errorf("sigil extension attr %q leaked into native datapoint: %#v", key, attrs)
		}
	}
}

func TestAINativeMapsSDKErrorDimensions(t *testing.T) {
	w := buildAINative(t, true)
	accumulate(w.st, metricObs{
		agentName: "claude-code", operation: "chat", provider: "anthropic", model: "claude-sonnet-4-6",
		opDurationSec: 1.5, errorType: "timeout", errorCategory: "transient",
	})
	native := &aiNativeMetricCapture{}
	now := time.Date(2026, 8, 28, 10, 0, 0, 0, time.UTC)
	if err := w.Tick(context.Background(), now, &core.World{Shape: shape.New("", nil), OTLPMetrics: native}); err != nil {
		t.Fatalf("Tick: %v", err)
	}
	if len(native.resources) != 1 {
		t.Fatalf("resources = %d, want one", len(native.resources))
	}
	duration := aiNativeMetric(t, native.resources[0], metricOpDurationOTLP)
	if len(duration.Histograms) != 1 {
		t.Fatalf("duration points = %d, want one", len(duration.Histograms))
	}
	attrs := duration.Histograms[0].Attrs
	if attrs["error.type"] != "timeout" {
		t.Errorf("error.type = %v, want timeout", attrs["error.type"])
	}
	if _, ok := attrs["error_category"]; ok {
		t.Error("error_category must remain promrw-only")
	}
}

func TestAINativeNilWriterIsSafe(t *testing.T) {
	w := buildAINative(t, true)
	populateAIMetrics(t, w)
	mc := &coretest.MetricCapture{}
	if err := w.Tick(context.Background(), time.Date(2026, 8, 28, 10, 0, 0, 0, time.UTC), &core.World{Shape: shape.New("", nil), Metrics: mc}); err != nil {
		t.Fatalf("Tick with nil native writer: %v", err)
	}
	if len(mc.All()) == 0 {
		t.Fatal("nil native writer must leave promrw lane operational")
	}
}

func TestAINativeSwitchLeavesPromrwPayloadUnchanged(t *testing.T) {
	now := time.Date(2026, 8, 28, 10, 0, 0, 0, time.UTC)
	off := buildAINative(t, false)
	populateAIMetrics(t, off)
	offCapture := &coretest.MetricCapture{}
	if err := off.Tick(context.Background(), now, &core.World{Shape: shape.New("", nil), Metrics: offCapture}); err != nil {
		t.Fatalf("off Tick: %v", err)
	}

	on := buildAINative(t, true)
	populateAIMetrics(t, on)
	onCapture := &coretest.MetricCapture{}
	if err := on.Tick(context.Background(), now, &core.World{Shape: shape.New("", nil), Metrics: onCapture, OTLPMetrics: &aiNativeMetricCapture{}}); err != nil {
		t.Fatalf("on Tick: %v", err)
	}
	offSeries, onSeries := canonicalAISeries(offCapture.All()), canonicalAISeries(onCapture.All())
	if !reflect.DeepEqual(offSeries, onSeries) {
		t.Fatal("enabling native OTLP changed the Prometheus payload")
	}
}

func canonicalAISeries(in []promrw.Series) []promrw.Series {
	out := append([]promrw.Series(nil), in...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		if sigI, sigJ := state.LabelSig(out[i].Labels), state.LabelSig(out[j].Labels); sigI != sigJ {
			return sigI < sigJ
		}
		if out[i].Value != out[j].Value {
			return out[i].Value < out[j].Value
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

var _ core.OTLPMetricWriter = (*aiNativeMetricCapture)(nil)

type clientLogCapture struct{ records []otlp.LogRecord }

func (c *clientLogCapture) Write(_ context.Context, rr []otlp.LogResource) error {
	for _, r := range rr {
		c.records = append(c.records, r.Records...)
	}
	return nil
}

func TestNativeClients(t *testing.T) {
	for _, detail := range []bool{false, true} {
		cfg := aiNativeConfig(true)
		cfg.OTel.CodingClients = true
		cfg.OTel.ToolDetails = detail
		a := &cfg.Agents[0]
		a.Tools = append(a.Tools, "mcp__fs__read")
		a.Activity.TurnsP50, a.Activity.TurnsP95 = 41, 90
		a.CaptureMode = "metadata_only"
		codex := *a
		codex.Name, codex.Archetype = "codex", "coding_codex"
		cfg.Agents = append(cfg.Agents, codex)
		w, err := Registration().Build(cfg, core.Binding{Name: "pilot"})
		if err != nil {
			t.Fatal(err)
		}
		logs := &clientLogCapture{}
		metrics := &aiNativeMetricCapture{}
		world := &core.World{OTLPLogs: logs, OTLPMetrics: metrics, Shape: shape.New("", nil)}
		ctx := context.Background()
		r := fixedReq("editor", time.Minute)
		c := fixedReq("codex", time.Minute)
		c.Route = "codex"
		for i := 1; i <= 2; i++ {
			now := r.Start.Add(time.Duration(i) * time.Minute)
			if err := w.ProjectBatch(ctx, now, world, []*ledger.Request{r, c}); err != nil {
				t.Fatal(err)
			}
			metrics.resources = nil
			if err := w.Tick(ctx, now, world); err != nil {
				t.Fatal(err)
			}
			totals := map[string]float64{}
			for _, res := range metrics.resources {
				for _, m := range res.Metrics {
					for _, p := range m.Numbers {
						if !m.Monotonic || m.Temporality != otlp.TemporalityCumulative {
							t.Fatal("expected cumulative counter")
						}
						totals[m.Name] += p.Value
					}
				}
			}
			if totals["claude_code.session.count"] != float64(i) || totals["claude_code.token.usage"] <= 0 || totals["claude_code.cost.usage"] <= 0 || totals["codex.tool.call"] <= 0 {
				t.Fatalf("client counters %v", totals)
			}
		}
		var mcp, completion bool
		for _, rec := range logs.records {
			if rec.EventName == "codex.sse_event" && rec.Attrs["event.kind"] == "response.completed" {
				completion = true
			}
			if rec.Attrs["mcp_server_scope"] != nil {
				mcp = true
				want := "mcp_tool"
				if detail {
					want = "mcp__fs__read"
				}
				if rec.Attrs["tool_name"] != want || rec.TraceID == "" || rec.SpanID == "" {
					t.Fatalf("wrong MCP event %+v", rec)
				}
			}
		}
		if !mcp || !completion {
			t.Fatalf("mcp=%v completed=%v", mcp, completion)
		}
	}
}

func TestOnlyOTLPSuppressesDirectWriter(t *testing.T) {
	w := buildAINative(t, true)
	w.cfg.OTel.Only = true
	populateAIMetrics(t, w)
	direct, native := &coretest.MetricCapture{}, &aiNativeMetricCapture{}
	if err := w.Tick(context.Background(), time.Now(), &core.World{Metrics: direct, OTLPMetrics: native}); err != nil {
		t.Fatal(err)
	}
	if len(direct.All()) != 0 || len(native.resources) == 0 || slices.Contains(w.Signals(), core.Metrics) {
		t.Fatal("otel.only must emit exclusively through the native metric writer")
	}
}

func TestNativeClientAccounting(t *testing.T) {
	w := buildAINative(t, true)
	w.client = state.NewState()
	a := w.cfg.Agents[0]
	g := sigil.Generation{AgentName: a.Name, Provider: "anthropic", Model: "claude-sonnet-4-6",
		Usage: sigil.Usage{Input: 100, Output: 10, CacheRead: 60, CacheWrite: 15, Total: 110}}
	w.codingEvents(a, []sigil.Generation{g}, nil)
	usage := map[string]float64{}
	var cost float64
	for _, s := range w.client.Collect(time.Now()) {
		switch s.Name {
		case "claude_code.token.usage":
			usage[s.Labels["type"]] = s.Value
		case "claude_code.cost.usage":
			cost = s.Value
		}
	}
	want := map[string]float64{"input": 25, "cacheRead": 60, "cacheCreation": 15, "output": 10}
	if !reflect.DeepEqual(usage, want) || math.Abs(cost-0.00029925) > 1e-12 {
		t.Fatalf("usage=%v client USD=%g", usage, cost)
	}
	a.Archetype = archCodingCodex
	g.Output = []sigil.Message{{Parts: []sigil.Part{{ToolCall: &sigil.ToolCall{Name: "shell", ID: "tool-1"}}}}}
	g.CallError = "provider error"
	if got := w.codingEvents(a, []sigil.Generation{g}, nil); len(got.Records) != 0 {
		t.Fatal("failed generation emitted completion or tool success")
	}
	g.CallError = ""
	got := w.codingEvents(a, []sigil.Generation{g}, nil)
	if len(got.Records) != 2 || got.Records[0].Attrs["input_token_count"] != "100" || got.Records[0].Attrs["cached_token_count"] != int64(60) || got.Records[1].Attrs["call_id"] != "tool-1" {
		t.Fatal("Codex completion or tool correlation lost")
	}
}

func TestAINativeResourceParity(t *testing.T) {
	for _, tc := range []struct {
		name     string
		resource ResourceID
		groups   int
	}{
		{"defaults", ResourceID{}, 2},
		{"serviceOnly", ResourceID{ServiceName: "shared"}, 2},
		{"shared", ResourceID{ServiceName: "shared", Job: "agents"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := aiNativeConfig(true)
			cfg.Resource = tc.resource
			cfg.Agents[0].Subagents = []string{"reviewer"}
			cfg.Agents = append(cfg.Agents, generalOrchAgent())
			binding := core.Binding{Name: "ai-fleet", Env: coretest.Env(), Cluster: coretest.Cluster()}
			var batch []*ledger.Request
			for i := range cfg.Agents {
				a := &cfg.Agents[i]
				a.Activity.TurnsP50, a.Activity.TurnsP95 = 1, 1
				r := fixedReq(a.Name, time.Second)
				r.Env, r.Cluster = binding.Env.Name, binding.Cluster.Name
				r.Route, r.Provider, r.Model = a.Name, a.Provider, a.Models[0]
				batch = append(batch, r)
			}
			w, err := Registration().Build(cfg, binding)
			if err != nil {
				t.Fatal(err)
			}
			traces, metrics := &declarationTraceCapture{}, &aiNativeMetricCapture{}
			world := &core.World{Shape: shape.New("", nil), Traces: traces, OTLPMetrics: metrics}
			now := batch[0].Start.Add(time.Minute)
			if err := w.ProjectBatch(t.Context(), now, world, batch); err != nil {
				t.Fatal(err)
			}
			if err := w.Tick(t.Context(), now, world); err != nil {
				t.Fatal(err)
			}
			byAgent := map[string]map[string]any{}
			for _, res := range traces.resources {
				for _, span := range res.Spans {
					if name, ok := span.Attrs[genai.AttrAgentName].(string); ok {
						byAgent[name] = res.Attrs
					}
				}
			}
			if len(metrics.resources) != tc.groups {
				t.Errorf("got %d native metric resources, want %d", len(metrics.resources), tc.groups)
			}
			for _, family := range []string{"gen_ai.client.token.usage", "gen_ai.client.operation.duration"} {
				seen := map[string]bool{}
				for _, res := range metrics.resources {
					for _, point := range aiNativeMetric(t, res, family).Histograms {
						name, _ := point.Attrs[genai.AttrAgentName].(string)
						if !reflect.DeepEqual(res.Attrs, byAgent[name]) {
							t.Errorf("%s for %q has resource %v, trace has %v", family, name, res.Attrs, byAgent[name])
						}
						seen[name] = true
					}
				}
				for _, name := range []string{"claude-code", "claude-code/reviewer", "product_agent", "pricing_agent", "inventory_agent"} {
					if !seen[name] {
						t.Errorf("missing %s for %q", family, name)
					}
				}
			}
		})
	}
}
