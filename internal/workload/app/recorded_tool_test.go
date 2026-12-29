// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"go.yaml.in/yaml/v4"
)

const recordedToolFixture = `
recorded_chats:
  capture_mode: full
  turns:
    - question: "Is the red route open?"
      replies: {planner: "Take the red route.", checker: "Red is clear."}
      tools:
        checker:
          name: lookup_route
          arguments: '{"route":"red"}'
          result: "The red route is open."
services:
  - name: planner
    type: web
    entry: true
    recorded_chat: {provider: acme, model: large}
    calls: [checker]
  - name: checker
    type: web
    recorded_chat: {provider: acme, model: small}
`

func recordedToolConfig(t *testing.T) *Config {
	t.Helper()
	cfg := &Config{}
	decoder := yaml.NewDecoder(strings.NewReader(recordedToolFixture))
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestRecordedChatToolExchange(t *testing.T) {
	cfg := recordedToolConfig(t)
	w := buildApp(t, cfg)
	traces, metrics := &coretest.TraceCapture{}, &coretest.MetricCapture{}
	world := coretest.World(metrics, nil, traces)
	world.EmitSpanMetrics = false
	now := time.Date(2026, 7, 2, 11, 0, 0, 0, time.UTC)
	r := w.m.mintOne(now, world.Shape)
	r.Duration = time.Second
	r.Calls[0].Duration = 250 * time.Millisecond
	if err := w.ProjectBatch(t.Context(), now, world, []*ledger.Request{r}); err != nil {
		t.Fatal(err)
	}
	if err := w.Tick(t.Context(), now, world); err != nil {
		t.Fatal(err)
	}

	var server, tool otlp.Span
	var chats []otlp.Span
	for _, res := range traces.Resources {
		if res.Attrs["service.name"] != "checker" {
			continue
		}
		for _, sp := range res.Spans {
			switch {
			case sp.Kind == otlp.KindServer:
				server = sp
			case sp.Attrs["gen_ai.operation.name"] == "execute_tool":
				if tool.SpanID != "" {
					t.Fatal("multiple executions of one recorded tool")
				}
				tool = sp
			case sp.Attrs["agento11y.record"] == "true":
				chats = append(chats, sp)
			}
		}
	}
	if len(chats) != 2 || tool.SpanID == "" || server.SpanID == "" {
		t.Fatalf("expected two checker chats and one execution under the server, got %d chats, tool %q, server %q", len(chats), tool.SpanID, server.SpanID)
	}
	plan, answer := chats[0], chats[1]
	if plan.Start.After(answer.Start) {
		plan, answer = answer, plan
	}
	ids := map[string]bool{server.SpanID: true}
	for _, sp := range []otlp.Span{plan, tool, answer} {
		if sp.TraceID != r.TraceID || sp.ParentID != server.SpanID || sp.Attrs["gen_ai.conversation.id"] != r.SessionID ||
			sp.Attrs["gen_ai.agent.name"] != "checker" || sp.Attrs["agento11y.record"] != "true" ||
			sp.Start.Before(server.Start) || sp.End.After(server.End) || !sp.Start.Before(sp.End) || ids[sp.SpanID] {
			t.Fatalf("span not joined and bounded: %+v", sp)
		}
		ids[sp.SpanID] = true
	}
	if plan.End.After(tool.Start) || tool.End.After(answer.Start) ||
		tool.Kind != otlp.KindInternal || tool.Attrs["gen_ai.tool.name"] != "lookup_route" ||
		tool.Attrs["gen_ai.tool.type"] != "function" {
		t.Fatalf("unexpected tool execution span: %+v", tool)
	}
	callID, _ := tool.Attrs["gen_ai.tool.call.id"].(string)
	if callID == "" {
		t.Fatal("tool span has no call ID")
	}
	planned := recordedMessages(t, plan.Attrs["gen_ai.output.messages"])
	history := recordedMessages(t, answer.Attrs["gen_ai.input.messages"])
	if len(planned) != 1 || planned[0].Role != "assistant" || planned[0].FinishReason != "tool_calls" ||
		len(planned[0].Parts) != 1 {
		t.Fatalf("missing tool call in assistant output: %+v", planned)
	}
	call := planned[0].Parts[0]
	if call.Type != "tool_call" || call.ID != callID || call.Name != "lookup_route" || string(call.Arguments) != `{"route":"red"}` {
		t.Fatalf("assistant tool call does not match span: %+v", call)
	}
	if len(history) != 3 || history[0].Role != "user" || len(history[0].Parts) != 1 ||
		history[0].Parts[0].Content != "Is the red route open?" ||
		history[1].Role != "assistant" || len(history[1].Parts) != 1 ||
		history[1].Parts[0].Type != "tool_call" || history[1].Parts[0].ID != callID ||
		history[2].Role != "tool" || len(history[2].Parts) != 1 {
		t.Fatalf("unexpected input history: %+v", history)
	}
	result := history[2].Parts[0]
	if result.Type != "tool_call_response" || result.ID != callID || result.ToolName != "lookup_route" || result.Response != "The red route is open." {
		t.Fatalf("result does not join the call: %+v", result)
	}
	if got := recordedText(t, answer.Attrs["gen_ai.output.messages"], "assistant"); got != "Red is clear." {
		t.Fatalf("unexpected final response: %q", got)
	}
	if tool.Attrs["gen_ai.tool.call.arguments"] != `{"route":"red"}` || tool.Attrs["gen_ai.tool.call.result"] != "The red route is open." {
		t.Fatalf("full capture omitted tool payloads: %+v", tool.Attrs)
	}
	var sum, count float64
	for _, p := range metrics.All() {
		if p.Labels["gen_ai_operation_name"] != "execute_tool" {
			continue
		}
		if p.Labels["gen_ai_tool_name"] != "lookup_route" || p.Labels["gen_ai_agent_name"] != "checker" ||
			p.Labels["gen_ai_provider_name"] != "acme" || p.Labels["gen_ai_request_model"] != "small" {
			t.Fatalf("tool histogram has incorrect dimensions: %v", p.Labels)
		}
		for _, k := range []string{"gen_ai_tool_call_id", "gen_ai_conversation_id", "trace_id", "session_id", "request_id"} {
			if _, exists := p.Labels[k]; exists {
				t.Fatalf("tool histogram carries high-cardinality label %q", k)
			}
		}
		switch p.Name {
		case "gen_ai_client_operation_duration_seconds_count":
			count += p.Value
		case "gen_ai_client_operation_duration_seconds_sum":
			sum += p.Value
		default:
			if !strings.HasSuffix(p.Name, "_bucket") {
				t.Fatalf("unexpected tool metric %s", p.Name)
			}
		}
	}
	if count != 1 || sum != tool.End.Sub(tool.Start).Seconds() {
		t.Fatalf("tool duration observations count=%v sum=%v, want 1 and %v", count, sum, tool.End.Sub(tool.Start).Seconds())
	}
}

func TestRecordedChatToolSignalSwitches(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		writer, traces, metrics bool
	}{
		{"both", true, true, true},
		{"traces disabled", true, false, true},
		{"no trace writer", false, true, true},
		{"metrics disabled", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := recordedToolConfig(t)
			cfg.Services[1].Signals = &NodeSignals{Traces: &tc.traces, Metrics: &tc.metrics}
			w := buildApp(t, cfg)
			w.SetChatMetadataOnly(true)
			traces, metrics := &coretest.TraceCapture{}, &coretest.MetricCapture{}
			world := coretest.World(metrics, nil, traces)
			world.EmitSpanMetrics = false
			if !tc.writer {
				world.Traces = nil
			}
			now := time.Date(2026, 7, 2, 11, 0, 0, 0, time.UTC)
			r := w.m.mintOne(now, world.Shape)
			if err := w.ProjectBatch(t.Context(), now, world, []*ledger.Request{r}); err != nil {
				t.Fatal(err)
			}
			if err := w.Tick(t.Context(), now, world); err != nil {
				t.Fatal(err)
			}
			var chatCount, toolCount int
			for _, res := range traces.Resources {
				if res.Attrs["service.name"] != "checker" {
					continue
				}
				for _, sp := range res.Spans {
					for _, attr := range []string{"gen_ai.input.messages", "gen_ai.output.messages", "gen_ai.tool.call.arguments", "gen_ai.tool.call.result"} {
						if _, exists := sp.Attrs[attr]; exists {
							t.Fatalf("metadata-only span contains %s", attr)
						}
					}
					switch sp.Attrs["gen_ai.operation.name"] {
					case "chat":
						chatCount++
						for _, attr := range []string{"gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens"} {
							if tokens, ok := sp.Attrs[attr].(int64); !ok || tokens <= 0 {
								t.Fatalf("capture opt-out removed %s from %s", attr, sp.Name)
							}
						}
					case "execute_tool":
						toolCount++
						if sp.Attrs["gen_ai.tool.name"] != "lookup_route" ||
							sp.Attrs["gen_ai.tool.call.id"] == "" || sp.Attrs["gen_ai.tool.call.id"] == nil {
							t.Fatalf("capture opt-out removed tool identity: %+v", sp.Attrs)
						}
					}
				}
			}
			if tc.writer && tc.traces {
				if chatCount != 2 || toolCount != 1 {
					t.Fatalf("expected two chats and a tool span, got %d and %d", chatCount, toolCount)
				}
			} else if chatCount != 0 || toolCount != 0 {
				t.Fatalf("trace collection disabled, got %d chats and %d tool spans", chatCount, toolCount)
			}
			var count float64
			for _, p := range metrics.All() {
				if p.Labels["gen_ai_tool_name"] == "lookup_route" && p.Labels["gen_ai_operation_name"] == "execute_tool" &&
					p.Name == "gen_ai_client_operation_duration_seconds_count" {
					count += p.Value
				}
			}
			if tc.metrics && count != 1 || !tc.metrics && count != 0 {
				t.Fatalf("tool observation count %v with metrics enabled = %t", count, tc.metrics)
			}
		})
	}
}

