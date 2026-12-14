// SPDX-License-Identifier: AGPL-3.0-only

package aiagent

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sigil"
)

func TestCodingSkillLoadWriters(t *testing.T) {
	for _, tc := range []struct {
		host, version, sdk, tool, args string
	}{
		{"coding_claude_code", "2.1.195", "sdk-go", "Skill", `{"skill":"code-review"}`},
		{"coding_opencode", "1.0.0", "sdk-js", "skill", `{"name":"code-review"}`},
		{"coding_opencode", "2.0.22", "sdk-js", "skill", `{"id":"code-review"}`},
		{"coding_pi", "1.4.0", "sdk-js", "read", `{"path":"/repo/.pi/skills/code-review/SKILL.md"}`},
	} {
		for _, mode := range []string{"metadata_only", "no_tool_content", "full_with_metadata_spans", "full"} {
			t.Run(tc.host+"/"+tc.version+"/"+mode, func(t *testing.T) {
				cfg := aiNativeConfig(true)
				a := &cfg.Agents[0]
				a.Archetype, a.Version, a.SDK, a.CaptureMode = tc.host, tc.version, tc.sdk, mode
				a.Name, a.Tools, a.SkillLoads = tc.host, []string{tc.tool, "bash", "mcp__fs__read"}, true
				a.Activity.TurnsP50, a.Activity.TurnsP95 = 40, 40
				w, err := Registration().Build(cfg, core.Binding{Name: "fleet"})
				if err != nil {
					t.Fatal(err)
				}
				native, traces := &declarationNativeCapture{}, &declarationTraceCapture{}
				metrics, prom := &aiNativeMetricCapture{}, &coretest.MetricCapture{}
				world := &core.World{Shape: shape.New("", nil), Sigil: native, Traces: traces, OTLPMetrics: metrics, Metrics: prom}
				r := fixedReq("skill-example", time.Minute)
				r.Route = a.Name
				if err := w.ProjectBatch(t.Context(), r.Start, world, []*ledger.Request{r}); err != nil {
					t.Fatal(err)
				}
				if err := w.Tick(t.Context(), r.Start.Add(time.Minute), world); err != nil {
					t.Fatal(err)
				}

				callID, tools := checkSkillSpans(t, traces, tc.tool, tc.args, mode)
				checkSkillCapture(t, native, callID, tc.tool, tc.args, mode)
				checkSkillDurations(t, metrics, prom, tc.tool, tools)
			})
		}
	}
}

func checkSkillSpans(t *testing.T, traces *declarationTraceCapture, tool, wantArgs, mode string) (string, int) {
	t.Helper()
	var callID string
	var ordinaryReads, tools int
	for _, res := range traces.resources {
		for _, span := range res.Spans {
			attrs := span.Attrs
			if attrs["agento11y.tool.execution.kind"] != nil || attrs["gen_ai.skill.description"] != nil || attrs["gen_ai.skill.source.uri"] != nil {
				t.Fatal("metric-only or unverified skill fields on span")
			}
			if attrs["gen_ai.operation.name"] == "execute_tool" {
				tools++
			}
			if attrs["gen_ai.skill.name"] == nil {
				if attrs["gen_ai.tool.name"] == "read" || attrs["gen_ai.tool.name"] == "mcp__fs__read" {
					ordinaryReads++
				}
				continue
			}
			if callID != "" || attrs["gen_ai.skill.name"] != "code-review" || attrs["gen_ai.tool.name"] != tool || span.Name != "execute_tool "+tool+" code-review" {
				t.Fatalf("unexpected skill span %s, tool %v", span.Name, attrs["gen_ai.tool.name"])
			}
			callID, _ = attrs["gen_ai.tool.call.id"].(string)
			args, result := attrs["gen_ai.tool.call.arguments"], attrs["gen_ai.tool.call.result"]
			if mode == "full" {
				if args != wantArgs || result == nil {
					t.Fatal("missing host-specific load or carried result")
				}
			} else if args != nil || result != nil {
				t.Fatal("skill content on a reduced span")
			}
		}
	}
	if callID == "" || ordinaryReads == 0 {
		t.Fatalf("expected one load and ordinary reads, got call ID %q and %d reads", callID, ordinaryReads)
	}
	return callID, tools
}

