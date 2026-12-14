// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	sigilsink "github.com/rknightion/synthkit/internal/sink/sigil"
)

const (
	testPlugin     = `{"enabled":true,"jsonData":{"tenantId":123,"agento11yApiURL":"https://ingest.example/"}}`
	testRuleFields = `"rule_id":"grot_guard_demo","enabled":true,"phase":"postflight","priority":0,
		"selector":"all","match":{"agent_name":"grot-guard-demo"},"evaluator_ids":[],
		"action_on_fail":"deny","short_circuit":true,"tool_filter":{"blocked_names":["Edit"]}}`
	testRule   = "{" + testRuleFields
	testStored = `{"tenant_id":"123","created_by":"private","updated_at":"2026-01-01T00:00:00Z",` + testRuleFields
	testDeny   = `{"action":"deny","rule_id":"grot_guard_demo","evaluations":[
		{"rule_id":"grot_guard_demo","evaluator_kind":"tool_filter","evaluator_id":"tool_filter","passed":false}]}`
)

func guardInventory(items string) string {
	return `{"items":[` + items + `],"next_cursor":""}`
}

func testGuard(t *testing.T, settings string, rules, probe http.HandlerFunc) *Guard {
	t.Helper()
	admin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer admin-only" || r.Header.Get("X-Scope-OrgID") != "" {
			t.Error("wrong credentials on Grafana request")
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/plugins/grafana-agento11y-app/settings":
			fmt.Fprint(w, settings)
		case r.URL.Path == "/api/plugins/grafana-agento11y-app/resources/eval/hook-rules" && rules != nil:
			if r.Method == http.MethodGet && r.URL.Query().Get("limit") != "500" {
				t.Error("missing inventory limit")
			}
			rules(w, r)
		default:
			t.Errorf("unexpected admin request %s %s", r.Method, r.URL)
		}
	}))
	t.Cleanup(admin.Close)
	g, err := NewGuard(admin.URL, "admin-only", "https://ingest.example", "123", "delivery-only")
	if err != nil {
		t.Fatal(err)
	}
	g.admin.client.Transport = admin.Client().Transport
	hooks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "123" || pass != "delivery-only" || r.URL.Path != "/api/v1/hooks:evaluate" || probe == nil {
			t.Error("unexpected probe or incorrect delivery credentials")
			return
		}
		probe(w, r)
	}))
	t.Cleanup(hooks.Close)
	g.hooks, err = sigilsink.NewHooks(hooks.URL, "123", "delivery-only")
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func TestGuardRequiresBoundDelivery(t *testing.T) {
	for _, cfg := range [][3]string{{"http://example.test", "123", "key"}, {"https://example.test", "", "key"}, {"https://example.test", "123", ""}} {
		if _, err := NewGuard("https://grafana.example", "token", cfg[0], cfg[1], cfg[2]); err == nil {
			t.Errorf("accepted invalid configuration %q", cfg[0])
		}
	}
	for _, settings := range []string{
		`{}`, strings.Replace(testPlugin, "true", "false", 1),
		strings.Replace(testPlugin, "123", `"other"`, 1),
		strings.Replace(testPlugin, "ingest", "other", 1),
	} {
		g := testGuard(t, settings, nil, nil)
		if _, err := g.Apply(t.Context()); err == nil {
			t.Fatal("accepted mismatched plugin settings")
		}
	}
}

func TestGuardCreatesOnceAndReadsBack(t *testing.T) {
	var writes, reads atomic.Int32
	g := testGuard(t, strings.Replace(testPlugin, "123", `"123"`, 1), func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			reads.Add(1)
			if writes.Load() == 0 {
				fmt.Fprint(w, guardInventory(""))
			} else {
				fmt.Fprint(w, guardInventory(testStored))
			}
		case http.MethodPost:
			if writes.Add(1) != 1 || reads.Load() != 2 || r.Header.Get("Content-Type") != "application/json" {
				t.Error("unexpected create request")
			}
			var want, got any
			if json.Unmarshal([]byte(testRule), &want) != nil || json.NewDecoder(r.Body).Decode(&got) != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("unexpected rule %v", got)
			}
			fmt.Fprint(w, testStored)
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}, nil)
	if status, err := g.Check(t.Context()); err != nil || status.State != "missing" || writes.Load() != 0 {
		t.Fatalf("initial Check = %+v %v", status, err)
	}
	for range 2 {
		status, err := g.Apply(t.Context())
		if err != nil || status != (GuardStatus{State: "ready", RuleID: "grot_guard_demo", AgentName: "grot-guard-demo"}) {
			t.Fatalf("Apply = %+v %v", status, err)
		}
	}
	if writes.Load() != 1 || reads.Load() != 4 {
		t.Fatalf("writes = %d, reads = %d", writes.Load(), reads.Load())
	}
}