func TestRecordedChatRejectsInvalidToolDeclarations(t *testing.T) {
	for _, tc := range []struct {
		name, service string
		tool          RecordedTool
		want          string
	}{
		{"unrecorded service", "missing", RecordedTool{"search", "{}", "found"}, "without recorded_chat"},
		{"blank name", "checker", RecordedTool{"", "{}", "found"}, "literal tool name"},
		{"array arguments", "checker", RecordedTool{"search", "[]", "found"}, "JSON tool argument object"},
		{"malformed arguments", "checker", RecordedTool{"search", "{", "found"}, "JSON tool argument object"},
		{"oversized arguments", "checker", RecordedTool{"search", `{"key":"` + strings.Repeat("a", 4096) + `"}`, "found"}, "4096 bytes"},
		{"missing result", "checker", RecordedTool{"search", "{}", "  "}, "nonblank result"},
		{"oversized result", "checker", RecordedTool{"search", "{}", strings.Repeat("a", 4097)}, "4096 bytes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := recordedToolConfig(t)
			cfg.RecordedChats.Turns[0].Tools = map[string]RecordedTool{tc.service: tc.tool}
			binding := core.Binding{Name: "reader", Env: coretest.Env(), Cluster: coretest.Cluster()}
			if _, err := Registration().AgentDeclarations(cfg, binding); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("discovery validation returned %v, want %q", err, tc.want)
			}
			if _, err := Registration().Build(cfg, binding); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("build validation returned %v, want %q", err, tc.want)
			}
		})
	}
}

type observedRecordedMessage struct {
	Role         string
	FinishReason string `json:"finish_reason"`
	Parts        []struct {
		Type, Name, ID, Content, Response string
		ToolName                          string `json:"agento11y.tool_name"`
		Arguments                         json.RawMessage
	}
}

func recordedMessages(t *testing.T, raw any) []observedRecordedMessage {
	t.Helper()
	var messages []observedRecordedMessage
	if text, ok := raw.(string); !ok || json.Unmarshal([]byte(text), &messages) != nil {
		t.Fatalf("invalid message attribute: %v", raw)
	}
	return messages
}
