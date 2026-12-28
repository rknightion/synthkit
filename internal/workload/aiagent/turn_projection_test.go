// SPDX-License-Identifier: AGPL-3.0-only

package aiagent

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/genai"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sigil"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func projectTurn(t *testing.T, agent AgentDecl, intensity float64) ([]sigil.Generation, []otlp.Span, []promrw.Series) {
	t.Helper()
	agent.Activity.TurnsP50, agent.Activity.TurnsP95 = 1, 1
	w, err := Registration().Build(&Config{Agents: []AgentDecl{agent}}, core.Binding{Name: "ai-fleet"})
	if err != nil {
		t.Fatal(err)
	}
	r := fixedReq("turn-session", time.Minute)
	// The fixed shape draws for the orchestrator and its two peers are
	// 0.691805, 0.109095 and 0.922806, independent of the session ID.
	r.AgentShapeSeed = "turn-2"
	r.Route, r.Provider, r.Model = agent.Name, agent.Provider, agent.Models[0]
	engine := shape.New("UTC", nil)
	engine.Live = func(mode string) []shape.LiveFailure {
		if mode == modeProviderCallError && intensity > 0 {
			return []shape.LiveFailure{{Enabled: true, Intensity: intensity, Scope: w.Name()}}
		}
		return nil
	}
	native, traces, metrics := &declarationNativeCapture{}, &declarationTraceCapture{}, &coretest.MetricCapture{}
	world := &core.World{Shape: engine, Sigil: native, Traces: traces, Metrics: metrics}
	if err := w.ProjectBatch(t.Context(), r.Start, world, []*ledger.Request{r}); err != nil {
		t.Fatal(err)
	}
	if err := w.Tick(t.Context(), r.Start, world); err != nil {
		t.Fatal(err)
	}
	if len(native.exports) != 1 || len(native.exports[0].Generations) == 0 || len(metrics.All()) == 0 {
		t.Fatal("missing generation or metric export")
	}
	var spans []otlp.Span
	for _, res := range traces.resources {
		spans = append(spans, res.Spans...)
	}
	return native.exports[0].Generations, spans, metrics.All()
}

