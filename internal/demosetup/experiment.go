// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"time"
)

const cardRuns = "/api/v1/experiment-runs"

var errCardRunExists = errors.New("experiment already exists")

type cardTrialRef struct {
	Run          string `json:"experiment_id"`
	Trial        string `json:"trial_id"`
	Case         string `json:"test_case_id"`
	Conversation string `json:"conversation_id"`
}

// Only GETs repeat. Leave an uncertain run open for inspection instead of
// replaying a mutation or manufacturing a terminal outcome.
func (s *Service) runCardTrials(ctx context.Context, runID string, ingest *adminClient, cases []cardCase, evaluatorIDs []string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	create := map[string]any{
		"experiment_id": runID, "name": "Grot reader card QA", "tags": []string{"grot", "matchdesk"},
		"planned_trial_count": len(cases), "online_evaluations_enabled": false,
	}
	if err := ingest.cardRun(ctx, cardRuns+":upsert", create, runID, "running", len(cases)); err != nil {
		return fmt.Errorf("start reader card run %s: %w", runID, err)
	}
	for _, c := range cases {
		ref := cardTrialRef{Run: runID, Trial: runID + "-" + c.ID, Case: c.ID}
		if err := s.runCardTrial(ctx, ingest, ref, c, evaluatorIDs); err != nil {
			return fmt.Errorf("reader card trial %s: %w", ref.Trial, err)
		}
	}
	if err := ingest.cardRun(ctx, cardRuns+"/"+runID+":finalize", map[string]string{"status": "completed"}, runID, "completed", len(cases)); err != nil {
		return fmt.Errorf("finalize reader card run %s: %w", runID, err)
	}
	return nil
}

func (a *adminClient) cardRun(ctx context.Context, path string, body any, id, status string, planned int) error {
	var result struct {
		Created bool `json:"created"`
		Run     struct {
			ID      string `json:"experiment_id"`
			Tenant  string `json:"tenant_id"`
			Planned int    `json:"planned_trial_count"`
			Status  string `json:"status"`
			Online  *bool  `json:"online_evaluations_enabled"`
		} `json:"run"`
	}
	if _, err := a.do(ctx, http.MethodPost, path, body, &result); err != nil {
		return err
	}
	run := result.Run
	if run.ID != id || run.Tenant != a.ingestTenant || run.Planned != planned || run.Online == nil || *run.Online {
		return errors.New("unconfirmed experiment identity or settings")
	}
	// Only the creator may submit trials. Cloud omits created for both
	// existing runs and the loser of a concurrent create. Never resume one.
	if status == "running" && !result.Created {
		switch run.Status {
		case "running", "completed", "failed", "canceled":
			return errCardRunExists
		}
	}
	if run.Status != status {
		return errors.New("unconfirmed experiment status")
	}
	return nil
}

func (s *Service) runCardTrial(ctx context.Context, ingest *adminClient, ref cardTrialRef, c cardCase, evaluatorIDs []string) error {
	trials := cardRuns + "/" + ref.Run + "/trials"
	path := trials + "/" + ref.Trial
	write := func(method, endpoint string, body any, status string) error {
		var result struct {
			cardTrialRef
			Status  string `json:"status"`
			Attempt int    `json:"attempt"`
		}
		if _, err := ingest.do(ctx, method, endpoint, body, &result); err != nil {
			return err
		}
		if result.cardTrialRef != ref || result.Status != status || result.Attempt != 1 {
			return errors.New("trial response did not confirm the requested state")
		}
		return nil
	}
	create := map[string]any{"trial_id": ref.Trial, "test_case_id": c.ID, "attempt": 1, "status": "running"}
	if err := write(http.MethodPost, trials, create, "running"); err != nil {
		return fmt.Errorf("create: %w", err)
	}
	ref.Conversation = ref.Run + "-chat-" + c.ID
	if err := s.exportCard(ctx, ingest, ref, c); err != nil {
		return err
	}
	link := map[string]string{"conversation_id": ref.Conversation}
	if err := write(http.MethodPatch, path, link, "running"); err != nil {
		return fmt.Errorf("attach conversation: %w", err)
	}
	for i, id := range evaluatorIDs {
		role := "diagnostic"
		if i == len(evaluatorIDs)-1 {
			role = "primary_verdict"
		}
		if err := ingest.evaluateCard(ctx, path, ref, id, role); err != nil {
			return fmt.Errorf("evaluate with %s: %w", id, err)
		}
	}
	link["status"] = "completed"
	if err := write(http.MethodPatch, path, link, "completed"); err != nil {
		return fmt.Errorf("complete: %w", err)
	}
	return nil
}

