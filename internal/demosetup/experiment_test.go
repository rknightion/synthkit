// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type cardExchange struct {
	request, body, response string
}

func cardExchanges() []cardExchange {
	const root = "/api/v1/experiment-runs"
	const trials = root + "/demo/trials"
	const run = `{"experiment_id":"demo","online_evaluations_enabled":false,"planned_trial_count":2`
	steps := []cardExchange{{
		"POST " + root + ":upsert",
		run + `,"name":"Grot reader card QA","tags":["grot","matchdesk"]}`,
		`{"created":true,"run":` + run + `,"tenant_id":"123","status":"running"}}`,
	}}
	for _, id := range []string{"home", "away"} {
		trial := trials + "/demo-" + id
		identity := fmt.Sprintf(`"trial_id":"demo-%[1]s","test_case_id":"%[1]s"`, id)
		link := fmt.Sprintf(`"conversation_id":"demo-chat-%s"`, id)
		record := `{"experiment_id":"demo",` + identity + `,"attempt":1`
		chat := fmt.Sprintf(`%s,"agent_name":"grot-card-preview","agent_version":"1.0.0","operation_name":"generateText","model":{"provider":"bedrock","name":"claude-sonnet-4-6"},"response_model":"claude-sonnet-4-6","stop_reason":"stop","input":[{"role":"MESSAGE_ROLE_USER","parts":[{"text":"Who scored %s?"}]}],"output":[{"role":"MESSAGE_ROLE_ASSISTANT","parts":[{"text":"%s side"}]}],"tags":{"experiment_id":"demo","task_id":"%s"}`, link, id, id, id)
		genID := `"demo-gen-` + id + `"`
		steps = append(steps,
			cardExchange{"POST " + trials, "{" + identity + `,"attempt":1,"status":"running"}`, record + `,"status":"running"}`},
			cardExchange{"POST /api/v1/generations:export", `{"generations":[{"id":` + genID + `,"mode":"GENERATION_MODE_SYNC",` + chat + `}]}`, `{"results":[{"generation_id":` + genID + `,"accepted":true}]}`},
			cardExchange{"GET /api/plugins/grafana-agento11y-app/resources/query/conversations/demo-chat-" + id, "", "{" + link + `,"generation_count":1,"generations":[{"generation_id":` + genID + `,` + chat + `}]}`},
			cardExchange{"PATCH " + trial, "{" + link + "}", record + "," + link + `,"status":"running"}`},
		)
		for i, evaluator := range []string{"brief", "shape", "wording", "judge"} {
			role := "diagnostic"
			if evaluator == "judge" {
				role = "primary_verdict"
			}
			body := fmt.Sprintf(`"evaluator_id":"%s","evaluator_version":"1","report_role":"%s"`, evaluator, role)
			evaluationID := fmt.Sprintf("teval_%032d", i)
			if evaluator == "judge" {
				evaluationID = "eval-conformance-1"
			}
			result := record + "," + link + "," + body + `,"evaluation_id":"` + evaluationID + `","status":"success"}`
			trigger := cardExchange{"POST " + trial + ":evaluate", "{" + body + "}", result}
			if id == "home" && evaluator == "brief" {
				trigger.response = strings.Replace(result, "success", "queued", 1)
				steps = append(steps, trigger, cardExchange{"GET " + trial + "/evaluations/" + evaluationID, "", result})
			} else {
				steps = append(steps, trigger)
			}
		}
		steps = append(steps, cardExchange{"PATCH " + trial, "{" + link + `,"status":"completed"}`, record + "," + link + `,"status":"completed"}`})
	}
	return append(steps, cardExchange{"POST " + root + "/demo:finalize", `{"status":"completed"}`, `{"run":` + run + `,"tenant_id":"123","status":"completed"}}`})
}

