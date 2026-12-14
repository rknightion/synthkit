// SPDX-License-Identifier: AGPL-3.0-only

package sigil

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"reflect"

	"github.com/rknightion/synthkit/internal/operationalerr"
	nativesigil "github.com/rknightion/synthkit/internal/sigil"
)

// ProbeToolRedaction requires a single transformed proposal from the named
// rule. Its flat string arguments must change exactly as expected. No remote
// text, including the transformed content, is returned to the caller.
func (h *Hooks) ProbeToolRedaction(ctx context.Context, stage nativesigil.GenerationStage, call nativesigil.ToolCall, ruleID string, want map[string]string) error {
	rejected := operationalerr.New(operationalerr.CodeRejected)
	var original map[string]string
	if ruleID == "" || call.ID == "" || call.Name == "" || len(want) == 0 ||
		json.Unmarshal(call.InputJSON, &original) != nil || len(original) == 0 || maps.Equal(original, want) {
		return rejected
	}

	req := toolProposalRequest(stage, call)
	return h.evaluate(ctx, req, func(data []byte) error {
		var resp struct {
			Action           string            `json:"action"`
			RuleID           string            `json:"rule_id"`
			Evaluations      []json.RawMessage `json:"evaluations"`
			TransformedInput hookInput         `json:"transformed_input"`
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if !json.Valid(data) || decoder.Decode(&resp) != nil || resp.Action != hookActionAllow ||
			resp.RuleID != ruleID || len(resp.Evaluations) != 0 {
			return rejected
		}
		output := resp.TransformedInput.Output
		if len(output) != 1 || len(output[0].Parts) != 1 {
			return rejected
		}
		proposal := output[0].Parts[0].ToolCall
		var got map[string]string
		if proposal == nil || json.Unmarshal(decodeHookResponseJSON(proposal.InputJSON), &got) != nil || !maps.Equal(got, want) {
			return rejected
		}
		// Account for response-side base64 and JSON object ordering, then
		// require the same ID, name, role, part type and no other content.
		proposal.InputJSON = req.Input.Output[0].Parts[0].ToolCall.InputJSON
		if !reflect.DeepEqual(resp.TransformedInput, req.Input) {
			return rejected
		}
		return nil
	})
}
