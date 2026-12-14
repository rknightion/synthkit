// SPDX-License-Identifier: AGPL-3.0-only

package aiagent

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sigil"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// metricObs is one per-turn metric observation the workload accumulates into its state.State from
// ProjectBatch (R-M4: ProjectBatch ACCUMULATES, Tick FLUSHES). It carries the identity + the values
// for a single generation turn (plus its execute_tool durations). It deliberately holds only the
// data the metric renderer needs — never high-card ids.
type metricObs struct {
	agentName      string
	agentVersion   string
	operation      string // generateText | streamText
	provider       string
	model          string
	streaming      bool
	inputSemantics string
	tags           map[string]string // configured client/context tags, not generation-only metadata

	inputTokens     int64
	outputTokens    int64
	cacheReadTokens int64
	cacheWriteTok   int64
	reasoningTokens int64

	opDurationSec float64
	toolCalls     int
	ttfbSec       float64 // time-to-first-token (streaming only; 0 ⇒ not observed)

	// error_type / error_category for a failed generation (provider_call_error failure mode). Both
	// empty ⇒ success: the operation_duration observation carries NO error labels (I13).
	errorType     string
	errorCategory string

	// per-tool execute_tool durations, keyed by tool name.
	toolDurations []toolDur
}

type toolDur struct {
	name, skill string
	sec         float64
	failed      bool
}

// turnArtifacts is the per-turn root id triple shared by Lane A (Generation.TraceID/SpanID) and
// Lane B (the root generateText/streamText span). One source per turn. envSpanID is the general
// archetype's `agents.base` envelope span id for the turn — minted here (not inside traces.go) so
// the orchestration fan-out can parent sub-agent spans under the SAME envelope (R-orch1). Coding
// turns ignore it.
type turnArtifacts struct {
	traceID      string
	rootSpanID   string
	envSpanID    string
	skillCallID  string
	agentToolEnd time.Time
	start, end   time.Time
}

// Explicit requests without a separate draw seed retain their fixed-input shape.
func sessionDraw(r *ledger.Request) string     { return cmp.Or(r.AgentShapeSeed, r.SessionID) }
func generationDraw(g sigil.Generation) string { return cmp.Or(g.ShapeSeed, g.ID) }

// buildConversation builds all three lanes for one conversation Request. It is the per-conversation
// fan-out core (R-B2): it derives the turn count deterministically from the session draw, assembles the
// content via sigil.AssembleConversation, mints a per-turn trace_id + root span_id from the ledger,
// and slots per-turn timestamps within [r.RenderStart(), r.RenderStart()+r.Duration] so the LAST
// turn ends ≈ r.Start (backdated). The returned Generations carry TraceID/SpanID EQUAL to that
// turn's root span ids (so Lane A and Lane B share one source per turn). traces.go turns the same
// per-turn artifacts into the Lane B span tree; metrics.go consumes the metricObs.
//
// The archetype layer (archetypes.go) post-processes the Generations/WorkflowSteps in place for
// per-archetype behaviour (parent_generation_ids, codex metadata, terminal verdict, single-shot).
func buildConversation(res ResourceID, agent AgentDecl, r *ledger.Request) (gens []sigil.Generation, steps []sigil.WorkflowStep, spans []otlp.Resource, obs []metricObs) {
	turns := TurnCount(agent, sessionDraw(r))
	seed := seedHash(sessionDraw(r), "assemble")
	assembled := sigil.AssembleConversation(seed, agent.Archetype, turns)
	bindFileReader(agent, assembled, sessionDraw(r))
	if len(assembled) == 0 {
		return nil, nil, nil, nil
	}

	op := sigil.OpGenerateText
	mode := sigil.ModeSync
	if agent.Streaming {
		op = sigil.OpStreamText
		mode = sigil.ModeStream
	}

	arts := slotTurns(r, len(assembled))
	if agent.SkillLoads {
		addSkillLoad(agent, r.SessionID, assembled, arts)
	}

	if agent.AgentToolSummaries {
		addAgentTool(agent, r, assembled, arts)
	}

	gens = make([]sigil.Generation, 0, len(assembled))
	allObs := make([]metricObs, 0, len(assembled))

	for i, at := range assembled {
		art := arts[i]
		gen := buildGeneration(agent, r, at, art, op, mode, i, len(assembled))
		gens = append(gens, gen)
		allObs = append(allObs, observeForTurn(agent, gen, art, op, sessionDraw(r)))
	}

	// Per-archetype layer: stamp metadata, wire workflow steps, enforce single-shot / terminal-verdict
	// invariants (in place on gens; may append steps).
	steps = applyArchetype(agent, r, gens, arts)

	// Lane B span tree for the orchestrator / normal turns — built from the same per-turn artifacts +
	// generations (after the archetype layer so parent_generation_ids land on the spans too).
	spans = buildTraceResources(res, agent, r, gens, arts)

	// True orchestration fan-out (general_orchestration): spawn sub-agent generations under distinct
	// agent_names, parented to the orchestrator turn that delegates to them, with their own Lane B
	// spans (sigil.<peer> scope) + Lane C observations. No-op for every other archetype (R-orch1).
	if subs := buildOrchestrationFanout(agent, r, gens, arts); len(subs) > 0 {
		spans = append(spans, subAgentResources(res, agent, r, subs)...)
		for i := range subs {
			gens = append(gens, subs[i].gen)
			allObs = append(allObs, subs[i].obs)
		}
	}

	// Coding sub-agent fan-out (coding_claude_code): the same mechanism as orchestration fan-out
	// above, attributing claude-code's declared Subagents under distinct `claude-code/<subagent>`
	// agent_names so their activity is attributable (SKT-0001 AC#2). No-op for every other
	// archetype, or when the agent declares no Subagents.
	if subs := buildCodingSubagentFanout(agent, r, gens, arts); len(subs) > 0 {
		spans = append(spans, subAgentResources(res, agent, r, subs)...)
		for i := range subs {
			gens = append(gens, subs[i].gen)
			allObs = append(allObs, subs[i].obs)
		}
	}

	return gens, steps, spans, allObs
}

