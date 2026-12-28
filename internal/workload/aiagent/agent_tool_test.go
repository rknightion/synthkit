// SPDX-License-Identifier: AGPL-3.0-only

package aiagent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/genai"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sigil"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func delegationConfig(t *testing.T) *Config {
	t.Helper()
	cfg := aiNativeConfig(true)
	cfg.OTel.CodingClients = true
	if err := yaml.Unmarshal([]byte(`
tools: [Read, Bash, Skill, Agent]
skill_loads: true
agent_tool_summaries: true
subagents: [explore]
activity: {turns_p50: 8, turns_p95: 8}
`), &cfg.Agents[0]); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestAgentToolSummaryValidation(t *testing.T) {
	for _, override := range []string{"archetype: coding_codex", "sdk: sdk-js", "tools: [Skill]", "subagents: []", "subagents: [Explore]", "subagents: ['']"} {
		cfg := delegationConfig(t)
		if err := yaml.Unmarshal([]byte(override), &cfg.Agents[0]); err != nil {
			t.Fatal(err)
		}
		if _, err := Registration().Build(cfg, core.Binding{}); err == nil || !strings.Contains(err.Error(), "agent_tool_summaries") {
			t.Errorf("expected agent_tool_summaries validation for %q, got %v", override, err)
		}
	}
}

func TestAgentToolSummaries(t *testing.T) {
	for _, mode := range []string{"full", "metadata_only", "no_tool_content", "full_with_metadata_spans"} {
		t.Run(mode, func(t *testing.T) {
			cfg := delegationConfig(t)
			cfg.Agents[0].CaptureMode = mode
			failTools := mode == "full_with_metadata_spans"
			if failTools {
				cfg.Agents[0].ToolErrorRate = new(1.0)
			}
			w, err := Registration().Build(cfg, core.Binding{Name: "fleet"})
			if err != nil {
				t.Fatal(err)
			}
			native, traces := &declarationNativeCapture{}, &declarationTraceCapture{}
			logs, metrics := &clientLogCapture{}, &aiNativeMetricCapture{}
			world := &core.World{Sigil: native, Traces: traces, OTLPLogs: logs, OTLPMetrics: metrics}
			batch := make([]*ledger.Request, 24)
			for i := range batch {
				batch[i] = fixedReq(fmt.Sprintf("session-%d", i), time.Minute)
			}
			now := batch[0].Start
			if err := w.ProjectBatch(t.Context(), now, world, batch); err != nil {
				t.Fatal(err)
			}
			if err := w.Tick(t.Context(), now.Add(time.Minute), world); err != nil {
				t.Fatal(err)
			}

			spans := make(map[string]otlp.Span)
			for _, res := range traces.resources {
				for _, sp := range res.Spans {
					spans[sp.SpanID] = sp
					if id, ok := sp.Attrs[genai.AttrToolCallID].(string); ok {
						spans[id] = sp
					}
				}
			}
			var summaries, events, durations int
			completed := map[string]time.Time{}
			for _, export := range native.exports {
				summaries += checkDelegation(t, export.Generations, spans, mode)
				for _, g := range export.Generations {
					if g.AgentName == "claude-code/explore" {
						completed[g.ConversationID] = g.EndedAt
						if failTools && g.Output[0].Parts[0].Text != "tool returned error" {
							t.Fatal("child summarised the successful result of a failed tool")
						}
					}
				}
			}
			for _, record := range logs.records {
				if record.Attrs["tool_name"] == "Agent" {
					session, _ := record.Attrs["session.id"].(string)
					if !record.Time.Equal(completed[session]) || record.Attrs["success"] != !failTools {
						t.Fatal("native event diverged from the tool result")
					}
					events++
				}
			}
			for _, res := range metrics.resources {
				for _, metric := range res.Metrics {
					for _, point := range metric.Histograms {
						if point.Attrs[genai.AttrAgentName] == "claude-code/explore" {
							if metric.Name != metricOpDurationOTLP || point.Attrs["gen_ai.agent.version"] != cfg.Agents[0].Version || point.Attrs[sigil.TagPrefix+"subagent"] != nil {
								t.Fatalf("unexpected child metric %s %v", metric.Name, point.Attrs)
							}
							durations += int(point.Count)
						}
					}
				}
			}
			if summaries == 0 || summaries >= len(batch) || events != summaries || durations != summaries {
				t.Fatalf("expected occasional matched delegations, got %d summaries, %d native events, %d durations", summaries, events, durations)
			}
		})
	}
}

func checkDelegation(t *testing.T, gens []sigil.Generation, spans map[string]otlp.Span, mode string) int {
	t.Helper()
	var child *sigil.Generation
	var call *sigil.ToolCall
	var parent int
	for i, g := range gens {
		if g.AgentName == "claude-code/explore" {
			if child != nil {
				t.Fatal("unexpected fan-out")
			}
			child = &gens[i]
		}
		for _, c := range outputToolCalls(g) {
			if c.Name == "Agent" {
				if call != nil || i+1 >= len(gens) {
					t.Fatal("duplicate or terminal Agent call")
				}
				parent, call = i, c
			}
		}
		if g.AgentName == "claude-code" && g.Tags["subagent"] != "" {
			t.Fatal("child flag leaked to parent")
		}
	}
	if call == nil && child == nil {
		return 0
	}
	if call == nil || child == nil {
		t.Fatal("unmatched Agent call or summary")
	}
	p, next := gens[parent], gens[parent+1]
	if child.ConversationID != p.ConversationID || !slices.Equal(child.ParentGenerationIDs, []string{p.ID}) ||
		child.Tags["subagent"] != "true" || child.Tags["git.branch"] != "main" || child.AgentVersion != p.AgentVersion ||
		child.EffectiveVersion != p.EffectiveVersion || child.Model != p.Model || child.Provider != p.Provider || child.Usage != (sigil.Usage{}) ||
		child.OperationName != "generateText" || child.Mode != "SYNC" || child.StopReason != "end_turn" {
		t.Fatalf("incorrect summary of %s", p.ID)
	}
	tool, root := spans[call.ID], spans[child.SpanID]
	if tool.ParentID != p.SpanID || tool.TraceID != p.TraceID || !tool.Start.Equal(p.EndedAt) || !tool.End.Equal(next.StartedAt) ||
		!child.StartedAt.Equal(tool.Start) || !child.EndedAt.Equal(tool.End) || !child.EndedAt.After(child.StartedAt) ||
		root.TraceID != child.TraceID || root.TraceID == p.TraceID || root.ParentID != "" || root.Attrs[sigil.AttrGenerationID] != child.ID ||
		root.Attrs[genai.AttrInputTokens] != nil || root.Attrs[genai.AttrOutputTokens] != nil || root.Attrs[sigil.TagPrefix+"subagent"] != nil {
		t.Fatal("Agent tool or summary trace mismatched")
	}
	var result *sigil.ToolResult
	for _, msg := range next.Input {
		for _, part := range msg.Parts {
			if part.ToolResult != nil && part.ToolResult.ToolCallID == call.ID {
				result = part.ToolResult
			}
		}
	}
	if result == nil || len(child.Output) != 1 || len(child.Output[0].Parts) != 1 || child.Output[0].Parts[0].Text != result.Content {
		t.Fatal("child must echo the matching tool result")
	}
	if mode == "metadata_only" {
		if len(call.InputJSON) != 0 || result.Content != "" {
			t.Fatal("Agent content in metadata-only capture")
		}
	} else {
		var args map[string]string
		if err := json.Unmarshal(call.InputJSON, &args); err != nil || args["subagent_type"] != "explore" || result.Content == "" {
			t.Fatal("missing delegation arguments or result")
		}
	}
	for _, attr := range []string{"gen_ai.tool.call.arguments", "gen_ai.tool.call.result"} {
		if _, present := tool.Attrs[attr]; present != (mode == "full") {
			t.Fatalf("unexpected %s capture for %s", attr, mode)
		}
	}
	return 1
}

func TestAgentToolRequiresCompletedParent(t *testing.T) {
	cfg := delegationConfig(t)
	r := fixedReq("session-3", time.Minute)
	gens, _, _, _ := buildConversation(cfg.Resource, cfg.Agents[0], r)
	if len(agentToolSummary(cfg.Agents[0], gens)) != 1 {
		t.Fatal("fixture must contain an eligible delegation")
	}
	gens, _, _, _ = buildConversationWithFailures(cfg.Resource, cfg.Agents[0], r, failCtx{providerErr: 1})
	if len(agentToolSummary(cfg.Agents[0], gens)) != 0 {
		t.Fatal("a failed provider call cannot spawn a summary")
	}
}

func TestAgentToolStableDrawAcrossRestarts(t *testing.T) {
	cfg := delegationConfig(t)
	summary := func(session string) sigil.Generation {
		r := fixedReq(session, time.Minute)
		r.AgentShapeSeed = "session-3"
		gens, _, _, _ := buildConversation(cfg.Resource, cfg.Agents[0], r)
		children := agentToolSummary(cfg.Agents[0], gens)
		if len(children) != 1 {
			t.Fatal("expected a delegation for the fixed simulation draw")
		}
		return children[0].gen
	}
	before, after := summary("original"), summary("restart")
	if before.ID == after.ID || before.TraceID == after.TraceID || before.ParentGenerationIDs[0] == after.ParentGenerationIDs[0] {
		t.Fatal("restart reused delegation identities")
	}
	if generationDraw(before) != generationDraw(after) {
		t.Fatal("delegation evaluation draw changed across restarts")
	}
}
