// SPDX-License-Identifier: AGPL-3.0-only

package sigil

import "errors"

// ApplyCapture filters an exclusively owned generation before native export.
// See signals/sigil.md for the independent tool span policy.
func ApplyCapture(out *Generation, mode string) error {
	if mode == "" || mode == "default" {
		mode = CaptureNoToolContent
	}
	if out.Metadata == nil {
		out.Metadata = map[string]any{}
	}
	out.Metadata["agento11y.sdk.content_capture_mode"] = mode
	if mode != CaptureMetadataOnly {
		return nil
	}
	out.SystemPrompt = ""
	if out.CallError != "" {
		category, _ := out.Metadata["error.category"].(string)
		if category == "" {
			category = "sdk_error"
		}
		out.CallError = category
	}
	delete(out.Metadata, "call_error")
	delete(out.Metadata, AttrConversationTitle)
	// The pinned Go policy also removes the legacy title mirror. The pinned
	// Python policy removes the current title only, not arbitrary authored
	// metadata (including an authored legacy key). Never promise blanket scrub.
	if out.Metadata[AttrSDKName] == SDKGo {
		delete(out.Metadata, "sigil.conversation.title")
	}
	for _, messages := range [][]Message{out.Input, out.Output} {
		for _, message := range messages {
			for i := range message.Parts {
				part := &message.Parts[i]
				// Metadata-only removes thinking content but keeps the part a
				// thinking part: the explicit kind survives the now-empty
				// content, which the encoder would otherwise emit as text.
				if part.ToolCall == nil && part.ToolResult == nil && part.Media == nil && (part.Thinking != "" || part.ProviderType == "thinking") {
					part.Kind = PartKindThinking
					part.Thinking = ""
				}
				if part.Media != nil && out.Metadata[AttrSDKName] == SDKPython {
					return errors.New("Python media parts not admitted by pipeline")
				}
				part.Text = ""
				if part.ToolCall != nil {
					part.ToolCall.InputJSON = nil
				}
				if part.ToolResult != nil {
					part.ToolResult.Content = ""
					part.ToolResult.ContentJSON = nil
				}
				if part.Media != nil {
					part.Media.URL = ""
				}
			}
		}
	}
	for i := range out.Tools {
		out.Tools[i].Description = ""
		out.Tools[i].InputSchemaJSON = nil
	}
	return nil
}
