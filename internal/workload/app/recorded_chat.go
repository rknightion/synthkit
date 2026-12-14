// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/genai"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sigil"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"github.com/rknightion/synthkit/internal/state"
	"github.com/rknightion/synthkit/internal/telemetryspec"
)

// RecordedChats describes compatible OpenTelemetry chat spans in an ordinary service graph.
// A single request selects one turn across all services, with no agent or model execution.
type RecordedChats struct {
	// CaptureMode defaults to metadata_only. Only full sends the fictional message text.
	CaptureMode string `yaml:"capture_mode"`
	// Turns supplies 1 to 128 fictional exchanges, at most 1 MiB of text altogether.
	Turns []RecordedTurn `yaml:"turns"`
}

// RecordedTurn ties the reader question to one reply per recorded service.
type RecordedTurn struct {
	// Question is shared by all services in the trace. Maximum 4096 bytes.
	Question string `yaml:"question"`
	// Replies maps each recorded service name to its assistant text. Maximum 4096 bytes each.
	Replies map[string]string `yaml:"replies"`
}

// RecordedChat binds a model call to the service's own name and version.
type RecordedChat struct {
	Provider string `yaml:"provider"`
	Model    string `yaml:"model"`
}

// Declaration discovery and Build validate the same static model bindings. These
// span-only synthetic producers cannot claim real evaluation or hook ownership.
func recordedChatDeclarations(cfg *Config) ([]core.AgentDeclaration, error) {
	var out []core.AgentDeclaration
	for _, svc := range cfg.Services {
		chat := svc.RecordedChat
		if chat == nil {
			continue
		}
		if cfg.RecordedChats == nil || cfg.AgentPipeline != nil || cfg.Automation != nil {
			return nil, fmt.Errorf("app: recorded_chat requires recorded_chats on an ordinary service graph")
		}
		if !resolveNodeKind(svc.Type).serverSpan || svc.External || svc.AgenticFlow != nil {
			return nil, fmt.Errorf("app: recorded_chat on %q requires a backend service without agentic_flow", svc.Name)
		}
		for _, name := range []string{svc.Name, versionOr(svc.Version), chat.Provider, chat.Model} {
			if !pipelineName(name) || len(name) > 256 {
				return nil, fmt.Errorf("app: recorded_chat requires literal service, version, provider and model names of 1 to 256 bytes")
			}
		}
		ns := svc.Namespace
		if ns == "" {
			ns = svc.Name
		}
		out = append(out, core.AgentDeclaration{
			Name: svc.Name, Service: core.AgentServiceIdentity{Name: svc.Name, Namespace: ns},
			ProducerMode: core.AgentProducerSynthetic,
			Models:       []core.AgentModelPair{{Provider: chat.Provider, Model: chat.Model}},
		})
	}
	c := cfg.RecordedChats
	if c == nil {
		return nil, nil
	}
	if len(out) == 0 || len(c.Turns) == 0 || len(c.Turns) > 128 {
		return nil, fmt.Errorf("app: recorded_chats requires recorded services and 1 to 128 turns")
	}
	if c.CaptureMode != "" && c.CaptureMode != sigil.CaptureFull && c.CaptureMode != sigil.CaptureMetadataOnly {
		return nil, fmt.Errorf("app: recorded_chats.capture_mode must be full or metadata_only")
	}
	valid := func(s string) bool { return strings.TrimSpace(s) != "" && len(s) <= 4096 }
	total := 0
	for i, turn := range c.Turns {
		if !valid(turn.Question) || len(turn.Replies) != len(out) {
			return nil, fmt.Errorf("app: recorded_chats turn %d needs a nonblank question up to 4096 bytes and one reply per recorded service", i)
		}
		total += len(turn.Question)
		for _, d := range out {
			text := turn.Replies[d.Name]
			if !valid(text) {
				return nil, fmt.Errorf("app: recorded_chats turn %d requires a nonblank reply up to 4096 bytes for %q", i, d.Name)
			}
			total += len(text)
		}
		if total > 1<<20 {
			return nil, fmt.Errorf("app: recorded_chats exceeds 1 MiB of message text")
		}
	}
	return out, nil
}

