// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/ledger"
	"go.yaml.in/yaml/v4"
)

const recordedVersionFixture = `
recorded_chats:
  capture_mode: full
  turns:
    - question: "Is red open?"
      replies: {planner: "The red route is open."}
      alternative_replies: {planner: "Red is open."}
      tools:
        planner: {name: lookup_route, arguments: '{"route":"red"}', result: "Open"}
    - question: "Is blue open?"
      replies: {planner: "The blue route is closed."}
      alternative_replies: {planner: "Blue is closed."}
services:
  - name: planner
    type: web
    entry: true
    version: 2.0.0
    recorded_chat:
      provider: acme
      model: large
      version: 3.1.0
      instructions: "Give a full answer."
      alternative:
        version: 3.2.0
        instructions: 'Answer in "brief".'
`

func recordedVersionConfig(t *testing.T) *Config {
	t.Helper()
	cfg := &Config{}
	decoder := yaml.NewDecoder(strings.NewReader(recordedVersionFixture))
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestRecordedChatVersions(t *testing.T) {
	full := projectChatVersions(t, false)
	if metadata := projectChatVersions(t, true); !slices.Equal(full, metadata) {
		t.Fatal("disabling content changed agent selection or token usage")
	}
}

func projectChatVersions(t *testing.T, metadataOnly bool) []string {
	t.Helper()
	w := buildApp(t, recordedVersionConfig(t))
	w.SetChatMetadataOnly(metadataOnly)
	traces, metrics := &coretest.TraceCapture{}, &coretest.MetricCapture{}
	world := coretest.World(metrics, nil, traces)
	world.EmitSpanMetrics = false
	now := time.Date(2026, 7, 2, 11, 0, 0, 0, time.UTC)
	requests := make([]*ledger.Request, 16)
	for i := range requests {
		r := w.m.mintOne(now, world.Shape)
		r.SpanID = fmt.Sprintf("%016x", i+1)
		requests[i] = r
	}
	if err := w.ProjectBatch(t.Context(), now, world, requests); err != nil {
		t.Fatal(err)
	}
	if err := w.Tick(t.Context(), now, world); err != nil {
		t.Fatal(err)
	}
	instructions := map[string]string{"3.1.0": "Give a full answer.", "3.2.0": `Answer in "brief".`}
	replies := map[string]map[string]string{
		"3.1.0": {"Is red open?": "The red route is open.", "Is blue open?": "The blue route is closed."},
		"3.2.0": {"Is red open?": "Red is open.", "Is blue open?": "Blue is closed."},
	}
	seen := map[string]bool{}
	byTrace := map[string]string{}
	wantMetrics := map[string]float64{}
	var usage []string
	for _, res := range traces.Resources {
		for _, sp := range res.Spans {
			a := sp.Attrs
			if a["agento11y.record"] == nil {
				continue
			}
			version, _ := a["gen_ai.agent.version"].(string)
			if instructions[version] == "" || a["gen_ai.agent.name"] != "planner" || res.Attrs["service.version"] != "2.0.0" {
				t.Fatalf("agent release must be independent of service version: %v / %v", a, res.Attrs)
			}
			if prev := byTrace[sp.TraceID]; prev != "" && prev != version {
				t.Fatalf("version changed during a tool exchange from %s to %s", prev, version)
			}
			byTrace[sp.TraceID] = version
			op := a["gen_ai.operation.name"].(string)
			wantMetrics[version+"/"+op]++
			usage = append(usage, fmt.Sprint(version, op, a["gen_ai.usage.input_tokens"], a["gen_ai.usage.output_tokens"]))
			if op == "chat" {
				for _, kind := range []string{"input", "output"} {
					wantMetrics[version+"/"+kind] += float64(a["gen_ai.usage."+kind+"_tokens"].(int64))
				}
			}
			if metadataOnly {
				for _, key := range []string{"gen_ai.system_instructions", "gen_ai.input.messages", "gen_ai.output.messages", "gen_ai.tool.call.arguments", "gen_ai.tool.call.result"} {
					if _, exists := a[key]; exists {
						t.Fatalf("content present in metadata-only span: %s", key)
					}
				}
				continue
			}
			if op == "execute_tool" {
				if a["gen_ai.system_instructions"] != nil {
					t.Fatal("tool span exposes model instructions")
				}
				continue
			}
			var parts []struct{ Type, Content string }
			raw, ok := a["gen_ai.system_instructions"].(string)
			if !ok || json.Unmarshal([]byte(raw), &parts) != nil || len(parts) != 1 || parts[0].Type != "text" || parts[0].Content != instructions[version] {
				t.Fatalf("unexpected system instructions for %s: %v", version, raw)
			}
			history := recordedMessages(t, a["gen_ai.input.messages"])
			question := history[0].Parts[0].Content
			if len(history) == 1 && a["gen_ai.usage.input_tokens"] != int64((len(question)+len(instructions[version])+3)/4) {
				t.Fatalf("prompt token count omits instructions: %v", a)
			}
			if a["gen_ai.response.finish_reasons"] == nil {
				if reply := recordedText(t, a["gen_ai.output.messages"], "assistant"); reply != replies[version][question] {
					t.Fatalf("wrong %s answer to %q: %s", version, question, reply)
				}
				seen[version+"/"+question] = true
			}
		}
	}
	if len(byTrace) != len(requests) || !metadataOnly && len(seen) != 4 {
		t.Fatalf("both versions must answer both questions across %d traces: %v", len(byTrace), seen)
	}
	gotMetrics := map[string]float64{}
	for _, p := range metrics.All() {
		version := p.Labels["gen_ai_agent_version"]
		switch p.Name {
		case "gen_ai_client_operation_duration_seconds_count":
			gotMetrics[version+"/"+p.Labels["gen_ai_operation_name"]] += p.Value
		case "gen_ai_client_token_usage_sum":
			gotMetrics[version+"/"+p.Labels["gen_ai_token_type"]] += p.Value
		}
	}
	if !maps.Equal(gotMetrics, wantMetrics) {
		t.Fatalf("metric counts or usage do not match recorded releases: got %v, want %v", gotMetrics, wantMetrics)
	}
	return usage
}

func TestRecordedChatRejectsInvalidAlternatives(t *testing.T) {
	oversize := strings.Repeat("x", 4097)
	for name, change := range map[string]func(*Config){
		"version pattern":                func(c *Config) { c.Services[0].RecordedChat.Version = "*" },
		"blank primary instructions":     func(c *Config) { c.Services[0].RecordedChat.Instructions = "" },
		"oversized primary instructions": func(c *Config) { c.Services[0].RecordedChat.Instructions = oversize },
		"duplicate version":              func(c *Config) { c.Services[0].RecordedChat.Alternative.Version = "3.1.0" },
		"duplicate default version": func(c *Config) {
			c.Services[0].RecordedChat.Version = ""
			c.Services[0].RecordedChat.Alternative.Version = "2.0.0"
		},
		"alternative version pattern":        func(c *Config) { c.Services[0].RecordedChat.Alternative.Version = "*" },
		"missing alternative version":        func(c *Config) { c.Services[0].RecordedChat.Alternative.Version = "" },
		"blank alternative instructions":     func(c *Config) { c.Services[0].RecordedChat.Alternative.Instructions = " " },
		"oversized alternative instructions": func(c *Config) { c.Services[0].RecordedChat.Alternative.Instructions = oversize },
		"same instructions":                  func(c *Config) { c.Services[0].RecordedChat.Alternative.Instructions = " Give a full answer." },
		"extra reply":                        func(c *Config) { c.Services[0].RecordedChat.Alternative = nil },
		"missing reply":                      func(c *Config) { c.RecordedChats.Turns[1].AlternativeReplies = nil },
		"wrong service":                      func(c *Config) { c.RecordedChats.Turns[0].AlternativeReplies = map[string]string{"other": "Hi"} },
		"blank reply":                        func(c *Config) { c.RecordedChats.Turns[0].AlternativeReplies["planner"] = "\t" },
		"oversized reply":                    func(c *Config) { c.RecordedChats.Turns[0].AlternativeReplies["planner"] = oversize },
		"aggregate limit": func(c *Config) {
			turn := c.RecordedChats.Turns[0]
			turn.Replies["planner"] = strings.Repeat("x", 4096)
			turn.AlternativeReplies["planner"] = strings.Repeat("y", 4096)
			c.RecordedChats.Turns = slices.Repeat([]RecordedTurn{turn}, 128)
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := recordedVersionConfig(t)
			change(cfg)
			binding := core.Binding{Name: "reader", Env: coretest.Env(), Cluster: coretest.Cluster()}
			if _, err := Registration().AgentDeclarations(cfg, binding); err == nil {
				t.Fatal("discovery accepted an invalid alternative")
			}
			if _, err := Registration().Build(cfg, binding); err == nil {
				t.Fatal("build accepted an invalid alternative")
			}
		})
	}
}
