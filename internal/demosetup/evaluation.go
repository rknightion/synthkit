// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"context"
	"errors"
	"net/http"
	"reflect"
)

const (
	evalRoot = pluginPath + "/resources/eval/"
	briefID  = "grot_desk_brief"
	briefKey = "fits_reader_card"
)

// EvaluationStatus reports only the verdict counts returned by Cloud. A
// missing or unreadable score page must not masquerade as zero results.
type EvaluationStatus struct {
	State   string `json:"state"`
	Sampled bool   `json:"sampled"`
	Passed  int    `json:"passed"`
	Failed  int    `json:"failed"`
}

func briefEvaluator() map[string]any {
	return map[string]any{
		"evaluator_id": briefID, "version": "1", "kind": "regex",
		"config":      map[string]any{"pattern": "(?s)^.{1,220}$", "reject": false},
		"output_keys": []any{map[string]any{"key": briefKey, "type": "bool", "pass_value": true}},
	}
}

func briefRule() map[string]any {
	return map[string]any{
		"rule_id": briefID, "enabled": true, "selector": "user_visible_turn",
		"match":       map[string]any{"agent_name": []any{"grot-orchestrator"}, "operation_name": []any{"chat"}},
		"sample_rate": float64(1), "execution_mode": "parallel", "evaluator_ids": []any{briefID},
	}
}

func (a *adminClient) evaluationList(ctx context.Context, kind string) ([]map[string]any, error) {
	var list struct {
		Items []map[string]any `json:"items"`
		Next  *string          `json:"next_cursor"`
	}
	if _, err := a.do(ctx, http.MethodGet, evalRoot+kind+"?limit=500", nil, &list); err != nil || list.Items == nil || list.Next == nil || *list.Next != "" {
		return nil, errors.New("incomplete Cloud evaluation inventory")
	}
	return list.Items, nil
}

func matchesEvaluation(item, want map[string]any, kind string) bool {
	for _, field := range []string{"tenant_id", "created_by", "updated_by", "created_at", "updated_at"} {
		delete(item, field)
	}
	if kind == "evaluators" && item["is_predefined"] == false {
		delete(item, "is_predefined")
	}
	return reflect.DeepEqual(item, want)
}

// Only accept a complete inventory. A missing named endpoint on an older
// plugin is not evidence that an ID is free. Rules use the latest evaluator.
func (a *adminClient) evaluationState(ctx context.Context, tenant string) string {
	found := map[string]bool{}
	for _, kind := range []string{"evaluators", "rules"} {
		items, err := a.evaluationList(ctx, kind)
		if err != nil {
			return "unavailable"
		}
		idKey, want := "rule_id", briefRule()
		if kind == "evaluators" {
			idKey, want = "evaluator_id", briefEvaluator()
		}
		for _, item := range items {
			id, _ := item[idKey].(string)
			if id == "" || item["tenant_id"] != tenant {
				return "unavailable"
			}
			if id != briefID {
				if kind == "rules" {
					refs, ok := item["evaluator_ids"].([]any)
					if !ok {
						return "unavailable"
					}
					for _, ref := range refs {
						name, ok := ref.(string)
						if !ok || name == "" {
							return "unavailable"
						}
						if name == briefID {
							return "conflict"
						}
					}
				}
				continue
			}
			if found[kind] {
				return "conflict"
			}
			if !matchesEvaluation(item, want, kind) {
				return "conflict"
			}
			found[kind] = true
		}
	}
	if found["evaluators"] && found["rules"] {
		return "ready"
	}
	if found["rules"] {
		return "conflict"
	}
	if found["evaluators"] {
		return "partial"
	}
	return "missing"
}

func (a *adminClient) evaluation(ctx context.Context, tenant string, apply bool) (EvaluationStatus, error) {
	out := EvaluationStatus{State: a.evaluationState(ctx, tenant)}
	if apply {
		// The two creates are not atomic. Never replace an existing definition
		// or retry an ambiguous write. A fresh check can show a partial pair.
		for _, step := range []struct {
			from, kind, to string
			body           map[string]any
		}{
			{"missing", "evaluators", "partial", briefEvaluator()},
			{"partial", "rules", "ready", briefRule()},
		} {
			if out.State != step.from {
				continue
			}
			if _, err := a.do(ctx, http.MethodPost, evalRoot+step.kind, step.body, nil); err != nil {
				return out, err
			}
			out.State = a.evaluationState(ctx, tenant)
			if out.State != step.to {
				return out, errors.New("could not verify the created evaluation resource")
			}
		}
		if out.State != "ready" {
			return out, errors.New("evaluation inventory unavailable or conflicting")
		}
	}
	if out.State == "ready" {
		a.readBriefScores(ctx, &out)
	}
	return out, nil
}

func (a *adminClient) readBriefScores(ctx context.Context, out *EvaluationStatus) {
	var page struct {
		Items []struct {
			Rule      string `json:"rule_id"`
			Evaluator string `json:"evaluator_id"`
			Version   string `json:"evaluator_version"`
			Key       string `json:"score_key"`
			Agent     string `json:"agent_name"`
			Passed    *bool  `json:"passed"`
		} `json:"items"`
	}
	const route = evalRoot + "rules/" + briefID + "/scores?limit=100&evaluator_id=" + briefID + "&agent_name=grot-orchestrator"
	if _, err := a.do(ctx, http.MethodGet, route, nil, &page); err != nil || page.Items == nil || len(page.Items) > 100 {
		return
	}
	passed := 0
	for _, s := range page.Items {
		if s.Rule != briefID || s.Evaluator != briefID || s.Version != "1" || s.Key != briefKey || s.Agent != "grot-orchestrator" || s.Passed == nil {
			return
		}
		if *s.Passed {
			passed++
		}
	}
	out.Passed, out.Failed, out.Sampled = passed, len(page.Items)-passed, true
}