// slotTurns computes per-turn time windows + per-turn id triples within the conversation's backdated
// window so the LAST turn ends ≈ r.Start (= r.RenderStart()+r.Duration). Turns are laid out
// sequentially across the window; each turn gets a fresh ledger trace_id + root span_id (I9).
func slotTurns(r *ledger.Request, n int) []turnArtifacts {
	base := r.RenderStart()
	dur := r.Duration
	if dur <= 0 {
		dur = time.Duration(n) * time.Second
	}
	step := dur / time.Duration(maxInt(n, 1))
	if step <= 0 {
		step = time.Millisecond
	}
	out := make([]turnArtifacts, n)
	for i := range out {
		ts := base.Add(step * time.Duration(i))
		te := ts.Add(step)
		end := base.Add(dur)
		if te.After(end) || i == n-1 {
			te = end
		}
		if !te.After(ts) {
			te = ts.Add(time.Millisecond)
		}
		out[i] = turnArtifacts{
			traceID:    ledger.TraceIDFromSeed(r.SessionID, fmt.Sprintf("turn-%d", i)),
			rootSpanID: ledger.SpanIDFromSeed(r.SessionID, fmt.Sprintf("turn-%d-root", i)),
			envSpanID:  ledger.SpanIDFromSeed(r.SessionID, fmt.Sprintf("turn-%d-envelope", i)),
			start:      ts,
			end:        te,
		}
	}
	return out
}

