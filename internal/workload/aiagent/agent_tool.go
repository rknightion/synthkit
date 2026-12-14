// SPDX-License-Identifier: AGPL-3.0-only

package aiagent

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sigil"
)

func validateAgentTool(a AgentDecl) error {
	if a.Archetype != archCodingClaudeCode || a.SDK != sigil.SDKGo || !slices.Contains(a.Tools, "Agent") || len(a.Subagents) == 0 {
		return fmt.Errorf("ai_agent: agent_tool_summaries requires coding_claude_code with sdk-go, the Agent tool and subagents")
	}
	for _, peer := range a.Subagents {
		// The launcher lowercases subagent_type. Keep the declared names
		// identical to the emitted names and metric tag lookup keys.
		if peer == "" || strings.ToLower(strings.TrimSpace(peer)) != peer {
			return fmt.Errorf("ai_agent: agent_tool_summaries requires nonempty lowercase subagents without surrounding whitespace")
		}
	}
	return nil
}

// Model an occasional synchronous delegation, at most one per session. Keep
// the final turn free of new calls: the result belongs in the next input.
func addAgentTool(a AgentDecl, r *ledger.Request, turns []sigil.AssembledTurn, arts []turnArtifacts) {
	if seedUnit(sessionDraw(r), "agent-tool") >= 1.0/3 {
		return
	}
	for i := 0; i+1 < len(turns); i++ {
		turn, art := &turns[i], &arts[i]
		if turn.ToolCalls == 0 {
			continue
		}
		peer := a.Subagents[seedHash(sessionDraw(r), "agent-peer")%uint64(len(a.Subagents))]
		args, _ := json.Marshal(map[string]string{
			"subagent_type": peer,
			"description":   "Locate related regression tests",
			"prompt":        "Find the closest existing test for this change and report any gaps. Do not edit files.",
		})
		id := "toolu_" + ledger.SpanIDFromSeed(r.SessionID, "agent-tool")[:12]
		out := &turn.Output[len(turn.Output)-1]
		out.Parts = append(out.Parts, sigil.Part{
			ProviderType: "tool_call",
			ToolCall:     &sigil.ToolCall{ID: id, Name: "Agent", InputJSON: args},
		})
		turn.ToolCalls++
		result := &turns[i+1].Input[0]
		result.Parts = append(result.Parts, sigil.Part{
			ProviderType: "tool_result",
			ToolResult:   &sigil.ToolResult{ToolCallID: id, Name: "Agent", Content: "The table-driven tests cover whole quantities. Add a case for rounding a fractional quantity at the boundary."},
		})
		// Reserve half this turn's slot for the tool after the model completes.
		art.agentToolEnd = art.end
		art.end = art.start.Add(art.end.Sub(art.start) / 2)
		return
	}
}

// The launcher fallback summarises a matched Agent result, including an error
// result, after tool failures have been projected. There is no second model
// request or measured token usage. Only the tool span uses the parent trace.
func agentToolSummary(a AgentDecl, gens []sigil.Generation) []subAgentGen {
	for i := 0; i+1 < len(gens); i++ {
		p, next := gens[i], gens[i+1]
		if p.CallError != "" {
			continue
		}
		for _, call := range outputToolCalls(p) {
			if call.Name != "Agent" {
				continue
			}
			var args struct {
				Peer string `json:"subagent_type"`
			}
			content := toolResultFor(next.Input, call.ID)
			if content == "" || json.Unmarshal(call.InputJSON, &args) != nil || !slices.Contains(a.Subagents, args.Peer) {
				continue
			}
			id := uuidLike(p.ConversationID, "subagent:"+call.ID)
			tags := make(map[string]string, len(p.Tags)+1)
			maps.Copy(tags, p.Tags)
			tags["subagent"] = "true"
			gen := sigil.Generation{
				ID: id, ConversationID: p.ConversationID, ParentGenerationIDs: []string{p.ID},
				ShapeSeed: uuidLike(generationDraw(p), "agent-summary:"+args.Peer),
				AgentName: p.AgentName + "/" + args.Peer, AgentVersion: p.AgentVersion, EffectiveVersion: p.EffectiveVersion,
				OperationName: sigil.OpGenerateText, Mode: sigil.ModeSync, StopReason: "end_turn",
				Provider: p.Provider, Model: p.Model, Tags: tags, Metadata: maps.Clone(p.Metadata),
				TraceID: ledger.TraceIDFromSeed(id, "root"), SpanID: ledger.SpanIDFromSeed(id, "root"),
				StartedAt: p.EndedAt, EndedAt: next.StartedAt,
				Output: []sigil.Message{{Role: sigil.RoleAssistant, Parts: []sigil.Part{{Text: content}}}},
			}
			obs := metricObs{
				agentName: gen.AgentName, agentVersion: gen.AgentVersion, operation: gen.OperationName,
				provider: gen.Provider, model: gen.Model, tags: a.Tags,
				opDurationSec: gen.EndedAt.Sub(gen.StartedAt).Seconds(),
			}
			return []subAgentGen{{gen: gen, obs: obs}}
		}
	}
	return nil
}