func checkSkillCapture(t *testing.T, native *declarationNativeCapture, callID, tool, wantArgs, mode string) {
	t.Helper()
	var calls, results int
	for _, e := range native.exports {
		for i, gen := range e.Generations {
			for _, call := range outputToolCalls(gen) {
				if call.ID != callID {
					continue
				}
				calls++
				if call.Name != tool || mode == "metadata_only" && len(call.InputJSON) != 0 || mode != "metadata_only" && string(call.InputJSON) != wantArgs {
					t.Fatal("native skill call identity or capture mismatch")
				}
				for _, msg := range e.Generations[min(i+1, len(e.Generations)-1)].Input {
					for _, p := range msg.Parts {
						if v := p.ToolResult; v != nil && v.ToolCallID == callID {
							results++
							if v.Name != tool || (v.Content == "") != (mode == "metadata_only") {
								t.Fatal("native skill result identity or capture mismatch")
							}
						}
					}
				}
			}
		}
	}
	if calls != 1 || results != 1 {
		t.Fatalf("got %d skill calls and %d results", calls, results)
	}
}

func checkSkillDurations(t *testing.T, metrics *aiNativeMetricCapture, prom *coretest.MetricCapture, tool string, tools int) {
	t.Helper()
	var loads, durations uint64
	for _, res := range metrics.resources {
		for _, metric := range res.Metrics {
			for _, p := range metric.Histograms {
				if metric.Name == "gen_ai.client.operation.duration" && p.Attrs["gen_ai.operation.name"] == "execute_tool" {
					durations += p.Count
				}
				if p.Attrs["gen_ai.skill.name"] == nil && p.Attrs["agento11y.tool.execution.kind"] == nil {
					continue
				}
				if metric.Name != "gen_ai.client.operation.duration" || p.Attrs["gen_ai.operation.name"] != "execute_tool" || p.Attrs["gen_ai.tool.name"] != tool || p.Attrs["gen_ai.skill.name"] != "code-review" || p.Attrs["agento11y.tool.execution.kind"] != "load_skill" {
					t.Fatalf("wrong skill dimensions on %s", metric.Name)
				}
				loads += p.Count
			}
		}
	}
	if loads != 1 || durations != uint64(tools) {
		t.Fatalf("%d skill durations, %d total for %d tool spans", loads, durations, tools)
	}
	var projected int
	for _, s := range prom.Find("gen_ai_client_operation_duration_seconds_count") {
		if s.Labels["gen_ai_skill_name"] == "code-review" && s.Labels["agento11y_tool_execution_kind"] == "load_skill" && s.Labels["gen_ai_tool_name"] == tool && s.Value == 1 {
			projected++
		}
	}
	if projected != 1 {
		t.Fatalf("got %d Prometheus load counts", projected)
	}
}

func TestCodingSkillLoadOptIn(t *testing.T) {
	for _, tc := range []struct{ host, tool string }{
		{"coding_claude_code", "skill"}, {"coding_opencode", "Skill"}, {"coding_pi", "skill"}, {"coding_copilot_cli", "skill"},
	} {
		cfg := aiNativeConfig(true)
		a := &cfg.Agents[0]
		a.Archetype, a.Tools, a.SkillLoads = tc.host, []string{tc.tool}, true
		if _, err := Registration().Build(cfg, core.Binding{}); err == nil {
			t.Errorf("skill loads accepted on %s with %s", tc.host, tc.tool)
		}
	}
	a := codingAgent()
	a.Archetype, a.Tools = "coding_pi", []string{"read", "bash"}
	_, _, spans, _ := buildConversation(ResourceID{}, a, fixedReq("skill-example", time.Minute))
	for _, res := range spans {
		for _, span := range res.Spans {
			if span.Attrs["gen_ai.skill.name"] != nil {
				t.Fatal("ordinary Pi fleet opted in implicitly")
			}
		}
	}
}

func TestCodingSkillLoadFinalTurn(t *testing.T) {
	a := codingAgent()
	a.Archetype, a.Tools, a.SkillLoads = "coding_pi", []string{"read", "bash"}, true
	a.Activity.TurnsP50, a.Activity.TurnsP95 = 1, 1
	gens, _, _, _ := buildConversation(ResourceID{}, a, fixedReq("skill-example", time.Minute))
	if len(gens) != 1 {
		t.Fatalf("got %d turns", len(gens))
	}
	calls := outputToolCalls(gens[0])
	if len(calls) != 2 || calls[1].Name != "read" || calls[1].ID == calls[0].ID {
		t.Fatalf("expected an extra distinct Pi read, got %d calls", len(calls))
	}
	for _, call := range calls {
		if toolResultFor(gens[0].Input, call.ID) == "" {
			t.Fatalf("missing final result for %s", call.Name)
		}
	}
	for _, msg := range gens[0].Input {
		if msg.Role != sigil.RoleTool {
			for _, part := range msg.Parts {
				if part.ToolResult != nil {
					t.Fatal("tool result added to non-tool message")
				}
			}
		}
	}
}
