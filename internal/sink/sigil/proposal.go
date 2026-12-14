// SPDX-License-Identifier: AGPL-3.0-only

package sigil

import (
	"context"
	"encoding/json"

	"github.com/rknightion/synthkit/internal/operationalerr"
	nativesigil "github.com/rknightion/synthkit/internal/sigil"
)

// ProbeToolCall checks a proposed tool call against a single deterministic
// filter. This explicit probe is separate from the generation lifecycle. It
// never runs a tool or exposes the remote rule, reason or transformed content.
func (h *Hooks) ProbeToolCall(ctx context.Context, stage nativesigil.GenerationStage, call nativesigil.ToolCall, ruleID string) (string, error) {
	req := toolProposalRequest(stage, call)
	var action string
	err := h.evaluate(ctx, req, func(data []byte) error {
		var resp struct {
			Action           string           `json:"action"`
			RuleID           string           `json:"rule_id"`
			TransformedInput *json.RawMessage `json:"transformed_input"`
			Evaluations      []struct {
				RuleID        string `json:"rule_id"`
				EvaluatorID   string `json:"evaluator_id"`
				EvaluatorKind string `json:"evaluator_kind"`
				Passed        *bool  `json:"passed"`
			} `json:"evaluations"`
		}
		if json.Unmarshal(data, &resp) != nil || resp.TransformedInput != nil {
			return operationalerr.New(operationalerr.CodeRejected)
		}
		switch {
		case resp.Action == hookActionAllow && resp.RuleID == "" && len(resp.Evaluations) == 0:
			action = hookActionAllow
		case resp.Action == hookActionDeny && ruleID != "" && resp.RuleID == ruleID && len(resp.Evaluations) == 1:
			e := resp.Evaluations[0]
			if e.RuleID != ruleID || e.EvaluatorID != "tool_filter" || e.EvaluatorKind != "tool_filter" || e.Passed == nil || *e.Passed {
				return operationalerr.New(operationalerr.CodeRejected)
			}
			action = hookActionDeny
		default:
			return operationalerr.New(operationalerr.CodeRejected)
		}
		return nil
	})
	return action, err
}

func toolProposalRequest(stage nativesigil.GenerationStage, call nativesigil.ToolCall) hookEvaluateRequest {
	return hookEvaluateRequest{
		Phase:   "postflight",
		Context: stageContext(stage),
		Input: hookInput{Output: []hookMessage{{
			Role: "assistant",
			Parts: []hookPart{{
				Kind:     "tool_call",
				ToolCall: &hookToolCall{ID: call.ID, Name: call.Name, InputJSON: hookRequestPayloadJSON(call.InputJSON)},
			}},
		}}},
	}
}
