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
	// Tools optionally assigns one fictional tool exchange to each recorded service.
	Tools map[string]RecordedTool `yaml:"tools"`
}

// RecordedTool supplies one tool exchange with no external execution.
type RecordedTool struct {
	// Name is the literal tool name used for span and metric selection.
	Name string `yaml:"name"`
	// Arguments is a JSON object encoded as text. Maximum 4096 bytes.
	Arguments string `yaml:"arguments"`
	// Result is the fictional text returned by the tool. Maximum 4096 bytes.
	Result string `yaml:"result"`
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
		tools := 0
		for _, d := range out {
			text := turn.Replies[d.Name]
			if !valid(text) {
				return nil, fmt.Errorf("app: recorded_chats turn %d requires a nonblank reply up to 4096 bytes for %q", i, d.Name)
			}
			total += len(text)
			if tool, ok := turn.Tools[d.Name]; ok {
				if !pipelineName(tool.Name) || len(tool.Name) > 256 {
					return nil, fmt.Errorf("app: recorded_chats turn %d needs a literal tool name of 1 to 256 bytes for %q", i, d.Name)
				}
				if len(tool.Arguments) > 4096 || !strings.HasPrefix(strings.TrimSpace(tool.Arguments), "{") ||
					!json.Valid([]byte(tool.Arguments)) || !valid(tool.Result) {
					return nil, fmt.Errorf("app: recorded_chats turn %d needs a JSON tool argument object and a nonblank result up to 4096 bytes each for %q", i, d.Name)
				}
				total += len(tool.Name) + len(tool.Arguments) + len(tool.Result)
				tools++
			}
		}
		if tools != len(turn.Tools) {
			return nil, fmt.Errorf("app: recorded_chats turn %d names a tool for a service without recorded_chat", i)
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

// projectRecordedChat observes the final reply and any preceding tool exchange.
// A nil trace resource suppresses only the spans.
func (w *Workload) projectRecordedChat(n *node, r *ledger.Request, parentID string, start, end time.Time, capture string, res *otlp.Resource) {
	turns := w.cfg.RecordedChats.Turns
	turn := turns[fnvSeed(r.SpanID)%uint64(len(turns))]
	reply := turn.Replies[n.decl.Name]
	start, end = inset(start, end, 0.1)
	if !end.After(start) {
		end = start.Add(minSpanDur)
	}
	input := []recordedMessage{recordedTextMessage("user", turn.Question)}
	inputBytes := len(turn.Question)
	if tool, ok := turn.Tools[n.decl.Name]; ok {
		// Reserve a short window for a local lookup. Divide the remaining
		// model time between choosing the tool and writing the answer.
		duration := end.Sub(start)
		toolDuration := min(duration/5, 40*time.Millisecond)
		toolStart := start.Add((duration - toolDuration) / 3)
		toolEnd := toolStart.Add(toolDuration)
		// Derive the extra IDs from the server span. This keeps the ledger's
		// existing allocation sequence and avoids changing other requests.
		callID := ledger.SpanIDFromSeed(parentID, "recorded-tool-call")
		call := recordedPart{Type: "tool_call", ID: callID, Name: tool.Name, Arguments: json.RawMessage(tool.Arguments)}
		callBytes := len(tool.Name) + len(tool.Arguments)
		w.recordChat(n, r, parentID, ledger.SpanIDFromSeed(parentID, "recorded-tool-plan"), start, toolStart, res, capture,
			inputBytes, callBytes, input, recordedMessage{
				Role: "assistant", FinishReason: "tool_calls", Parts: []recordedPart{call},
			})
		w.recordChatTool(n, r, parentID, toolStart, toolEnd, res, capture, tool, callID)
		input = append(input, recordedMessage{Role: "assistant", Parts: []recordedPart{call}},
			recordedMessage{Role: "tool", Parts: []recordedPart{{
				Type: "tool_call_response", ID: callID, ToolName: tool.Name, Response: tool.Result,
			}}})
		inputBytes += callBytes + len(tool.Result)
		start = toolEnd
	}
	output := recordedTextMessage("assistant", reply)
	output.FinishReason = "stop"
	var answerID string
	if res != nil {
		answerID = ledger.NewSpanID()
	}
	w.recordChat(n, r, parentID, answerID, start, end, res, capture, inputBytes, len(reply), input, output)
}

func (w *Workload) recordedChatLabels(n *node, operation string) map[string]string {
	labels := w.identity(n).metricBaseLabels()
	labels[genai.LabelAgentName] = n.decl.Name
	labels[genai.LabelAgentVersion] = versionOr(n.decl.Version)
	labels[genai.LabelOperationName] = operation
	labels[genai.LabelProviderName] = n.decl.RecordedChat.Provider
	labels[genai.LabelRequestModel] = n.decl.RecordedChat.Model
	return labels
}

func recordedChatAttrs(n *node, r *ledger.Request, operation string) map[string]any {
	return map[string]any{
		genai.AttrRecord: "true", genai.AttrConversationID: r.SessionID,
		genai.AttrAgentName: n.decl.Name, genai.AttrAgentVersion: versionOr(n.decl.Version),
		genai.AttrOperationName: operation, genai.AttrProviderName: n.decl.RecordedChat.Provider,
		genai.AttrRequestModel: n.decl.RecordedChat.Model,
	}
}

func (w *Workload) recordChat(n *node, r *ledger.Request, parentID, spanID string, start, end time.Time, res *otlp.Resource,
	capture string, inputBytes, outputBytes int, inputMessages []recordedMessage, outputMessage recordedMessage,
) {
	// Approximate the short fictional payloads at four UTF-8 bytes per token.
	// Usage is independent of whether these payloads are exported.
	input, output := int64((inputBytes+3)/4), int64((outputBytes+3)/4)
	if n.decl.metricsEnabled() {
		labels := w.recordedChatLabels(n, genai.OpChat)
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
	model := n.decl.RecordedChat.Model
	attrs := recordedChatAttrs(n, r, genai.OpChat)
	attrs[genai.AttrResponseModel] = model
	attrs[genai.AttrInputTokens], attrs[genai.AttrOutputTokens] = input, output
	attrs[sigil.AttrTokenSemantics] = sigil.TokenSemanticsInclusive
	if outputMessage.FinishReason == "tool_calls" {
		attrs["gen_ai.response.finish_reasons"] = []string{outputMessage.FinishReason}
	}
	if capture == sigil.CaptureFull {
		attrs[genai.AttrInputMessages] = encodeRecordedMessages(inputMessages)
		attrs[genai.AttrOutputMessages] = encodeRecordedMessages([]recordedMessage{outputMessage})
	}
	res.Spans = append(res.Spans, flowSpan(r, genai.SpanName(genai.OpChat, model), parentID, spanID, otlp.KindClient, start, end, attrs))
}

func (w *Workload) recordChatTool(n *node, r *ledger.Request, parentID string, start, end time.Time, res *otlp.Resource,
	capture string, tool RecordedTool, callID string,
) {
	if n.decl.metricsEnabled() {
		labels := w.recordedChatLabels(n, genai.OpExecuteTool)
		labels["gen_ai_tool_name"] = tool.Name
		w.st.Observe(genai.MetricClientOpDuration, labels, genai.OpDurationBuckets, state.LEDotZero, end.Sub(start).Seconds())
	}
	if res == nil {
		return
	}
	attrs := recordedChatAttrs(n, r, genai.OpExecuteTool)
	attrs[genai.AttrToolName], attrs[genai.AttrToolCallID], attrs[genai.AttrToolType] = tool.Name, callID, "function"
	if capture == sigil.CaptureFull {
		attrs["gen_ai.tool.call.arguments"] = tool.Arguments
		attrs["gen_ai.tool.call.result"] = tool.Result
	}
	spanID := ledger.SpanIDFromSeed(parentID, "recorded-tool-execution")
	res.Spans = append(res.Spans, flowSpan(r, genai.SpanName(genai.OpExecuteTool, tool.Name), parentID, spanID, otlp.KindInternal, start, end, attrs))
}

type recordedMessage struct {
	FinishReason string         `json:"finish_reason,omitempty"`
	Parts        []recordedPart `json:"parts"`
	Role         string         `json:"role"`
}

type recordedPart struct {
	Content   string          `json:"content,omitempty"`
	Type      string          `json:"type"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	ToolName  string          `json:"agento11y.tool_name,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Response  string          `json:"response,omitempty"`
}

func recordedTextMessage(role, text string) recordedMessage {
	return recordedMessage{Role: role, Parts: []recordedPart{{Type: "text", Content: text}}}
}

// OpenTelemetry GenAI serialises each message list into a string span attribute.
func encodeRecordedMessages(messages []recordedMessage) string {
	raw, _ := json.Marshal(messages) // Recorded tool arguments were validated during construction.
	return string(raw)
}
