// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	evaluationAPI   = "/api/plugins/grafana-agento11y-app/resources/eval/"
	evaluatorFields = `"evaluator_id":"grot_desk_brief","version":"1","kind":"regex",
	  "config":{"pattern":"(?s)^.{1,220}$","reject":false},
	  "output_keys":[{"key":"fits_reader_card","type":"bool","pass_value":true}]}`
	ruleFields = `"rule_id":"grot_desk_brief","enabled":true,"selector":"user_visible_turn",
	  "match":{"agent_name":["grot-orchestrator"],"operation_name":["chat"]},
	  "sample_rate":1,"execution_mode":"parallel","evaluator_ids":["grot_desk_brief"]}`
	storedEvaluator = `{"tenant_id":"123","is_predefined":false,"created_by":"private",` + evaluatorFields
	storedRule      = `{"tenant_id":"123","updated_at":"2026-01-01T00:00:00Z",` + ruleFields
	scoreFields     = `"rule_id":"grot_desk_brief","evaluator_id":"grot_desk_brief","evaluator_version":"1",
	  "agent_name":"grot-orchestrator","score_key":"fits_reader_card","explanation":"private"}`
	passScore = `{"passed":true,` + scoreFields
	failScore = `{"passed":false,` + scoreFields
)

func evaluationList(items string) string {
	return `{"items":[` + items + `],"next_cursor":""}`
}

func testEvaluationAdmin(t *testing.T, handler http.HandlerFunc) *adminClient {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer admin-only" || r.Header.Get("X-Scope-OrgID") != "" {
			t.Error("unexpected evaluation credentials")
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	a, err := newAdmin(server.URL, "admin-only")
	if err != nil {
		t.Fatal(err)
	}
	a.client.Transport = server.Client().Transport
	return a
}

func TestEvaluationCreatesMissingResourcesOnce(t *testing.T) {
	var writes atomic.Int32
	var verified atomic.Bool
	a := testEvaluationAdmin(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET " + evaluationAPI + "evaluators":
			if writes.Load() == 0 {
				fmt.Fprint(w, evaluationList(""))
				return
			}
			verified.Store(true)
			fmt.Fprint(w, evaluationList(storedEvaluator))
		case "GET " + evaluationAPI + "rules":
			if writes.Load() < 2 {
				fmt.Fprint(w, evaluationList(""))
				return
			}
			fmt.Fprint(w, evaluationList(storedRule))
		case "POST " + evaluationAPI + "evaluators", "POST " + evaluationAPI + "rules":
			n := writes.Add(1)
			wantPath, wantBody := "evaluators", evaluatorFields
			if n == 2 {
				if !verified.Load() {
					t.Error("enabled rule before reading the stored evaluator")
				}
				wantPath, wantBody = "rules", ruleFields
			}
			var want, got map[string]any
			if n > 2 || r.URL.Path != evaluationAPI+wantPath || json.Unmarshal([]byte("{"+wantBody), &want) != nil || json.NewDecoder(r.Body).Decode(&got) != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("unexpected write %d to %s: %v", n, r.URL.Path, got)
			}
		case "GET " + evaluationAPI + "rules/grot_desk_brief/scores":
			q := r.URL.Query()
			if q.Get("limit") != "100" || q.Get("evaluator_id") != "grot_desk_brief" || q.Get("agent_name") != "grot-orchestrator" {
				t.Errorf("wrong score query %v", q)
			}
			fmt.Fprint(w, evaluationList(passScore+","+failScore+","+passScore))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
	})
	first, err := a.evaluation(t.Context(), "123", false)
	if err != nil || first.State != "missing" || writes.Load() != 0 {
		t.Fatalf("initial check: %+v %v", first, err)
	}
	for _, apply := range []bool{true, true, false} {
		got, err := a.evaluation(t.Context(), "123", apply)
		raw, e := json.Marshal(got)
		if err != nil || e != nil || got != (EvaluationStatus{State: "ready", Sampled: true, Passed: 2, Failed: 1}) || strings.Contains(string(raw), "private") || writes.Load() != 2 {
			t.Fatalf("apply=%t report=%s writes=%d error=%v", apply, raw, writes.Load(), err)
		}
	}
}