func exerciseCardTrials(t *testing.T, steps []cardExchange) error {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		request := r.Method + " " + r.URL.RequestURI()
		if len(steps) == 0 || steps[0].request != request {
			t.Errorf("unexpected request %s", request)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		step := steps[0]
		steps = steps[1:]
		if strings.HasPrefix(r.URL.Path, "/api/plugins/") {
			if r.Header.Get("Authorization") != "Bearer admin" || r.Header.Get("X-Scope-OrgID") != "" {
				t.Error("expected only admin auth for readback")
			}
		} else if user, pass, ok := r.BasicAuth(); !ok || user != "123" || pass != "delivery" || r.Header.Get("X-Scope-OrgID") != "123" {
			t.Error("expected tenant and delivery credentials for experiment ingest")
		}
		var got, want map[string]any
		if step.body == "" {
			if data, _ := io.ReadAll(r.Body); len(data) != 0 {
				t.Errorf("%s sent a body %q", request, data)
			}
		} else {
			if json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal([]byte(step.body), &want) != nil {
				t.Errorf("invalid JSON for %s", request)
			}
			if request == "POST /api/v1/generations:export" {
				if gens, ok := got["generations"].([]any); ok && len(gens) == 1 {
					g, _ := gens[0].(map[string]any)
					if g["completed_at"] == nil || g["started_at"] == nil {
						t.Error("missing generation timing")
					}
					delete(g, "completed_at")
					delete(g, "started_at")
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s body = %v, want %v", request, got, want)
			}
		}
		fmt.Fprint(w, step.response)
	}))
	admin := &adminClient{origin: server.URL, client: server.Client(), token: "admin"}
	ingest := &adminClient{origin: server.URL, client: server.Client(), token: "delivery", ingestTenant: "123"}
	s := &Service{guard: &Guard{admin: admin}}
	err := s.runCardTrials(t.Context(), "demo", ingest, []cardCase{
		{"home", "Who scored home?", "home side"}, {"away", "Who scored away?", "away side"},
	}, []string{"brief", "shape", "wording", "judge"})
	server.Close()
	if len(steps) != 0 {
		t.Errorf("missing %s and %d subsequent requests", steps[0].request, len(steps)-1)
	}
	return err
}

func TestCardTrials(t *testing.T) {
	if err := exerciseCardTrials(t, cardExchanges()); err != nil {
		t.Fatal(err)
	}
}

func TestCardTrialsStopOnAmbiguousResponse(t *testing.T) {
	for _, tc := range []struct {
		name, requestSuffix, old, altered string
	}{
		{"other tenant", ":upsert", `"tenant_id":"123"`, `"tenant_id":"456"`},
		{"other trial count", ":upsert", `"planned_trial_count":2`, `"planned_trial_count":3`},
		{"existing run", ":upsert", `"created":true`, `"created":false`},
		{"online rules", ":upsert", `"online_evaluations_enabled":false`, `"online_evaluations_enabled":true`},
		{"other trial", "/trials", "demo-home", "demo-away"},
		{"partial rejection", ":export", `"accepted":true`, `"accepted":false,"error":"sensitive"`},
		{"extra generation", "/demo-chat-home", `"generation_count":1`, `"generation_count":2`},
		{"other answer", "/demo-chat-home", "home side", "sensitive"},
		{"extra part", "/demo-chat-home", `{"text":"home side"}`, `{"text":"home side"},{"text":"sensitive"}`},
		{"unexpected prompt", "/demo-chat-home", `"agent_name":`, `"system_prompt":"sensitive","agent_name":`},
		{"unexpected metadata", "/demo-chat-home", `"agent_name":`, `"metadata":{"note":"sensitive"},"agent_name":`},
		{"extra workflow", "/demo-chat-home", `"generation_count":`, `"workflow_steps":[{"name":"sensitive"}],"generation_count":`},
		{"wrong model", "/demo-chat-home", "bedrock", "other"},
		{"other conversation", "/demo-home", "demo-chat-home", "demo-chat-away"},
		{"wrong role", ":evaluate", "diagnostic", "primary_verdict"},
		{"unsafe evaluation ID", ":evaluate", "teval_", "../sensitive/"},
		{"unknown status", ":evaluate", "queued", "paused"},
		{"failed poll", "/evaluations/teval_00000000000000000000000000000000", `"success"`, `"failed","error":"sensitive"`},
		{"changed evaluation ID", "/evaluations/teval_00000000000000000000000000000000", "teval_0", "teval_1"},
		{"unconfirmed finalization", ":finalize", "completed", "running"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := cardExchanges()
			for i, step := range steps {
				if strings.HasSuffix(step.request, tc.requestSuffix) && strings.Contains(step.response, tc.old) {
					steps[i].response = strings.Replace(step.response, tc.old, tc.altered, 1)
					err := exerciseCardTrials(t, steps[:i+1])
					if err == nil || !strings.Contains(err.Error(), "demo") || strings.Contains(err.Error(), "sensitive") {
						t.Fatalf("want a safe error identifying the run, got %v", err)
					}
					return
				}
			}
			t.Fatal("fixture did not exercise the failure")
		})
	}
}