func TestGuardRejectsUnconfirmedCreateWithoutRetry(t *testing.T) {
	for _, code := range []int{http.StatusOK, http.StatusConflict, http.StatusBadGateway} {
		var writes atomic.Int32
		g := testGuard(t, testPlugin, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				fmt.Fprint(w, guardInventory(""))
				return
			}
			writes.Add(1)
			w.WriteHeader(code)
			fmt.Fprint(w, testStored)
		}, nil)
		status, err := g.Apply(t.Context())
		if err == nil || strings.Contains(err.Error(), "private") || status.State == "ready" || writes.Load() != 1 {
			t.Fatalf("status %+v, error %v, writes %d", status, err, writes.Load())
		}
	}
}

func readRules(t *testing.T, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected write %s", r.Method)
		}
		fmt.Fprint(w, body)
	}
}

func TestGuardRejectsDriftAndUncertainInventory(t *testing.T) {
	for _, list := range []string{
		`{}`, `{"items":[],"next_cursor":"501"}`,
		guardInventory(strings.Replace(testStored, "123", "456", 1)),
		guardInventory(strings.Replace(testStored, "grot-guard-demo", "*", 1)),
		guardInventory(strings.Replace(testStored, "true", "false", 1)),
		guardInventory(strings.Replace(testStored, "Edit", "Other", 1)),
		guardInventory(strings.Replace(testStored, "[]", `["judge"]`, 1)),
		guardInventory(strings.Replace(testStored, `"priority":0`, `"priority":0,"policy_service":{}`, 1)),
		guardInventory(testStored + "," + testStored),
		guardInventory(testStored + `,{"tenant_id":"123","rule_id":"other","enabled":true,"phase":"all","match":{}}`),
		guardInventory(`{"tenant_id":"123","rule_id":"other","enabled":true,"phase":"postflight","match":{"agent_name":["other"," GROT-* "]}}`),
	} {
		g := testGuard(t, testPlugin, readRules(t, list), nil)
		if status, err := g.Check(t.Context()); err == nil && status.State != "conflict" {
			t.Fatalf("unexpected Check = %+v for %s", status, list)
		}
		if _, err := g.Apply(t.Context()); err == nil {
			t.Fatal("unsafe Apply succeeded")
		}
		if _, err := g.Exercise(t.Context()); err == nil {
			t.Fatal("unsafe Exercise succeeded")
		}
	}
}

func TestGuardExercisesTwoProposalsOnly(t *testing.T) {
	list := guardInventory(testStored + `,{"tenant_id":"123","rule_id":"other","enabled":true,"phase":"all","match":{"agent_name":"different-*"}}`)
	var calls atomic.Int32
	bodies := make(chan string, 2)
	g := testGuard(t, testPlugin, readRules(t, list), func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		switch calls.Add(1) {
		case 1:
			bodies <- string(b)
			fmt.Fprint(w, `{"action":"allow","evaluations":null}`)
		case 2:
			bodies <- string(b)
			fmt.Fprint(w, testDeny)
		default:
			t.Error("unexpected extra proposal")
		}
	})
	status, err := g.Exercise(t.Context())
	if err != nil || status.State != "verified" || status.Read != "allow" || status.Edit != "deny" || calls.Load() != 2 {
		t.Fatalf("Exercise = %+v %v, calls %d", status, err, calls.Load())
	}
	var conversation, lastID string
	for _, name := range []string{"Read", "Edit"} {
		var req struct {
			Phase   string
			Context struct {
				Agent        string `json:"agent_name"`
				Conversation string `json:"conversation_id"`
			}
			Input struct {
				Output []struct {
					Parts []struct {
						Tool struct{ ID, Name string } `json:"tool_call"`
					}
				}
			}
		}
		body := <-bodies
		if json.Unmarshal([]byte(body), &req) != nil || req.Phase != "postflight" || req.Context.Agent != "grot-guard-demo" ||
			req.Context.Conversation == "" || (conversation != "" && conversation != req.Context.Conversation) ||
			len(req.Input.Output) != 1 || len(req.Input.Output[0].Parts) != 1 {
			t.Fatalf("incorrect proposal %s", body)
		}
		call := req.Input.Output[0].Parts[0].Tool
		if call.Name != name || call.ID == "" || call.ID == lastID {
			t.Fatalf("incorrect call %+v", call)
		}
		conversation, lastID = req.Context.Conversation, call.ID
	}
}

func TestGuardRequiresBothExpectedVerdicts(t *testing.T) {
	for _, response := range []string{testDeny, `{"action":"allow"}`} {
		var calls atomic.Int32
		g := testGuard(t, testPlugin, readRules(t, guardInventory(testStored)), func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			fmt.Fprint(w, response)
		})
		status, err := g.Exercise(t.Context())
		if err == nil || status.State == "verified" || (response == testDeny && calls.Load() != 1) {
			t.Fatalf("incorrectly handled verdict pair %+v %v, calls %d", status, err, calls.Load())
		}
	}
}
