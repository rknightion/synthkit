// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	testRedactionFields = `"rule_id":"grot_redaction_demo","enabled":true,"phase":"postflight","priority":0,
		"selector":"all","match":{"agent_name":"grot-redaction-demo"},"evaluator_ids":[],
		"action_on_fail":"warn","short_circuit":false,"redact":{"patterns":[{"id":"ticket","regex":"GROT-TICKET-[0-9]{6}"}]}}`
	testRedactionStored = `{"tenant_id":"123","created_by":"private",` + testRedactionFields
)

func TestRedactionCreatesOnceAlongsideToolFilter(t *testing.T) {
	var writes, reads, probes atomic.Int32
	g := testGuard(t, testPlugin, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			reads.Add(1)
			items := testStored
			if writes.Load() == 1 {
				items += "," + testRedactionStored
			}
			fmt.Fprint(w, guardInventory(items))
		case http.MethodPost:
			var want, got any
			if writes.Add(1) != 1 || reads.Load() != 2 ||
				json.Unmarshal([]byte("{"+testRedactionFields), &want) != nil ||
				json.NewDecoder(r.Body).Decode(&got) != nil || !reflect.DeepEqual(got, want) {
				t.Error("unexpected rule creation")
			}
			fmt.Fprint(w, testRedactionStored)
		default:
			t.Errorf("unexpected admin method %s", r.Method)
		}
	}, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Phase   string
			Context struct {
				Agent        string `json:"agent_name"`
				Conversation string `json:"conversation_id"`
			}
			Input struct {
				Output []struct {
					Role  string
					Parts []struct {
						Kind string
						Call struct {
							ID, Name string
							Args     map[string]string `json:"input_json"`
						} `json:"tool_call"`
					}
				}
			}
		}
		if r.Method != http.MethodPost || probes.Add(1) != 1 || json.NewDecoder(r.Body).Decode(&req) != nil ||
			req.Phase != "postflight" || req.Context.Agent != "grot-redaction-demo" || req.Context.Conversation == "" ||
			len(req.Input.Output) != 1 || req.Input.Output[0].Role != "assistant" || len(req.Input.Output[0].Parts) != 1 {
			t.Error("unexpected redaction hook")
			return
		}
		part := req.Input.Output[0].Parts[0]
		if part.Kind != "tool_call" || part.Call.ID == "" || part.Call.Name != "lookup_match_ticket" ||
			len(part.Call.Args) != 2 || part.Call.Args["fixture"] != "driftglass" || part.Call.Args["ticket"] != "GROT-TICKET-593102" {
			t.Error("unexpected tool proposal")
			return
		}
		args := base64.StdEncoding.EncodeToString([]byte(`{"ticket":"[REDACTED]","fixture":"driftglass"}`))
		fmt.Fprintf(w, `{"action":"allow","rule_id":"grot_redaction_demo","evaluations":null,
			"transformed_input":{"output":[{"role":"assistant","parts":[{"kind":"tool_call",
			"tool_call":{"id":%q,"name":"lookup_match_ticket","input_json":%q}}]}]}}`, part.Call.ID, args)
	})

	if status, err := g.CheckRedaction(t.Context()); err != nil || status.State != "missing" || writes.Load() != 0 {
		t.Fatalf("initial CheckRedaction = %+v %v", status, err)
	}
	for range 2 {
		status, err := g.ApplyRedaction(t.Context())
		if err != nil || status != (RedactionStatus{State: "ready", RuleID: "grot_redaction_demo", AgentName: "grot-redaction-demo"}) {
			t.Fatalf("ApplyRedaction = %+v %v", status, err)
		}
	}
	if writes.Load() != 1 || reads.Load() != 4 || probes.Load() != 0 {
		t.Fatal("expected one create, confirmed by readback, without any proposal")
	}
	if status, err := g.Check(t.Context()); err != nil || status.State != "ready" {
		t.Fatalf("tool filter affected by redaction setup: %+v %v", status, err)
	}
	status, err := g.ExerciseRedaction(t.Context())
	if err != nil || status.State != "verified" || probes.Load() != 1 || reads.Load() != 6 {
		t.Fatalf("ExerciseRedaction = %+v %v", status, err)
	}
}

func TestRedactionRefusesDriftAndOverlap(t *testing.T) {
	for _, list := range []string{
		`{"items":[],"next_cursor":"more"}`,
		guardInventory(strings.Replace(testRedactionStored, "123", "other", 1)),
		guardInventory(strings.Replace(testRedactionStored, "grot-redaction-demo", "*", 1)),
		guardInventory(strings.Replace(testRedactionStored, "postflight", "preflight", 1)),
		guardInventory(strings.Replace(testRedactionStored, "{6}", "{7}", 1)),
		guardInventory(strings.Replace(testRedactionStored, "[]", `["judge"]`, 1)),
		guardInventory(strings.Replace(testRedactionStored, `"priority":0`, `"priority":0,"policy_service":{}`, 1)),
		guardInventory(testRedactionStored + "," + testRedactionStored),
		guardInventory(testRedactionStored + `,{"tenant_id":"123","rule_id":"other","enabled":true,"phase":"all","match":{}}`),
		guardInventory(`{"tenant_id":"123","rule_id":"other","enabled":true,"phase":"postflight","match":{"agent_name":["other","GROT-REDACTION-*"]}}`),
	} {
		g := testGuard(t, testPlugin, readRules(t, list), nil)
		if s, err := g.CheckRedaction(t.Context()); err == nil && s.State != "conflict" {
			t.Fatalf("unsafe inventory: %+v", s)
		}
		if _, err := g.ApplyRedaction(t.Context()); err == nil {
			t.Fatal("applied rule against uncertain inventory")
		}
		if _, err := g.ExerciseRedaction(t.Context()); err == nil {
			t.Fatal("probed against uncertain inventory")
		}
	}
}

func TestRedactionRequiresStoredRuleAndTransformedProposal(t *testing.T) {
	var writes atomic.Int32
	g := testGuard(t, testPlugin, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, guardInventory(""))
			return
		}
		writes.Add(1)
		fmt.Fprint(w, testRedactionStored)
	}, nil)
	if s, err := g.ApplyRedaction(t.Context()); err == nil || s.State == "ready" || writes.Load() != 1 {
		t.Fatal("unconfirmed create succeeded or was retried")
	}
	g = testGuard(t, testPlugin, readRules(t, guardInventory(testRedactionStored)), func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"action":"allow","rule_id":"grot_redaction_demo","reason":"private"}`)
	})
	if s, err := g.ExerciseRedaction(t.Context()); err == nil || strings.Contains(err.Error(), "private") || s.State == "verified" {
		t.Fatalf("plain allow reported as redaction: %+v %v", s, err)
	}
}
