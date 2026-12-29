// SPDX-License-Identifier: AGPL-3.0-only

package aiagent

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sigil"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestToolErrorRateValidation(t *testing.T) {
	for _, fields := range []string{
		"tool_error_rate: -0.1", "tool_error_rate: 1.01", "tool_error_rate: .nan", "tool_error_rate: .inf",
		"tool_error_rate: 0\narchetype: coding_codex", "tool_error_rate: 0.1\nsdk: sdk-js",
	} {
		cfg := aiNativeConfig(true)
		if err := yaml.Unmarshal([]byte(fields), &cfg.Agents[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := Registration().Build(cfg, core.Binding{}); err == nil || !strings.Contains(err.Error(), "tool_error_rate") {
			t.Errorf("accepted invalid %q or wrong error: %v", fields, err)
		}
	}
}

type toolRun struct {
	gens    []sigil.Generation
	spans   []otlp.Span
	logs    []otlp.LogRecord
	metrics *aiNativeMetricCapture
	prom    *coretest.MetricCapture
}

func renderToolRun(t *testing.T, rate, mode, session string, providerFailed bool) toolRun {
	t.Helper()
	cfg := aiNativeConfig(true)
	cfg.OTel.CodingClients = true
	a := &cfg.Agents[0]
	a.Tools = append(a.Tools, "Skill", "mcp__fs__read")
	a.Activity.TurnsP50, a.Activity.TurnsP95 = 50, 50
	a.CaptureMode, a.SkillLoads = mode, true
	if rate != "" {
		if err := yaml.Unmarshal([]byte("tool_error_rate: "+rate), a); err != nil {
			t.Fatal(err)
		}
	}
	w, err := Registration().Build(cfg, core.Binding{Name: "fleet"})
	if err != nil {
		t.Fatal(err)
	}
	eng := shape.New("UTC", nil)
	if providerFailed {
		eng.Live = func(mode string) []shape.LiveFailure {
			if mode == modeProviderCallError {
				return []shape.LiveFailure{{Enabled: true, Intensity: 1, Scope: "fleet"}}
			}
			return nil
		}
	}
	native, traces := &declarationNativeCapture{}, &declarationTraceCapture{}
	logs := &clientLogCapture{}
	metrics, prom := &aiNativeMetricCapture{}, &coretest.MetricCapture{}
	world := &core.World{Shape: eng, Sigil: native, Traces: traces, OTLPLogs: logs, OTLPMetrics: metrics, Metrics: prom}
	r := fixedReq(session, time.Minute)
	r.AgentShapeSeed = "same-work"
	if err := w.ProjectBatch(t.Context(), r.Start, world, []*ledger.Request{r}); err != nil {
		t.Fatal(err)
	}
	if err := w.Tick(t.Context(), r.Start.Add(time.Minute), world); err != nil {
		t.Fatal(err)
	}
	return toolRun{native.exports[0].Generations, traces.resources[0].Spans, logs.records, metrics, prom}
}

func TestToolErrorsAcrossCaptureModes(t *testing.T) {
	for _, mode := range []string{"metadata_only", "full_with_metadata_spans", "no_tool_content", "full"} {
		t.Run(mode, func(t *testing.T) {
			run := renderToolRun(t, "1", mode, "tool-run", false)
			results := map[string]*sigil.ToolResult{}
			for _, g := range run.gens {
				if g.CallError != "" {
					t.Fatal("tool failure became provider failure")
				}
				for _, msg := range g.Input {
					for _, p := range msg.Parts {
						if r := p.ToolResult; r != nil {
							if !r.IsError || (r.Content == "") != (mode == "metadata_only") || len(r.ContentJSON) > 0 {
								t.Fatalf("wrong failed tool result for %s", mode)
							}
							results[r.ToolCallID] = r
						}
					}
				}
			}
			if len(results) == 0 || len(run.logs) != len(results) {
				t.Fatalf("%d results, %d events", len(results), len(run.logs))
			}
			for _, log := range run.logs {
				if log.EventName != "claude_code.tool_result" || log.Attrs["success"] != false || log.Attrs["error"] != nil || log.Attrs["result"] != nil {
					t.Fatal("wrong tool event or exposed result")
				}
			}
			var count int
			for _, sp := range run.spans {
				if sp.Attrs["gen_ai.operation.name"] != "execute_tool" {
					if sp.Status == otlp.StatusError || sp.Attrs["error.type"] != nil {
						t.Fatal("tool error leaked to generation span")
					}
					continue
				}
				count++
				r := results[sp.Attrs["gen_ai.tool.call.id"].(string)]
				if r == nil || r.Name != sp.Attrs["gen_ai.tool.name"] || sp.Status != otlp.StatusError ||
					sp.Attrs["error.type"] != "tool_execution_error" || sp.Attrs["error.category"] != "sdk_error" {
					t.Fatal("tool span and failed result disagree")
				}
				if mode == "full" {
					if sp.Attrs["gen_ai.tool.call.result"] != r.Content {
						t.Fatal("failed span retained stale result")
					}
				} else if sp.Attrs["gen_ai.tool.call.result"] != nil || sp.Attrs["gen_ai.tool.call.arguments"] != nil {
					t.Fatal("reduced span capture exposed content")
				}
				if (mode == "metadata_only" || mode == "full_with_metadata_spans") && sp.StatusMsg != "sdk_error" {
					t.Fatal("unredacted status")
				}
			}
			if count != len(results) {
				t.Fatal("missing tool spans")
			}
			checkToolErrorMetrics(t, run, count)
		})
	}
}

func checkToolErrorMetrics(t *testing.T, run toolRun, want int) {
	t.Helper()
	var native, prom int
	for _, res := range run.metrics.resources {
		for _, metric := range res.Metrics {
			for _, p := range metric.Histograms {
				if p.Attrs["error.type"] != "tool_execution_error" {
					continue
				}
				if metric.Name != "gen_ai.client.operation.duration" || p.Attrs["gen_ai.operation.name"] != "execute_tool" ||
					p.Attrs["gen_ai.tool.name"] == nil || p.Attrs["error.category"] != "sdk_error" {
					t.Fatal("unexpected native tool error dimensions")
				}
				native += int(p.Count)
			}
		}
	}
	for _, s := range run.prom.Find("gen_ai_client_operation_duration_seconds_count") {
		if s.Labels["gen_ai_operation_name"] == "execute_tool" && s.Labels["error_type"] == "tool_execution_error" && s.Labels["error_category"] == "sdk_error" {
			prom += int(s.Value)
		}
	}
	if native != want || prom != want {
		t.Fatalf("tool errors native=%d prom=%d want=%d", native, prom, want)
	}
}

func TestToolErrorSelection(t *testing.T) {
	normal := renderToolRun(t, "", "full", "original", false)
	zero := renderToolRun(t, "0", "full", "original", false)
	if !reflect.DeepEqual(normal.gens, zero.gens) || !reflect.DeepEqual(normal.spans, zero.spans) || !reflect.DeepEqual(normal.logs, zero.logs) {
		t.Fatal("zero rate changed the default fleet")
	}
	checkToolErrorMetrics(t, normal, 0)
	mixed := renderToolRun(t, "0.5", "full", "original", false)
	fresh := renderToolRun(t, "0.5", "full", "restart", false)
	if len(mixed.gens) != len(normal.gens) || len(mixed.logs) != len(normal.logs) || len(mixed.logs) != len(fresh.logs) {
		t.Fatal("failure rate changed conversation shape")
	}
	for i, g := range mixed.gens {
		if !reflect.DeepEqual(g.Output, normal.gens[i].Output) || !reflect.DeepEqual(g.Usage, normal.gens[i].Usage) {
			t.Fatal("failure selection perturbed tool calls or usage")
		}
	}
	// A conversation can carry several results in one input. Check each
	// decision against the original call, including the final turn.
	outcomes := map[string]bool{}
	for i, g := range mixed.gens {
		for j, msg := range g.Input {
			for k, part := range msg.Parts {
				if r := part.ToolResult; r != nil {
					outcomes[r.ToolCallID] = r.IsError
					if !r.IsError && !reflect.DeepEqual(part, normal.gens[i].Input[j].Parts[k]) {
						t.Fatal("successful result changed")
					}
				}
			}
		}
	}
	failed := 0
	events := 0
	for i, sp := range mixed.spans {
		id, ok := sp.Attrs["gen_ai.tool.call.id"].(string)
		if !ok {
			continue
		}
		log := mixed.logs[events]
		if log.Attrs["success"] != fresh.logs[events].Attrs["success"] {
			t.Fatal("failure choice changed with fresh correlation IDs")
		}
		events++
		isError, found := outcomes[id]
		if !found || log.TraceID != sp.TraceID || log.Attrs["success"] != !isError || (sp.Status == otlp.StatusError) != isError {
			t.Fatal("tool result, span and client event disagree")
		}
		if isError {
			failed++
		} else if !reflect.DeepEqual(sp, normal.spans[i]) {
			t.Fatal("successful tool span changed")
		}
	}
	if events != len(mixed.logs) || failed == 0 || failed == len(mixed.logs) {
		t.Fatal("expected both successes and failures")
	}
	checkToolErrorMetrics(t, mixed, failed)
	provider := renderToolRun(t, "1", "metadata_only", "original", true)
	if provider.gens[0].CallError == "" || len(provider.logs) != 0 {
		t.Fatal("unexpected native tool event for a provider failure")
	}
	checkToolErrorMetrics(t, provider, 0)
}
