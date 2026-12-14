// SPDX-License-Identifier: AGPL-3.0-only

package sigil

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	nativesigil "github.com/rknightion/synthkit/internal/sigil"
)

const redactionResponse = `{"action":"allow","rule_id":"demo","evaluations":[],
	"transformed_input":{"output":[{"role":"assistant","parts":[{"kind":"tool_call",
	"tool_call":{"id":"call-1","name":"lookup","input_json":{"ticket":"[REDACTED]","section":"east"}}}]}]}}`

func TestProbeToolRedactionRequiresOnlyTheExpectedChange(t *testing.T) {
	call := nativesigil.ToolCall{ID: "call-1", Name: "lookup", InputJSON: []byte(`{"ticket":"demo-123","section":"east"}`)}
	want := map[string]string{"ticket": "[REDACTED]", "section": "east"}
	encoded := base64.StdEncoding.EncodeToString([]byte(`{"section":"east","ticket":"[REDACTED]"}`))
	const args = `{"ticket":"[REDACTED]","section":"east"}`
	for _, body := range []string{redactionResponse, strings.Replace(redactionResponse, args, `"`+encoded+`"`, 1)} {
		hs := newHookServer(t, http.StatusOK, body)
		h := newTestHooks(t, hs.srv.URL)
		if err := h.ProbeToolRedaction(t.Context(), fixtureStage(), call, "demo", want); err != nil || hs.count() != 1 {
			t.Fatalf("redaction failed: %v, calls %d", err, hs.count())
		}
		expected := []byte(`{
			"phase":"postflight",
			"context":{"agent_name":"conformance-agent","agent_version":"1.2.3","conversation_id":"conv-hooks-conformance",
				"trace_id":"0123456789abcdef0123456789abcdef","span_id":"0123456789abcdef",
				"model":{"provider":"anthropic","name":"claude-sonnet-4"}},
			"input":{"output":[{"role":"assistant","parts":[{"kind":"tool_call",
				"tool_call":{"id":"call-1","name":"lookup","input_json":{"ticket":"demo-123","section":"east"}}}]}]}
		}`)
		if !bytes.Equal(canonicalJSON(t, hs.bodies[0]), canonicalJSON(t, expected)) {
			t.Fatal("expected one unredacted proposal, without model input or a result")
		}
	}
}

func TestProbeToolRedactionRejectsUnprovenTransformations(t *testing.T) {
	call := nativesigil.ToolCall{ID: "call-1", Name: "lookup", InputJSON: []byte(`{"ticket":"demo-123","section":"east"}`)}
	want := map[string]string{"ticket": "[REDACTED]", "section": "east"}
	for _, change := range [][2]string{
		{"allow", "deny"}, {"demo", "other"}, {"[]", `[{"passed":true}]`},
		{"transformed_input", "other"}, {"assistant", "tool"}, {"call-1", "call-2"},
		{"lookup", "other"}, {`"kind":"tool_call"`, `"kind":"text"`},
		{`"parts":[`, `"parts":[{"kind":"text","text":"private"},`},
		{`"output":[`, `"output":[{"role":"assistant","parts":[]},`},
		{`"output":[`, `"system_prompt":"private","output":[`},
		{"[REDACTED]", "demo-123"}, {"east", "west"},
		{`"section":"east"`, `"section":"east","other":"private"`},
		{`{"ticket":"[REDACTED]","section":"east"}`, `{"redacted":"[REDACTED]"}`},
		{`{"ticket":"[REDACTED]","section":"east"}`, `"invalid"`},
	} {
		reply := strings.Replace(redactionResponse, change[0], change[1], 1)
		hs := newHookServer(t, http.StatusOK, reply)
		h := newTestHooks(t, hs.srv.URL)
		err := h.ProbeToolRedaction(t.Context(), fixtureStage(), call, "demo", want)
		if err == nil || strings.Contains(err.Error(), "private") || hs.count() != 1 {
			t.Fatalf("change %q returned %v, requests %d", change[0], err, hs.count())
		}
	}
}

func TestProbeToolRedactionRejectsNoOpExpectation(t *testing.T) {
	hs := newHookServer(t, http.StatusOK, redactionResponse)
	h := newTestHooks(t, hs.srv.URL)
	call := nativesigil.ToolCall{ID: "call-1", Name: "lookup", InputJSON: []byte(`{"ticket":"[REDACTED]","section":"east"}`)}
	want := map[string]string{"ticket": "[REDACTED]", "section": "east"}
	if err := h.ProbeToolRedaction(t.Context(), fixtureStage(), call, "demo", want); err == nil || hs.count() != 0 {
		t.Fatal("no-op redaction expectation admitted")
	}
}
