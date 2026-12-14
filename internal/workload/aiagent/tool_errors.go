// SPDX-License-Identifier: AGPL-3.0-only

package aiagent

import (
	"fmt"

	"github.com/rknightion/synthkit/internal/genai"
	"github.com/rknightion/synthkit/internal/sigil"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// The Claude Code launcher gives the Go SDK a generic error for a failed
// tool result. The SDK classifies that error without using result content.
const (
	toolErrorType     = "tool_execution_error"
	toolErrorCategory = "sdk_error"
	toolErrorMessage  = "tool returned error"
)

// applyToolErrors runs after provider failures and before capture. Select
// once per call from the stable turn shape and ordinal. The call ID joins
// the result (usually in the next input), span and native client event.
func applyToolErrors(a AgentDecl, gens []sigil.Generation, resources []otlp.Resource, obs []metricObs) map[string]bool {
	if a.ToolErrorRate == nil || *a.ToolErrorRate == 0 {
		return nil
	}
	failed := make(map[string]bool)
	for i, g := range gens {
		if g.AgentName != a.Name || g.CallError != "" {
			continue
		}
		for j, call := range outputToolCalls(g) {
			if seedUnit(generationDraw(g), fmt.Sprintf("tool-error-%d", j)) < *a.ToolErrorRate {
				failed[call.ID] = true
				// toolDurations walks the same output parts in call order.
				obs[i].toolDurations[j].failed = true
			}
		}
	}
	if len(failed) == 0 {
		return nil
	}
	for _, g := range gens {
		for _, msg := range g.Input {
			for _, part := range msg.Parts {
				if result := part.ToolResult; result != nil && failed[result.ToolCallID] {
					result.IsError = true
					result.Content, result.ContentJSON = toolErrorMessage, nil
				}
			}
		}
	}
	for _, resource := range resources {
		for i := range resource.Spans {
			sp := &resource.Spans[i]
			id, _ := sp.Attrs[genai.AttrToolCallID].(string)
			if !failed[id] {
				continue
			}
			sp.Status, sp.StatusMsg = otlp.StatusError, toolErrorMessage
			sp.Attrs[genai.AttrErrorType] = toolErrorType
			sp.Attrs["error.category"] = toolErrorCategory
			switch a.CaptureMode {
			case sigil.CaptureFull:
				sp.Attrs["gen_ai.tool.call.result"] = toolErrorMessage
			case sigil.CaptureMetadataOnly, sigil.CaptureFullWithMetadataSpans:
				sp.StatusMsg = toolErrorCategory
			}
		}
	}
	return failed
}
