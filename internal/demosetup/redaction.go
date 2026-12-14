// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"context"
	"errors"

	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sigil"
)

const (
	redactionRuleID = "grot_redaction_demo"
	redactionAgent  = "grot-redaction-demo"
)

// RedactionStatus never exposes a proposal or the transformed output.
type RedactionStatus struct {
	State     string `json:"state"`
	RuleID    string `json:"rule_id"`
	AgentName string `json:"agent_name"`
}

func redactionRule() map[string]any {
	return map[string]any{
		"rule_id": redactionRuleID, "enabled": true, "phase": "postflight",
		"priority": float64(0), "selector": "all",
		"match":         map[string]any{"agent_name": redactionAgent},
		"evaluator_ids": []any{}, "action_on_fail": "warn", "short_circuit": false,
		"redact": map[string]any{"patterns": []any{
			map[string]any{"id": "ticket", "regex": "GROT-TICKET-[0-9]{6}"},
		}},
	}
}

func redactionStatus(s GuardStatus, err error) (RedactionStatus, error) {
	return RedactionStatus{State: s.State, RuleID: s.RuleID, AgentName: s.AgentName}, err
}

// CheckRedaction verifies the dedicated rule and excludes overlapping postflight rules.
func (g *Guard) CheckRedaction(ctx context.Context) (RedactionStatus, error) {
	return redactionStatus(g.checkRule(ctx, redactionAgent, redactionRule()))
}

// ApplyRedaction creates a missing rule and checks its stored definition.
func (g *Guard) ApplyRedaction(ctx context.Context) (RedactionStatus, error) {
	return redactionStatus(g.applyRule(ctx, redactionAgent, redactionRule()))
}

// ExerciseRedaction checks that Cloud redacts only the fictional ticket number.
// The tool is never run and the proposal is never forwarded to a model.
func (g *Guard) ExerciseRedaction(ctx context.Context) (RedactionStatus, error) {
	status, err := g.CheckRedaction(ctx)
	if err != nil {
		return status, err
	}
	if status.State != "ready" {
		return status, errors.New("demo redaction guard is not ready")
	}
	stage := sigil.GenerationStage{
		AgentName: redactionAgent, AgentVersion: "1.0.0", ConversationID: ledger.NewEventGUID(),
		Provider: "anthropic", Model: "claude-sonnet-4-6",
	}
	call := sigil.ToolCall{
		ID: ledger.NewEventGUID(), Name: "lookup_match_ticket",
		InputJSON: []byte(`{"fixture":"driftglass","ticket":"GROT-TICKET-593102"}`),
	}
	want := map[string]string{"fixture": "driftglass", "ticket": "[REDACTED]"}
	if err := g.hooks.ProbeToolRedaction(ctx, stage, call, redactionRuleID, want); err != nil {
		return status, err
	}
	status.State = "verified"
	return status, nil
}
