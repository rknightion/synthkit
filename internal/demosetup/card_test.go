// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
)

const cardModels = `{"models":[{"id":"judge-a","provider":"bedrock"}]}`

func TestCardCreation(t *testing.T) {
	for _, tc := range []struct {
		name       string
		vanish     bool
		wantWrites int
	}{
		{"create once and reuse", false, 4},
		{"earlier evaluator vanishes after second create", true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids := []string{"grot_desk_brief", "grot_card_shape", "grot_card_wording", "grot_card_relevance"}
			var mu sync.Mutex
			var stored []string
			a := testEvaluationAdmin(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET " + evaluationAPI + "judge/models?provider=bedrock":
					fmt.Fprint(w, cardModels)
				case "GET " + evaluationAPI + "rules?limit=500":
					rules := ""
					if len(stored) == 4 {
						rules = storedRule
					}
					fmt.Fprint(w, evaluationList(rules))
				case "GET " + evaluationAPI + "evaluators?limit=500":
					items := stored
					if tc.vanish && len(items) == 2 {
						items = items[1:]
					}
					fmt.Fprint(w, evaluationList(strings.Join(items, ",")))
				case "POST " + evaluationAPI + "evaluators":
					var body map[string]any
					if json.NewDecoder(r.Body).Decode(&body) != nil || len(stored) >= tc.wantWrites || body["evaluator_id"] != ids[len(stored)] {
						t.Errorf("unexpected evaluator creation %v after %d writes", body["evaluator_id"], len(stored))
						w.WriteHeader(http.StatusConflict)
						return
					}
					if body["evaluator_id"] == "grot_card_relevance" {
						cfg, _ := body["config"].(map[string]any)
						if body["kind"] != "llm_judge" || cfg["provider"] != "bedrock" || cfg["model"] != "judge-a" {
							t.Error("judge did not use the selected model")
						}
					}
					body["tenant_id"] = "123"
					data, _ := json.Marshal(body)
					stored = append(stored, string(data))
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			prepare := func() error { return a.prepareCards(t.Context(), "123", "judge-a", cardEvaluators("judge-a")) }
			if err := prepare(); (err != nil) != tc.vanish {
				t.Fatalf("prepareCards error = %v", err)
			}
			if !tc.vanish {
				if err := prepare(); err != nil {
					t.Fatal(err)
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if len(stored) != tc.wantWrites {
				t.Errorf("got %d writes, want %d", len(stored), tc.wantWrites)
			}
		})
	}
}

func TestCardPreparationRefusesUnsafeCreates(t *testing.T) {
	const trialRule = `{"tenant_id":"123","rule_id":"other","enabled":true,"evaluator_ids":["other","grot_card_relevance"]}`
	const conflict = `{"tenant_id":"123","evaluator_id":"grot_card_shape","kind":"regex","version":"1"}`
	for _, tc := range []struct{ name, models, evaluators, rules string }{
		{"model unavailable", `{"models":[{"id":"judge-b","provider":"bedrock"},{"id":"judge-a","provider":"other"}]}`, "", ""},
		{"different trial evaluator", cardModels, conflict, ""},
		{"orphaned online rule", cardModels, "", storedRule},
		{"conflicting shared evaluator", cardModels, strings.Replace(storedEvaluator, "220", "100", 1), ""},
		{"trial judge referenced online", cardModels, storedEvaluator, storedRule + "," + trialRule},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := testEvaluationAdmin(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET " + evaluationAPI + "judge/models?provider=bedrock":
					fmt.Fprint(w, tc.models)
				case "GET " + evaluationAPI + "rules?limit=500":
					fmt.Fprint(w, evaluationList(tc.rules))
				case "GET " + evaluationAPI + "evaluators?limit=500":
					fmt.Fprint(w, evaluationList(tc.evaluators))
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			if err := a.prepareCards(t.Context(), "123", "judge-a", cardEvaluators("judge-a")); err == nil {
				t.Fatal("unverified trial setup accepted")
			}
		})
	}
}

func cardReportRow(id string, passed bool) string {
	ref := fmt.Sprintf(`"experiment_id":"demo","trial_id":"demo-%[1]s","test_case_id":"%[1]s","conversation_id":"demo-chat-%[1]s"`, id)
	score := ref + `,"evaluator_version":"1",`
	return fmt.Sprintf(`{"test_case_id":"%s","trials":[{"trial":{%s,"status":"completed"},"scores":[
		{%s"evaluator_id":"grot_card_relevance","score_key":"answers_reader","report_role":"primary_verdict","passed":%t},
		{%s"evaluator_id":"grot_card_shape","score_key":"card_has_source","report_role":"diagnostic","passed":true},
		{%s"evaluator_id":"grot_desk_brief","score_key":"fits_reader_card","report_role":"diagnostic","passed":true},
		{%s"evaluator_id":"grot_card_wording","score_key":"no_placeholder","report_role":"diagnostic","passed":true}
	]}]}`, id, ref, score, passed, score, score, score)
}

func TestCardReport(t *testing.T) {
	const report = `{"experiment":{"experiment_id":"demo","tenant_id":"123","status":"completed","online_evaluations_enabled":false},
		"summary":{"trial_count":2,"completed_count":2,"pass_denominator":2,"pass_count":1},"rows":[`
	first, second := cardReportRow("away", false), cardReportRow("home", true)
	valid := report + first + "," + second + "]}"
	check := func(name, body string, want CardResult) {
		t.Run(name, func(t *testing.T) {
			if !json.Valid([]byte(body)) {
				t.Fatal("invalid fixture JSON")
			}
			a := testEvaluationAdmin(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.RequestURI() != evaluationAPI+"experiments/demo/report" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				fmt.Fprint(w, body)
			})
			out := CardResult{RunID: "demo"}
			err := a.readCardReport(t.Context(), "123", []cardCase{{ID: "home"}, {ID: "away"}}, cardEvaluators("judge-a"), &out)
			if (err == nil) != (want.Total > 0) || out != want {
				t.Errorf("report = %+v, error = %v, want %+v", out, err, want)
			}
		})
	}
	check("mixed verdicts", valid, CardResult{RunID: "demo", Passed: 1, Total: 2})
	failed := strings.Replace(valid, second, cardReportRow("home", false), 1)
	check("all failed", strings.Replace(failed, `"pass_count":1`, `"pass_count":0`, 1), CardResult{RunID: "demo", Total: 2})
	for _, tc := range []struct{ name, from, to string }{
		{"different tenant", "123", "456"},
		{"online enabled", `"online_evaluations_enabled":false`, `"online_evaluations_enabled":true`},
		{"missing pass count", `,"pass_count":1`, ""},
		{"wrong summary", `"pass_count":1`, `"pass_count":2`},
		{"duplicate row", second, cardReportRow("away", true)},
		{"other trial", "demo-away", "demo-home"},
		{"mixed score", `"demo-chat-away","evaluator_version"`, `"demo-chat-home","evaluator_version"`},
		{"wrong version", `"evaluator_version":"1"`, `"evaluator_version":"2"`},
		{"duplicate evaluator", "grot_card_shape", "grot_desk_brief"},
		{"wrong key", "answers_reader", "other"},
		{"wrong role", "diagnostic", "primary_verdict"},
		{"missing false verdict", `,"passed":false`, ""},
	} {
		body := strings.Replace(valid, tc.from, tc.to, 1)
		if body == valid {
			t.Fatalf("%s fixture mutation did not match", tc.name)
		}
		check(tc.name, body, CardResult{RunID: "demo"})
	}
}