// Cloud uniquely keys a run by tenant and experiment ID. The upsert winner
// alone gets created=true, even if both readers initially saw no record.
func TestDailyCardClaimAcrossClientsAndRestart(t *testing.T) {
	instant := time.Date(2027, 1, 1, 1, 30, 0, 0, time.FixedZone("local", 2*3600))
	id := dailyCardID(instant)
	if id != "grot-card-daily-2026-12-31" || dailyCardID(instant.UTC()) != id || dailyCardID(instant.Add(time.Hour)) != "grot-card-daily-2027-01-01" {
		t.Fatal("daily ID is not keyed by UTC date")
	}
	steps := cardExchanges()
	for i := range steps {
		steps[i].request = strings.ReplaceAll(steps[i].request, "demo", id)
		steps[i].response = strings.ReplaceAll(steps[i].response, "demo", id)
	}
	var mu sync.Mutex
	next, judges := 0, 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		request := r.Method + " " + r.URL.RequestURI()
		if request == steps[0].request {
			var body struct {
				ID string `json:"experiment_id"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.ID != id {
				t.Error("changed the daily run ID")
			}
			if next != 0 {
				existing := strings.Replace(steps[0].response, `"created":true,`, "", 1)
				if next == len(steps) {
					existing = strings.Replace(existing, "running", "completed", 1)
				}
				fmt.Fprint(w, existing)
				return
			}
		}
		if next >= len(steps) || steps[next].request != request {
			t.Errorf("unexpected or repeated request %s", request)
			w.WriteHeader(http.StatusConflict)
			return
		}
		if strings.HasSuffix(request, ":evaluate") {
			var body struct {
				ID string `json:"evaluator_id"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				t.Error("invalid evaluation request")
			}
			if body.ID == "judge" {
				judges++
			}
		}
		fmt.Fprint(w, steps[next].response)
		next++
	}))
	defer server.Close()
	attempt := func() error {
		admin := &adminClient{origin: server.URL, client: server.Client(), token: "admin"}
		ingest := &adminClient{origin: server.URL, client: server.Client(), token: "delivery", ingestTenant: "123"}
		s := &Service{guard: &Guard{admin: admin}}
		return s.runCardTrials(t.Context(), id, ingest, []cardCase{
			{"home", "Who scored home?", "home side"}, {"away", "Who scored away?", "away side"},
		}, []string{"brief", "shape", "wording", "judge"})
	}
	results := make(chan error, 2)
	go func() { results <- attempt() }()
	go func() { results <- attempt() }()
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, errCardRunExists) {
		t.Fatalf("expected exactly one owner, got %v and %v", first, second)
	}
	if err := attempt(); !errors.Is(err, errCardRunExists) {
		t.Fatalf("restart should not repeat a completed run: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if judges != 2 || next != len(steps) {
		t.Fatalf("got %d judge submissions and %d of %d steps", judges, next, len(steps))
	}
}