func TestEvaluationRefusesConflictingOrIncompleteInventory(t *testing.T) {
	for _, tc := range []struct{ name, evaluators, rules, state string }{
		{"model judge", evaluationList(strings.Replace(storedEvaluator, "regex", "llm_judge", 1)), evaluationList(""), "conflict"},
		{"broader scope", evaluationList(storedEvaluator), evaluationList(strings.Replace(storedRule, "grot-orchestrator", "*", 1)), "conflict"},
		{"orphan rule", evaluationList(""), evaluationList(storedRule), "conflict"},
		{"other rule uses reserved evaluator", evaluationList(""), evaluationList(`{"tenant_id":"123","rule_id":"other","evaluator_ids":["grot_desk_brief"]}`), "conflict"},
		{"unreadable references", evaluationList(""), evaluationList(`{"tenant_id":"123","rule_id":"other","evaluator_ids":"grot_desk_brief"}`), "unavailable"},
		{"different tenant", evaluationList(strings.Replace(storedEvaluator, "123", "456", 1)), evaluationList(""), "unavailable"},
		{"access denied", "", evaluationList(""), "unavailable"},
		{"partial inventory", evaluationList(""), `{"items":[],"next_cursor":"more"}`, "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testEvaluationAdmin(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET " + evaluationAPI + "evaluators":
					if tc.evaluators == "" {
						http.Error(w, "private", http.StatusForbidden)
						return
					}
					fmt.Fprint(w, tc.evaluators)
				case "GET " + evaluationAPI + "rules":
					fmt.Fprint(w, tc.rules)
				default:
					t.Errorf("unsafe request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			for _, apply := range []bool{false, true} {
				result, err := a.evaluation(t.Context(), "123", apply)
				if result.State != tc.state || result.Sampled || (err != nil) != apply || (err != nil && strings.Contains(err.Error(), "private")) {
					t.Fatalf("apply=%t: got %+v, %v", apply, result, err)
				}
			}
		})
	}
}

func TestEvaluationVerifiesEveryCreateBeforeProceeding(t *testing.T) {
	for _, tc := range []struct {
		name, before, write, after string
		failure                    int
	}{
		{"missing evaluator after create", "", "evaluators", "", 0},
		{"different evaluator after create", "", "evaluators", strings.Replace(storedEvaluator, "220", "450", 1), 0},
		{"missing rule after partial", storedEvaluator, "rules", storedEvaluator, 0},
		{"ambiguous rule create", storedEvaluator, "rules", storedEvaluator, http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes atomic.Int32
			a := testEvaluationAdmin(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET " + evaluationAPI + "evaluators":
					if writes.Load() == 0 {
						fmt.Fprint(w, evaluationList(tc.before))
					} else {
						fmt.Fprint(w, evaluationList(tc.after))
					}
				case "GET " + evaluationAPI + "rules":
					fmt.Fprint(w, evaluationList(""))
				case "POST " + evaluationAPI + tc.write:
					writes.Add(1)
					if tc.failure != 0 {
						http.Error(w, "private", tc.failure)
					}
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			state, err := a.evaluation(t.Context(), "123", true)
			if err == nil || strings.Contains(err.Error(), "private") || writes.Load() != 1 || state.State == "ready" {
				t.Fatalf("report=%+v error=%v writes=%d", state, err, writes.Load())
			}
		})
	}
}

func TestEvaluationRequiresCompleteScopedVerdicts(t *testing.T) {
	for _, tc := range []struct {
		name, page string
		sampled    bool
	}{
		{"no score yet", evaluationList(""), true},
		{"denied", "", false},
		{"invalid response", `{"items":null}`, false},
		{"missing verdict", evaluationList(passScore + ",{" + scoreFields), false},
		{"different agent", evaluationList(strings.Replace(passScore, "grot-orchestrator", "other", 1)), false},
		{"different version", evaluationList(strings.Replace(failScore, `"1"`, `"2"`, 1)), false},
		{"over limit", evaluationList(strings.Repeat(passScore+",", 100) + passScore), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testEvaluationAdmin(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET " + evaluationAPI + "evaluators":
					fmt.Fprint(w, evaluationList(storedEvaluator))
				case "GET " + evaluationAPI + "rules":
					fmt.Fprint(w, evaluationList(storedRule))
				case "GET " + evaluationAPI + "rules/grot_desk_brief/scores":
					if tc.page == "" {
						http.Error(w, "private", http.StatusForbidden)
						return
					}
					fmt.Fprint(w, tc.page)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
			})
			report, err := a.evaluation(t.Context(), "123", false)
			if err != nil || report != (EvaluationStatus{State: "ready", Sampled: tc.sampled}) {
				t.Fatalf("report=%+v error=%v", report, err)
			}
		})
	}
}
