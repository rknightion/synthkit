// SPDX-License-Identifier: AGPL-3.0-only

package aiagent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/semconv"
	"github.com/rknightion/synthkit/internal/sigil"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// The launcher and the coding client see the same turns. Never draw a second session.
func (w *Workload) codingEvents(a AgentDecl, gens []sigil.Generation, failedTools map[string]bool) otlp.LogResource {
	service := "codex"
	if a.Archetype == archCodingClaudeCode {
		service = "claude-code"
	}
	resource := otlp.LogResource{Attrs: map[string]any{semconv.AttrServiceName: service}}
	if service == "claude-code" {
		w.client.Add("claude_code.session.count", nil, 1)
	}
	for i, g := range gens {
		if g.AgentName != a.Name {
			continue
		}
		u := g.Usage
		event := func(name string, attrs map[string]any) {
			resource.Records = append(resource.Records, otlp.LogRecord{Time: g.EndedAt, ObservedTime: g.EndedAt, Severity: otlp.SeverityInfo, EventName: name, Body: name, Attrs: attrs, TraceID: g.TraceID, SpanID: g.SpanID})
		}
		if service == "claude-code" {
			fresh := u.Input - u.CacheRead - u.CacheWrite
			for kind, n := range map[string]int64{"input": fresh, "output": u.Output, "cacheRead": u.CacheRead, "cacheCreation": u.CacheWrite} {
				if n > 0 {
					w.client.Add("claude_code.token.usage", map[string]string{"model": g.Model, "type": kind}, float64(n))
				}
			}
			if g.Provider == "anthropic" && g.Model == "claude-sonnet-4-6" {
				// Standard direct API rates, five-minute cache writes. See signals/sigil.md.
				usd := (3*float64(fresh) + 15*float64(u.Output) + 0.30*float64(u.CacheRead) + 3.75*float64(u.CacheWrite)) / 1e6
				w.client.Add("claude_code.cost.usage", map[string]string{"model": g.Model}, usd)
			}
		} else if g.CallError == "" {
			event("codex.sse_event", map[string]any{"event.name": "codex.sse_event", "event.kind": "response.completed", "input_token_count": fmt.Sprint(u.Input), "output_token_count": fmt.Sprint(u.Output), "cached_token_count": u.CacheRead, "reasoning_token_count": u.Reasoning, "tool_token_count": fmt.Sprint(u.Total)})
		}
		if g.CallError != "" {
			continue
		}
		for _, call := range outputToolCalls(g) {
			if service == "codex" {
				w.client.Add("codex.tool.call", map[string]string{"tool": call.Name, "success": "true"}, 1)
				event("codex.tool_result", map[string]any{"event.name": "codex.tool_result", "tool_name": call.Name, "success": "true", "call_id": call.ID})
				continue
			}
			attrs := map[string]any{"event.name": "tool_result", "tool_name": call.Name, "success": !failedTools[call.ID], "session.id": g.ConversationID}
			if strings.HasPrefix(call.Name, "mcp__") {
				attrs["mcp_server_scope"] = "project"
				attrs["tool_name"] = "mcp_tool"
				if w.cfg.OTel.ToolDetails {
					attrs["tool_name"] = call.Name
				}
			}
			event("claude_code.tool_result", attrs)
			if a.AgentToolSummaries && call.Name == "Agent" && i+1 < len(gens) {
				record := &resource.Records[len(resource.Records)-1]
				record.Time, record.ObservedTime = gens[i+1].StartedAt, gens[i+1].StartedAt
			}
		}
	}
	return resource
}

func (w *Workload) flushClients(ctx context.Context, now time.Time, world *core.World) error {
	if w.client == nil || world.OTLPMetrics == nil {
		return nil
	}
	if w.clientStart.IsZero() {
		w.clientStart = now
	}
	var resources []otlp.MetricResource
	for _, s := range w.client.Collect(now) {
		service, unit := "claude-code", ""
		switch s.Name {
		case "codex.tool.call":
			service = "codex"
		case "claude_code.token.usage":
			unit = "tokens"
		case "claude_code.cost.usage":
			unit = "USD"
		}
		attrs := map[string]any{}
		for k, v := range s.Labels {
			attrs[k] = v
		}
		point := otlp.NumberPoint{Attrs: attrs, Value: s.Value, Start: w.clientStart, Time: now}
		metric := otlp.Metric{Name: s.Name, Unit: unit, Kind: otlp.MetricSum, Monotonic: true, Temporality: otlp.TemporalityCumulative, Numbers: []otlp.NumberPoint{point}}
		resources = append(resources, otlp.MetricResource{Attrs: map[string]any{semconv.AttrServiceName: service}, Metrics: []otlp.Metric{metric}})
	}
	if len(resources) == 0 {
		return nil
	}
	return world.OTLPMetrics.Write(ctx, resources)
}

// Choose a declared MCP file reader per session for the corpus read operation. Match the
// following result by call ID so both transports retain the same tool identity.
func bindFileReader(a AgentDecl, turns []sigil.AssembledTurn, draw string) {
	if a.Archetype != archCodingClaudeCode {
		return
	}
	var readers []string
	for _, tool := range a.Tools {
		if strings.HasPrefix(tool, "mcp__") && strings.HasSuffix(tool, "__read") {
			readers = append(readers, tool)
		}
	}
	if len(readers) == 0 {
		return
	}
	tool := readers[seedHash(draw, "mcp-reader")%uint64(len(readers))]
	ids := map[string]bool{}
	for _, turn := range turns {
		for _, msg := range turn.Output {
			for _, p := range msg.Parts {
				if c := p.ToolCall; c != nil && c.Name == "Read" {
					c.Name = tool
					ids[c.ID] = true
				}
			}
		}
	}
	for _, turn := range turns {
		for _, msg := range turn.Input {
			for _, p := range msg.Parts {
				if r := p.ToolResult; r != nil && ids[r.ToolCallID] {
					r.Name = tool
				}
			}
		}
	}
}
