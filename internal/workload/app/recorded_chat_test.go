// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"github.com/rknightion/synthkit/internal/telemetryspec"
	"go.yaml.in/yaml/v4"
)

func recordedChatConfig(t *testing.T, mode string) *Config {
	t.Helper()
	cfg := &Config{}
	doc := `
recorded_chats:
  capture_mode: ` + mode + `
  turns:
    - question: 'Is the "red" route open?'
      replies: {planner: "Take the red route.", checker: "Red is clear."}
    - question: "Is blue open?"
      replies: {planner: "Avoid the blue route.", checker: "Blue is closed."}
services:
  - {name: browser, type: frontend, entry: true, profiles: [rum_faro], calls: [planner]}
  - name: planner
    namespace: routes
    type: web
    version: 2.1.0
    recorded_chat: {provider: acme, model: large}
    calls: [checker]
  - name: checker
    type: web
    recorded_chat: {provider: acme, model: small}
`
	decoder := yaml.NewDecoder(strings.NewReader(doc))
	decoder.KnownFields(true)
	if err := decoder.Decode(cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestRecordedChatJoinsBrowser(t *testing.T) {
	for _, mode := range []string{"full", "metadata_only", ""} {
		t.Run(mode, func(t *testing.T) {
			rum := &coretest.RUMCapture{}
			cfg := recordedChatConfig(t, mode)
			instance, err := Registration().Build(cfg, core.Binding{Name: "reader", Env: coretest.Env(), Cluster: coretest.Cluster(), RUM: rum})
			if err != nil {
				t.Fatal(err)
			}
			traces, metrics := &coretest.TraceCapture{}, &coretest.MetricCapture{}
			world := coretest.World(metrics, nil, traces)
			now := time.Date(2026, 7, 2, 11, 0, 0, 0, time.UTC)
			r := instance.(*Workload).m.mintOne(now, world.Shape)
			r.BrowserOrigin = true
			if err := instance.ProjectBatch(t.Context(), now, world, []*ledger.Request{r}); err != nil {
				t.Fatal(err)
			}
			joined := false
			for _, beacon := range rum.All() {
				for _, event := range beacon.Events {
					if event.Name == "faro.tracing.fetch" && event.Trace != nil && event.Trace.TraceID == r.TraceID && beacon.Meta.Session.ID == r.SessionID {
						joined = true
					}
				}
			}
			if !joined {
				t.Fatal("no browser fetch on this trace and session")
			}
			chats := map[string]otlp.Span{}
			var question string
			for _, res := range traces.Resources {
				name := res.Attrs["service.name"].(string)
				for _, sp := range res.Spans {
					a := sp.Attrs
					if a["agento11y.record"] == nil {
						continue
					}
					if _, dup := chats[name]; dup {
						t.Fatalf("duplicate recording for %s", name)
					}
					chats[name] = sp
					if sp.Kind != otlp.KindClient || sp.TraceID != r.TraceID || a["agento11y.record"] != "true" || a["gen_ai.operation.name"] != "chat" ||
						a["gen_ai.conversation.id"] != r.SessionID || a["gen_ai.agent.name"] != name || a["gen_ai.provider.name"] != "acme" {
						t.Fatalf("unlinked chat %+v", sp)
					}
					parentFound := false
					for _, parent := range res.Spans {
						if parent.SpanID == sp.ParentID && parent.Kind == otlp.KindServer && !sp.Start.Before(parent.Start) && !sp.End.After(parent.End) {
							parentFound = true
						}
					}
					if !parentFound {
						t.Fatalf("chat has no enclosing server span: %+v", sp)
					}
					for _, k := range []string{"gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens"} {
						if tokens, ok := a[k].(int64); !ok || tokens <= 0 || tokens > 4096 {
							t.Fatalf("%s has unexpected token count %v", k, a[k])
						}
					}
					if mode != "full" {
						if a["gen_ai.input.messages"] != nil || a["gen_ai.output.messages"] != nil {
							t.Fatal("metadata-only span contains messages")
						}
						continue
					}
					input := recordedText(t, a["gen_ai.input.messages"], "user")
					if question != "" && question != input {
						t.Fatal("agents disagree about the reader's question")
					}
					question = input
					want := map[string]map[string]string{
						`Is the "red" route open?`: {"planner": "Take the red route.", "checker": "Red is clear."},
						"Is blue open?":            {"planner": "Avoid the blue route.", "checker": "Blue is closed."},
					}
					if got := recordedText(t, a["gen_ai.output.messages"], "assistant"); got == "" || got != want[input][name] {
						t.Fatalf("%s returned %q for %q", name, got, input)
					}
				}
			}
			if len(chats) != 2 || chats["planner"].Name != "chat large" || chats["checker"].Name != "chat small" ||
				chats["planner"].Attrs["gen_ai.agent.version"] != "2.1.0" || chats["checker"].Attrs["gen_ai.agent.version"] != "1.0.0" {
				t.Fatalf("unexpected recorded chat identities: %+v", chats)
			}
			world.EmitSpanMetrics = false
			if err := instance.Tick(t.Context(), now, world); err != nil {
				t.Fatal(err)
			}
			checkChatMetrics(t, metrics, chats)
		})
	}
}

func checkChatMetrics(t *testing.T, metrics *coretest.MetricCapture, chats map[string]otlp.Span) {
	t.Helper()
	seen := map[string]bool{}
	for _, point := range metrics.All() {
		if strings.Contains(point.Name, "cost") || strings.Contains(point.Name, "score") || strings.Contains(point.Name, "experiment") {
			t.Fatalf("unexpected backend metric %q", point.Name)
		}
		if !strings.HasPrefix(point.Name, "gen_ai_client_") || !strings.HasSuffix(point.Name, "_sum") {
			continue
		}
		l := point.Labels
		agent := l["gen_ai_agent_name"]
		chat, ok := chats[agent]
		if !ok || l["service_name"] != agent || l["gen_ai_agent_version"] != chat.Attrs["gen_ai.agent.version"] ||
			l["gen_ai_operation_name"] != "chat" || l["gen_ai_provider_name"] != "acme" || l["gen_ai_request_model"] != chat.Attrs["gen_ai.request.model"] {
			t.Fatalf("metric identity does not match the chat: %v", l)
		}
		for _, key := range []string{"gen_ai_conversation_id", "session_id", "trace_id", "request_id"} {
			if _, exists := l[key]; exists {
				t.Fatalf("unexpected high-cardinality metric label %q", key)
			}
		}
		kind := l["gen_ai_token_type"]
		want := chat.End.Sub(chat.Start).Seconds()
		switch point.Name {
		case "gen_ai_client_operation_duration_seconds_sum":
			if kind != "" {
				t.Fatal("duration has token type")
			}
		case "gen_ai_client_token_usage_sum":
			if (kind != "input" && kind != "output") || l["gen_ai_token_semantics"] != "inclusive" {
				t.Fatalf("invalid token labels %v", l)
			}
			want = float64(chat.Attrs["gen_ai.usage."+kind+"_tokens"].(int64))
		default:
			t.Fatalf("unexpected chat histogram %s", point.Name)
		}
		key := agent + "/" + kind
		if seen[key] || point.Value != want {
			t.Fatalf("wanted one %s sum of %v, saw %v, duplicate=%t", key, want, point.Value, seen[key])
		}
		seen[key] = true
	}
	if len(seen) != len(chats)*3 {
		t.Fatalf("missing calls or token histogram: %v", seen)
	}
}

func TestRecordedChatDiscoveryAndCaptureCeiling(t *testing.T) {
	reg := Registration()
	cfg := recordedChatConfig(t, "metadata_only")
	got, err := reg.AgentDeclarations(cfg, core.Binding{})
	if err != nil {
		t.Fatal(err)
	}
	want := []core.AgentDeclaration{
		{Name: "planner", Service: core.AgentServiceIdentity{Name: "planner", Namespace: "routes"},
			ProducerMode: core.AgentProducerSynthetic, Models: []core.AgentModelPair{{Provider: "acme", Model: "large"}}},
		{Name: "checker", Service: core.AgentServiceIdentity{Name: "checker", Namespace: "checker"},
			ProducerMode: core.AgentProducerSynthetic, Models: []core.AgentModelPair{{Provider: "acme", Model: "small"}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got declarations %+v, want %+v", got, want)
	}
	w := buildApp(t, cfg)
	w.SetChatMetadataOnly(true)
	w.SetChatMetadataOnly(false)
	if w.ChatCaptureMode() != "metadata_only" || slices.Contains(w.Signals(), core.Sigil) {
		t.Fatal("lifting the override changed the configured capture level or enabled native generation ingest")
	}
}

func TestRecordedChatIndependentSignals(t *testing.T) {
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
			// Exercise both an entry model call and the model call in its callee.
			cfg := recordedChatConfig(t, "full")
			cfg.Services = cfg.Services[1:]
			cfg.Services[0].Entry = true
			cfg.RecordedChats.Turns = []RecordedTurn{{
				Question: "Open?", Replies: map[string]string{"planner": "Yes.", "checker": "Verified."},
			}}
			for i := range cfg.Services {
				cfg.Services[i].Signals = &NodeSignals{Traces: &tc.traces, Metrics: &tc.metrics}
			}
			w := buildApp(t, cfg)
			traces, metrics := &coretest.TraceCapture{}, &coretest.MetricCapture{}
			world := coretest.World(metrics, nil, traces)
			world.EmitSpanMetrics = false
			if !tc.writer {
				world.Traces = nil
			}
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
			seen := map[string]int{}
			for _, res := range traces.Resources {
				for _, sp := range res.Spans {
					if sp.Attrs["agento11y.record"] == "true" {
						seen[res.Attrs["service.name"].(string)]++
					}
				}
			}
			wantSpans := map[string]int{}
			if tc.writer && tc.traces {
				wantSpans = map[string]int{"planner": 1, "checker": 1}
			}
			if !reflect.DeepEqual(seen, wantSpans) {
				t.Fatalf("recorded calls = %v, want %v", seen, wantSpans)
			}
			got := map[string]float64{}
			for _, p := range metrics.All() {
				if !strings.HasPrefix(p.Name, "gen_ai_client_") {
					continue
				}
				if !tc.metrics {
					t.Fatalf("unexpected metric %s", p.Name)
				}
				if strings.HasSuffix(p.Name, "_sum") || strings.HasSuffix(p.Name, "_count") {
					key := p.Labels["gen_ai_agent_name"] + "/" + p.Name + "/" + p.Labels["gen_ai_token_type"]
					got[key] += p.Value
				}
			}
			want := map[string]float64{}
			if tc.metrics {
				for agent, duration := range map[string]float64{"planner": 0.9, "checker": 0.225} {
					want[agent+"/gen_ai_client_operation_duration_seconds_count/"] = 1
					want[agent+"/gen_ai_client_operation_duration_seconds_sum/"] = duration
					want[agent+"/gen_ai_client_token_usage_count/input"] = 1
					want[agent+"/gen_ai_client_token_usage_sum/input"] = 2
					want[agent+"/gen_ai_client_token_usage_count/output"] = 1
				}
				want["planner/gen_ai_client_token_usage_sum/output"] = 1
				want["checker/gen_ai_client_token_usage_sum/output"] = 3
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("client observations = %v, want %v", got, want)
			}
		})
	}
}

func TestRecordedChatRejectsAmbiguousProfilesAndMessages(t *testing.T) {
	for name, change := range map[string]func(*Config){
		"missing workload opt-in":  func(c *Config) { c.RecordedChats = nil },
		"unknown capture mode":     func(c *Config) { c.RecordedChats.CaptureMode = "all" },
		"agent pipeline":           func(c *Config) { c.AgentPipeline = &AgentPipeline{} },
		"unbound model":            func(c *Config) { c.Services[1].RecordedChat.Model = "" },
		"oversized question":       func(c *Config) { c.RecordedChats.Turns[0].Question = strings.Repeat("a", 4097) },
		"missing reply":            func(c *Config) { delete(c.RecordedChats.Turns[0].Replies, "checker") },
		"unknown service":          func(c *Config) { c.RecordedChats.Turns[0].Replies["extra"] = "hello" },
		"empty answer":             func(c *Config) { c.RecordedChats.Turns[0].Replies["planner"] = " " },
		"duplicate client profile": func(c *Config) { c.Services[1].Profiles = []string{"gen_ai_client"} },
		"family collision": func(c *Config) {
			c.Services[1].Metrics = []telemetryspec.MetricSpec{{Name: "gen_ai_client_token_usage_sum", Instrument: "gauge", Value: telemetryspec.ValueModel{Const: ptr(1.0)}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := recordedChatConfig(t, "full")
			change(cfg)
			if _, err := Registration().Build(cfg, core.Binding{Name: "reader", Env: coretest.Env(), Cluster: coretest.Cluster()}); err == nil {
				t.Fatal("invalid recorded chat declaration accepted")
			}
		})
	}
}

func recordedText(t *testing.T, raw any, role string) string {
	t.Helper()
	var messages []struct {
		Role         string
		Parts        []struct{ Type, Content string }
		FinishReason string `json:"finish_reason"`
	}
	text, ok := raw.(string)
	if !ok || json.Unmarshal([]byte(text), &messages) != nil || len(messages) != 1 || messages[0].Role != role || len(messages[0].Parts) != 1 ||
		messages[0].Parts[0].Type != "text" || role == "assistant" && messages[0].FinishReason != "stop" {
		t.Fatalf("invalid %s message: %v", role, raw)
	}
	return messages[0].Parts[0].Content
}