func (s *Service) exportCard(ctx context.Context, ingest *adminClient, ref cardTrialRef, c cardCase) error {
	message := func(role, text string) []any {
		return []any{map[string]any{"role": role, "parts": []any{map[string]any{"text": text}}}}
	}
	id := ref.Run + "-gen-" + c.ID
	now := time.Now().UTC()
	g := map[string]any{
		"id": id, "conversation_id": ref.Conversation, "agent_name": "grot-card-preview", "agent_version": "1.0.0",
		"operation_name": "generateText", "mode": "GENERATION_MODE_SYNC", "stop_reason": "stop",
		"model": map[string]any{"name": "claude-sonnet-4-6", "provider": "bedrock"}, "response_model": "claude-sonnet-4-6",
		"input": message("MESSAGE_ROLE_USER", c.Question), "output": message("MESSAGE_ROLE_ASSISTANT", c.Answer),
		"started_at": now.Add(-1200 * time.Millisecond), "completed_at": now,
		"tags": map[string]any{"experiment_id": ref.Run, "task_id": c.ID},
	}
	var ack struct {
		Results []struct {
			ID       string `json:"generation_id"`
			Accepted bool   `json:"accepted"`
			Error    string `json:"error"`
		} `json:"results"`
	}
	body := map[string]any{"generations": []any{g}}
	if _, err := ingest.do(ctx, http.MethodPost, "/api/v1/generations:export", body, &ack); err != nil {
		return fmt.Errorf("export generation: %w", err)
	}
	if len(ack.Results) != 1 || !ack.Results[0].Accepted || ack.Results[0].ID != id || ack.Results[0].Error != "" {
		return errors.New("generation was not accepted")
	}

	// The judge reads the stored conversation. Refuse extra messages, parts
	// or generations, including a conversation with the expected ID but other content.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	path := pluginPath + "/resources/query/conversations/" + ref.Conversation
	for {
		var result struct {
			ID          string           `json:"conversation_id"`
			Count       int              `json:"generation_count"`
			Generations []map[string]any `json:"generations"`
			Steps       []any            `json:"workflow_steps"`
			Annotations []any            `json:"annotations"`
		}
		code, err := s.guard.admin.do(ctx, http.MethodGet, path, nil, &result)
		if code == http.StatusNotFound {
			select {
			case <-ctx.Done():
				return errors.New("conversation did not become visible in time")
			case <-time.After(time.Second):
				continue
			}
		}
		if err != nil {
			return fmt.Errorf("read conversation: %w", err)
		}
		if result.ID != ref.Conversation || result.Count != 1 || len(result.Generations) != 1 {
			return errors.New("unexpected conversation or generation count")
		}
		if len(result.Steps) != 0 || len(result.Annotations) != 0 {
			return errors.New("unexpected content in the conversation")
		}
		got := result.Generations[0]
		if got["generation_id"] != id {
			return errors.New("unexpected stored generation ID")
		}
		for _, field := range []string{
			"conversation_id", "agent_name", "agent_version", "operation_name", "model", "response_model", "tags",
			"input", "output", "system_prompt", "tools", "raw_artifacts", "metadata", "call_error", "error",
		} {
			if !reflect.DeepEqual(got[field], g[field]) {
				return fmt.Errorf("stored %s differs from the fictional card", field)
			}
		}
		return nil
	}
}

// Both SDK fixture IDs and Cloud work item IDs are single safe path segments.
var cardEvaluationID = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func (a *adminClient) evaluateCard(ctx context.Context, path string, ref cardTrialRef, id, role string) error {
	var body any = map[string]string{"evaluator_id": id, "evaluator_version": "1", "report_role": role}
	method, endpoint, evaluationID := http.MethodPost, path+":evaluate", ""
	for delay := 500 * time.Millisecond; ; delay = min(2*delay, 5*time.Second) {
		var result struct {
			cardTrialRef
			ID        string `json:"evaluation_id"`
			Evaluator string `json:"evaluator_id"`
			Version   string `json:"evaluator_version"`
			Role      string `json:"report_role"`
			Status    string `json:"status"`
		}
		if _, err := a.do(ctx, method, endpoint, body, &result); err != nil {
			return err
		}
		if result.cardTrialRef != ref || result.Evaluator != id || result.Version != "1" || result.Role != role ||
			!cardEvaluationID.MatchString(result.ID) || (evaluationID != "" && evaluationID != result.ID) {
			return errors.New("unexpected evaluation identity")
		}
		switch result.Status {
		case "success":
			return nil
		case "claimed", "queued":
			evaluationID = result.ID
			method, endpoint, body = http.MethodGet, path+"/evaluations/"+evaluationID, nil
		default:
			return errors.New("evaluation failed or returned an unknown status")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}
