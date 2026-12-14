// SPDX-License-Identifier: AGPL-3.0-only

package sigil

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	nativesigil "github.com/rknightion/synthkit/internal/sigil"
)

func TestProbeToolCallSendsOnlyProposedAssistantOutput(t *testing.T) {
	hs := newHookServer(t, http.StatusOK, `{"action":"deny","rule_id":"demo","evaluations":[{"rule_id":"demo","evaluator_kind":"tool_filter","evaluator_id":"tool_filter","passed":false}]}`)
	h := newTestHooks(t, hs.srv.URL)
	call := nativesigil.ToolCall{ID: "call-1", Name: "Edit", InputJSON: []byte(`{"file_path":"README.md"}`)}
	action, err := h.ProbeToolCall(t.Context(), fixtureStage(), call, "demo")
	if err != nil || action != "deny" || hs.count() != 1 {
		t.Fatalf("action = %q, error = %v, requests = %d", action, err, hs.count())
	}
	want := []byte(`{
		"phase":"postflight",
		"context":{"agent_name":"conformance-agent","agent_version":"1.2.3","conversation_id":"conv-hooks-conformance",
			"trace_id":"0123456789abcdef0123456789abcdef","span_id":"0123456789abcdef",
			"model":{"provider":"anthropic","name":"claude-sonnet-4"}},
		"input":{"output":[{"role":"assistant","parts":[{"kind":"tool_call",
			"tool_call":{"id":"call-1","name":"Edit","input_json":{"file_path":"README.md"}}}]}]}
	}`)
	if !bytes.Equal(canonicalJSON(t, hs.bodies[0]), canonicalJSON(t, want)) {
		t.Fatalf("unexpected hook proposal %s", hs.bodies[0])
	}
	if hs.methods[0] != http.MethodPost || hs.paths[0] != "/api/v1/hooks:evaluate" ||
		hs.headers[0].Get("X-Scope-OrgID") != "tenant-1" || hs.headers[0].Get("Authorization") != h.auth {
		t.Fatal("probe did not use the authenticated delivery endpoint")
	}
}

func TestProbeToolCallRejectsUnprovenVerdicts(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"action":"warn"}`, `{"action":"allow","transformed_input":{"output":[]}}`,
		`{"action":"allow","evaluations":[{"passed":false}]}`,
		`{"action":"deny","rule_id":"demo"}`,
		`{"action":"deny","rule_id":"private","evaluations":[{"rule_id":"private","evaluator_kind":"tool_filter","evaluator_id":"tool_filter","passed":false}]}`,
		`{"action":"deny","rule_id":"demo","evaluations":[{"rule_id":"demo","evaluator_kind":"tool_filter","evaluator_id":"tool_filter"}]}`,
		`{"action":"deny","rule_id":"demo","evaluations":[{"rule_id":"demo","evaluator_kind":"tool_filter","evaluator_id":"tool_filter","passed":true}]}`,
		`{"action":"deny","rule_id":"demo","evaluations":[{"rule_id":"demo","evaluator_kind":"other","evaluator_id":"other","passed":false}]}`,
	} {
		hs := newHookServer(t, http.StatusOK, body)
		h := newTestHooks(t, hs.srv.URL)
		got, err := h.ProbeToolCall(t.Context(), fixtureStage(), nativesigil.ToolCall{Name: "Edit"}, "demo")
		if err == nil || got != "" || strings.Contains(err.Error(), "private") || hs.count() != 1 {
			t.Fatalf("unexpected verdict %q or error %v for %s", got, err, body)
		}
	}
}