func TestTurnProjection(t *testing.T) {
	loop := autonomousAgent()
	loop.Provider, loop.Models = "openai", []string{"gpt-4o-mini"}
	loop.CaptureMode = sigil.CaptureMetadataOnly
	t.Run("provider", func(t *testing.T) {
		gens, spans, series := projectTurn(t, loop, 1)
		g := gens[0]
		if g.CallError == "sdk_error" || g.CallError == "" || g.CallError != g.Metadata["error.category"] {
			t.Errorf("metadata-only provider category lost: %q", g.CallError)
		}
		var envelope, model, provider bool
		for _, s := range spans {
			if s.Status != otlp.StatusError || s.TraceID != g.TraceID {
				t.Errorf("failed turn span %s status=%v trace=%s", s.Name, s.Status, s.TraceID)
			}
			switch {
			case s.SpanID == g.SpanID && s.Attrs[sigil.AttrGenerationID] == g.ID:
				model = true
				assertSDKProviderFailure(t, s.Attrs[genai.AttrErrorType], s.Attrs["error.category"])
				if s.Attrs["error.category"] != g.CallError {
					t.Error("span and generation categories disagree")
				}
			case s.Attrs[genai.AttrOperationName] == genai.OpChat && s.ParentID == g.SpanID:
				provider = true
			case s.ParentID == "":
				envelope = true
			default:
				t.Errorf("unexpected failed turn span %s", s.Name)
			}
		}
		if !envelope || !model || !provider {
			t.Fatal("missing envelope, model or provider")
		}
		var durations float64
		for _, s := range series {
			switch s.Name {
			case metricToolCalls + "_count":
				t.Error("failed generation recorded a tool count")
			case metricOpDuration + "_count":
				if s.Labels[labelOperationName] == sigil.OpExecuteTool {
					t.Error("failed generation recorded tool duration")
				}
				assertSDKProviderFailure(t, s.Labels[labelErrorType], s.Labels[labelErrorCategory])
				if s.Labels[labelErrorCategory] != g.CallError {
					t.Error("duration and generation categories disagree")
				}
				durations += s.Value
			}
		}
		if durations != 1 {
			t.Errorf("operation count=%v, want one model call", durations)
		}
	})
	t.Run("peer", func(t *testing.T) {
		agent := generalOrchAgent()
		agent.CaptureMode = sigil.CaptureMetadataOnly
		gens, spans, series := projectTurn(t, agent, 0.5)
		if len(gens) != 3 {
			t.Fatalf("want orchestrator and two peers, got %d", len(gens))
		}
		peer := gens[1]
		if peer.AgentName != agent.Subagents[0] || peer.TraceID != gens[0].TraceID || gens[0].CallError != "" || gens[2].CallError != "" {
			t.Fatal("unexpected delegation or failure selection")
		}
		assertSDKProviderFailure(t, "provider_call_error", peer.CallError)
		var failed, envelope, provider bool
		for _, s := range spans {
			if s.SpanID == peer.SpanID {
				failed = s.Status == otlp.StatusError && s.Attrs["error.category"] == peer.CallError
			} else if s.Status != otlp.StatusUnset {
				t.Errorf("peer failure affected %s", s.Name)
			}
			envelope = envelope || s.ParentID == ""
			provider = provider || s.Attrs[genai.AttrOperationName] == genai.OpChat
		}
		if !failed || !envelope || !provider {
			t.Error("missing healthy envelope/provider or failed peer span")
		}
		var peerCount float64
		for _, s := range series {
			if s.Name == metricOpDuration+"_count" && s.Labels[labelErrorType] != "" {
				if s.Labels[labelAgentName] != peer.AgentName || s.Labels[labelErrorCategory] != peer.CallError {
					t.Error("failure attributed to wrong agent or category")
				}
				peerCount += s.Value
			}
		}
		if peerCount != 1 {
			t.Error("want one failed peer duration")
		}
	})
	t.Run("verdict", func(t *testing.T) {
		gens, spans, series := projectTurn(t, loop, 0)
		var calls, verdicts int
		for _, m := range gens[0].Output {
			for _, p := range m.Parts {
				if p.ToolCall != nil {
					calls++
					if p.ToolCall.Name == "submit_verdict" {
						verdicts++
					}
				}
			}
		}
		var verdictSpans int
		for _, s := range spans {
			if s.Attrs[genai.AttrToolName] == "submit_verdict" && s.ParentID == gens[0].SpanID && s.Status == otlp.StatusUnset {
				verdictSpans++
			}
		}
		var total, durations float64
		for _, s := range series {
			if s.Name == metricToolCalls+"_sum" {
				total += s.Value
			}
			if s.Name == metricOpDuration+"_count" && s.Labels[labelGenAIToolName] == "submit_verdict" {
				durations += s.Value
			}
		}
		if verdicts != 1 || verdictSpans != 1 || durations != 1 || total != float64(calls) {
			t.Errorf("verdict mismatch: calls=%d spans=%d durations=%v, all tools=%d metric sum=%v", verdicts, verdictSpans, durations, calls, total)
		}
	})
	t.Run("codex", func(t *testing.T) {
		agent := codexAgent()
		agent.Version = "1.2.3"
		gens, spans, series := projectTurn(t, agent, 0)
		if gens[0].AgentVersion != "" || len(spans) == 0 {
			t.Fatal("want versionless coding generation and its spans")
		}
		for _, s := range spans {
			if _, ok := s.Attrs["gen_ai.agent.version"]; ok {
				t.Fatal("unexpected coding span version")
			}
		}
		for _, s := range series {
			if _, ok := s.Labels[labelAgentVersion]; ok {
				t.Fatalf("codex metric retained declared version on %s", s.Name)
			}
		}
	})
}