func checkRecordedChatOwnership(n *node) error {
	for _, sp := range n.spans {
		for key := range sp.Attributes {
			if key == genai.AttrRecord || strings.HasPrefix(key, "gen_ai.") {
				return fmt.Errorf("recorded_chat already supplies this service's GenAI span")
			}
		}
	}
	return checkCustomMetricNames(n.metrics, telemetryspec.CustomMetrics{
		{Name: genai.MetricClientOpDuration, Instrument: telemetryspec.InstrumentHistogram},
		{Name: genai.MetricClientTokenUsage, Instrument: telemetryspec.InstrumentHistogram},
	})
}

// SetChatMetadataOnly suppresses recorded chat content in subsequent batches.
// Clearing the override restores the declared mode and never enables undeclared capture.
func (w *Workload) SetChatMetadataOnly(on bool) {
	w.chatMetadataOnly.Store(on)
}

// ChatCaptureMode reports the effective recording mode, or "" for an unrecorded workload.
func (w *Workload) ChatCaptureMode() string {
	c := w.cfg.RecordedChats
	if c == nil {
		return ""
	}
	if c.CaptureMode == sigil.CaptureFull && !w.chatMetadataOnly.Load() {
		return sigil.CaptureFull
	}
	return sigil.CaptureMetadataOnly
}

// projectRecordedChat observes each reached service once. A nil trace resource
// suppresses only the span, so metrics do not depend on trace collection.
func (w *Workload) projectRecordedChat(n *node, r *ledger.Request, parentID string, start, end time.Time, capture string, res *otlp.Resource) {
	chat := n.decl.RecordedChat
	turns := w.cfg.RecordedChats.Turns
	turn := turns[fnvSeed(r.SpanID)%uint64(len(turns))]
	reply := turn.Replies[n.decl.Name]
	// A bounded approximation for short fictional messages, four UTF-8 bytes
	// per token. The same counts drive both signals in either capture mode.
	input, output := int64((len(turn.Question)+3)/4), int64((len(reply)+3)/4)
	start, end = inset(start, end, 0.1)
	if !end.After(start) {
		end = start.Add(minSpanDur)
	}
	if n.decl.metricsEnabled() {
		labels := w.identity(n).metricBaseLabels()
		labels[genai.LabelAgentName] = n.decl.Name
		labels[genai.LabelAgentVersion] = versionOr(n.decl.Version)
		labels[genai.LabelOperationName] = genai.OpChat
		labels[genai.LabelProviderName] = chat.Provider
		labels[genai.LabelRequestModel] = chat.Model
		w.st.Observe(genai.MetricClientOpDuration, labels, genai.OpDurationBuckets, state.LEDotZero, end.Sub(start).Seconds())
		labels[strings.ReplaceAll(sigil.AttrTokenSemantics, ".", "_")] = sigil.TokenSemanticsInclusive
		labels[genai.LabelTokenType] = genai.TokenTypeInput
		w.st.Observe(genai.MetricClientTokenUsage, labels, genai.TokenUsageBuckets, state.LEDotZero, float64(input))
		labels[genai.LabelTokenType] = genai.TokenTypeOutput
		w.st.Observe(genai.MetricClientTokenUsage, labels, genai.TokenUsageBuckets, state.LEDotZero, float64(output))
	}
	if res == nil {
		return
	}
	attrs := map[string]any{
		genai.AttrRecord: "true", genai.AttrConversationID: r.SessionID,
		genai.AttrAgentName: n.decl.Name, genai.AttrAgentVersion: versionOr(n.decl.Version),
		genai.AttrOperationName: genai.OpChat, genai.AttrProviderName: chat.Provider,
		genai.AttrRequestModel: chat.Model, genai.AttrResponseModel: chat.Model,
		genai.AttrInputTokens: input, genai.AttrOutputTokens: output,
		sigil.AttrTokenSemantics: sigil.TokenSemanticsInclusive,
	}
	if capture == sigil.CaptureFull {
		attrs[genai.AttrInputMessages] = chatMessage("user", turn.Question)
		attrs[genai.AttrOutputMessages] = chatMessage("assistant", reply)
	}
	res.Spans = append(res.Spans, flowSpan(r, genai.SpanName(genai.OpChat, chat.Model), parentID, ledger.NewSpanID(), otlp.KindClient, start, end, attrs))
}

// OpenTelemetry GenAI serialises each message list into a string span attribute.
func chatMessage(role, text string) string {
	msg := map[string]any{"role": role, "parts": []map[string]string{{"type": "text", "content": text}}}
	if role == "assistant" {
		msg["finish_reason"] = "stop"
	}
	raw, _ := json.Marshal([]map[string]any{msg})
	return string(raw)
}