// buildGeneration populates one sigil.Generation for turn i. The Generation's TraceID/SpanID equal
// the turn's root span ids (the load-bearing R-B2 invariant). Usage follows the archetype token law
// (coding: monotonic-growing cache_read across turns + tiny fresh input; general: modest in/out).
func buildGeneration(agent AgentDecl, r *ledger.Request, at sigil.AssembledTurn, art turnArtifacts, op, mode string, turnIdx, totalTurns int) sigil.Generation {
	genID := uuidLike(r.SessionID, fmt.Sprintf("gen-%d", turnIdx))
	usage := tokenLaw(agent, sessionDraw(r), turnIdx, totalTurns, at)

	gen := sigil.Generation{
		ID:               genID,
		ShapeSeed:        uuidLike(sessionDraw(r), fmt.Sprintf("gen-%d", turnIdx)),
		ConversationID:   r.SessionID,
		OperationName:    op,
		Mode:             mode,
		TraceID:          art.traceID,    // == Lane B root span TraceID (R-B2)
		SpanID:           art.rootSpanID, // == Lane B root span SpanID (R-B2)
		Provider:         r.Provider,
		Model:            r.Model,
		ResponseID:       uuidLike(r.SessionID, fmt.Sprintf("resp-%d", turnIdx)),
		ResponseModel:    r.Model,
		SystemPrompt:     at.SystemPrompt,
		Input:            at.Input,
		Output:           at.Output,
		Tools:            at.Tools,
		Usage:            usage,
		StopReason:       at.StopReason,
		StartedAt:        art.start,
		EndedAt:          art.end,
		Tags:             agent.Tags,
		AgentName:        agent.Name,
		AgentVersion:     agent.Version,
		EffectiveVersion: sigil.EffectiveVersion(at.SystemPrompt),
		Metadata:         baseMetadata(agent),
	}

	if sigil.IsCoding(agent.Archetype) && agent.Archetype != archCodingClaudeCode && agent.Archetype != archCodingCodex {
		gen.EffectiveVersion = ""
		if version := strings.TrimSpace(agent.Version); version != "" {
			gen.EffectiveVersion = fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(version)))
		}
	}
	gen.Metadata[sigil.MetadataUserID] = userID(agent, r)
	if agent.Archetype == sigil.ArchetypeCodingKiroCLI {
		gen.Provider, gen.Model, gen.ResponseModel = "kiro", "unknown", ""
		gen.SystemPrompt, gen.StopReason = "", ""
		gen.Metadata["kiro.capture_source"] = "hooks"
		gen.Metadata["kiro.assistant_text_available"] = false
		gen.Metadata["kiro.usage_available"] = false
		gen.Metadata["kiro.model_reported"] = false
		gen.Metadata["kiro.tool_timing_available"] = false
		calls := outputToolCalls(gen)
		gen.Metadata["kiro.tool_count"] = len(calls)
		gen.Output = nil
		for _, call := range calls {
			gen.Output = append(gen.Output, sigil.Message{Role: sigil.RoleAssistant, Parts: []sigil.Part{{ToolCall: call, ProviderType: "tool_call"}}})
		}
	}
	// The Claude mapper declares thinking; the pinned Codex mapper does not.
	if agent.Archetype == sigil.ArchetypeCodingClaudeCode {
		te := true
		gen.ThinkingEnabled = &te
	}
	return gen
}

// baseMetadata stamps the sigil sdk + capture-mode metadata every generation carries.
func baseMetadata(agent AgentDecl) map[string]any {
	md := map[string]any{
		sigil.AttrSDKName: agent.SDK,
	}
	if agent.CaptureMode != "" {
		md["content_capture_mode"] = agent.CaptureMode
	}
	return md
}

// tokenLaw computes Usage per the archetype token shape:
//   - coding: tiny fresh input (1..6), monotonically-growing cache_read across turns, modest output,
//     a cache_write on the first turn (prompt caching), reasoning tokens (extended thinking).
//   - general: modest input/output, minimal cache.
func tokenLaw(agent AgentDecl, convID string, turnIdx, totalTurns int, at sigil.AssembledTurn) sigil.Usage {
	if sigil.IsCoding(agent.Archetype) {
		input := int64(1 + int(seedUnit(convID, fmt.Sprintf("in-%d", turnIdx))*6)) // 1..6
		// cache_read grows monotonically across turns (the conversation history is cached).
		base := int64(8000 + int(seedUnit(convID, "cacheBase")*40000))
		grow := int64(turnIdx) * int64(4000+int(seedUnit(convID, "cacheGrow")*12000))
		cacheRead := base + grow
		output := int64(80 + int(seedUnit(convID, fmt.Sprintf("out-%d", turnIdx))*900))
		var cacheWrite int64
		if turnIdx == 0 && agent.Archetype == sigil.ArchetypeCodingClaudeCode {
			cacheWrite = int64(2000 + int(seedUnit(convID, "cw")*6000))
		}
		reasoning := int64(0)
		if at.StopReason == "tool_use" || seedUnit(convID, fmt.Sprintf("reason-%d", turnIdx)) < 0.5 {
			reasoning = int64(200 + int(seedUnit(convID, fmt.Sprintf("rt-%d", turnIdx))*2000))
		}
		switch agent.Archetype {
		case sigil.ArchetypeCodingKiroCLI:
			return sigil.Usage{}
		case sigil.ArchetypeCodingVibe:
			return sigil.Usage{Input: input + cacheRead, Output: output, Total: input + cacheRead + output}
		case sigil.ArchetypeCodingPi:
			return sigil.Usage{Input: input, Output: output + reasoning, Reasoning: reasoning, CacheRead: cacheRead, Total: input + cacheRead + output + reasoning}
		case sigil.ArchetypeCodingCursor, sigil.ArchetypeCodingAntigravity:
			reasoning = 0
		}
		// Input is inclusive; reasoning is an explanatory output subset, not an
		// extra billable bucket. Both released coding mappers mark inclusive input.
		input += cacheRead + cacheWrite
		output += reasoning
		semantics := ""
		switch agent.Archetype {
		case sigil.ArchetypeCodingClaudeCode, sigil.ArchetypeCodingCodex, sigil.ArchetypeCodingAntigravity, sigil.ArchetypeCodingOpenCode:
			semantics = sigil.InputSemanticsInclusive
		}
		total := input + output
		return sigil.Usage{
			Input:          input,
			Output:         output,
			InputSemantics: semantics,
			CacheRead:      cacheRead,
			CacheWrite:     cacheWrite,
			Reasoning:      reasoning,
			Total:          total,
		}
	}
	// general: modest input/output, minimal cache.
	input := int64(200 + int(seedUnit(convID, fmt.Sprintf("gin-%d", turnIdx))*1500))
	output := int64(50 + int(seedUnit(convID, fmt.Sprintf("gout-%d", turnIdx))*800))
	semantics := ""
	// Pinned Python usage adapters normalize provider payloads to inclusive.
	if agent.SDK == sigil.SDKPython {
		switch agent.Provider {
		case "anthropic", "openai", "bedrock", "gemini":
			semantics = sigil.InputSemanticsInclusive
		}
	}
	return sigil.Usage{Input: input, Output: output, Total: input + output, InputSemantics: semantics}
}

// observeForTurn builds the metric observation for one generation turn.
func observeForTurn(agent AgentDecl, gen sigil.Generation, art turnArtifacts, op, draw string) metricObs {
	o := metricObs{
		agentName:       agent.Name,
		agentVersion:    agent.Version,
		operation:       op,
		provider:        gen.Provider,
		model:           gen.Model,
		streaming:       agent.Streaming,
		inputSemantics:  gen.Usage.InputSemantics,
		tags:            agent.Tags,
		inputTokens:     gen.Usage.Input,
		outputTokens:    gen.Usage.Output,
		cacheReadTokens: gen.Usage.CacheRead,
		cacheWriteTok:   gen.Usage.CacheWrite,
		reasoningTokens: gen.Usage.Reasoning,
		opDurationSec:   art.end.Sub(art.start).Seconds(),
		toolCalls:       countOutputToolCalls(gen),
	}
	if o.opDurationSec <= 0 {
		o.opDurationSec = 0.001
	}
	if agent.Streaming {
		// time-to-first-token: a fraction of the op duration.
		o.ttfbSec = o.opDurationSec * (0.05 + seedUnit(draw, generationDraw(gen))*0.2)
		if o.ttfbSec <= 0 {
			o.ttfbSec = 0.001
		}
	}
	// per-tool durations: split a slice of the op window across the tool calls.
	o.toolDurations = toolDurations(gen, art, o.opDurationSec)
	if agent.Archetype == sigil.ArchetypeCodingKiroCLI {
		for i := range o.toolDurations {
			o.toolDurations[i].sec = 0
		}
	}
	return o
}

// toolDurations derives a plausible per-execute_tool duration for each tool_call in the generation
// output, deterministically from the generation id.
func toolDurations(gen sigil.Generation, art turnArtifacts, opSec float64) []toolDur {
	var out []toolDur
	idx := 0
	for _, msg := range gen.Output {
		for _, p := range msg.Parts {
			if p.ToolCall != nil {
				frac := 0.05 + seedUnit(generationDraw(gen), fmt.Sprintf("tool-%d", idx))*0.3
				sec := opSec * frac
				if p.ToolCall.Name == "Agent" && !art.agentToolEnd.IsZero() {
					sec = art.agentToolEnd.Sub(art.end).Seconds()
				}
				out = append(out, toolDur{name: p.ToolCall.Name, skill: art.skillName(p.ToolCall), sec: sec})
				idx++
			}
		}
	}
	return out
}

// countOutputToolCalls counts tool_call parts in a generation's output messages.
func countOutputToolCalls(gen sigil.Generation) int {
	n := 0
	for _, msg := range gen.Output {
		for _, p := range msg.Parts {
			if p.ToolCall != nil {
				n++
			}
		}
	}
	return n
}

// uuidLike derives a stable uuid-shaped id from (convID, salt). Deterministic per conversation
// (not a request-scoped trace/span id — those come from the ledger). Used for generation/response
// ids, which are sigil-domain identifiers, not W3C trace ids.
func uuidLike(convID, salt string) string {
	h1 := seedHash(convID, salt)
	h2 := seedHash(convID, salt+"-2")
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		uint32(h1>>32), uint16(h1>>16), uint16(h1), uint16(h2>>48), h2&0xffffffffffff)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
