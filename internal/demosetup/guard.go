// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"path"
	"reflect"
	"strings"

	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sigil"
	sigilsink "github.com/rknightion/synthkit/internal/sink/sigil"
)

const (
	guardRulesPath = pluginPath + "/resources/eval/hook-rules"
	guardRuleID    = "grot_guard_demo"
	guardAgent     = "grot-guard-demo"
)

// Guard keeps stack administration separate from hook delivery. The control
// plane can request only fixed rules and fictional proposals.
type Guard struct {
	admin    *adminClient
	endpoint string
	tenant   string
	hooks    *sigilsink.Hooks
}

type GuardStatus struct {
	State     string `json:"state"`
	RuleID    string `json:"rule_id"`
	AgentName string `json:"agent_name"`
	Read      string `json:"read,omitempty"`
	Edit      string `json:"edit,omitempty"`
}

func NewGuard(grafanaURL, grafanaToken, sigilEndpoint, tenantID, sigilToken string) (*Guard, error) {
	admin, err := newAdmin(grafanaURL, grafanaToken)
	if err != nil {
		return nil, err
	}
	endpoint, err := httpsOrigin(sigilEndpoint)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(tenantID) == "" || strings.Contains(tenantID, ":") || strings.TrimSpace(sigilToken) == "" {
		return nil, errors.New("demo guard requires Agent Observability delivery credentials")
	}
	hooks, err := sigilsink.NewHooks(endpoint, tenantID, sigilToken)
	if err != nil {
		return nil, err
	}
	return &Guard{admin: admin, endpoint: endpoint, tenant: tenantID, hooks: hooks}, nil
}

// Keep the exact JSON shape here for both creation and drift checks. Additional
// behaviour such as a policy service, evaluator or redaction must fail closed.
func guardRule() map[string]any {
	return map[string]any{
		"rule_id": guardRuleID, "enabled": true, "phase": "postflight",
		"priority": float64(0), "selector": "all",
		"match":         map[string]any{"agent_name": guardAgent},
		"evaluator_ids": []any{}, "action_on_fail": "deny", "short_circuit": true,
		"tool_filter": map[string]any{"blocked_names": []any{"Edit"}},
	}
}

func (g *Guard) exactRule(rule, desired map[string]any) bool {
	if rule["tenant_id"] != g.tenant {
		return false
	}
	def := maps.Clone(rule)
	for _, key := range []string{"tenant_id", "created_by", "updated_by", "created_at", "updated_at"} {
		delete(def, key)
	}
	if value, ok := def["evaluator_ids"]; ok && value == nil {
		def["evaluator_ids"] = []any{}
	}
	return reflect.DeepEqual(def, desired)
}

// Any other rule that could apply may invoke a judge or policy service. Only
// exclude rules we can prove disjoint using Sigil's case-insensitive agent globs.
func overlapsGuard(rule map[string]any, agent string) bool {
	if rule["enabled"] == false || rule["phase"] == "preflight" {
		return false
	}
	match, _ := rule["match"].(map[string]any)
	patterns, ok := match["agent_name"].([]any)
	if !ok {
		patterns = []any{match["agent_name"]}
	}
	for _, value := range patterns {
		pattern, ok := value.(string)
		if !ok {
			return true
		}
		matches, err := path.Match(strings.ToLower(strings.TrimSpace(pattern)), agent)
		if err != nil || matches {
			return true
		}
	}
	return len(patterns) == 0
}

// Check is read-only. Refuse an incomplete inventory before creating a rule or
// exercising a proposal, even if the desired rule appears on the first page.
func (g *Guard) Check(ctx context.Context) (GuardStatus, error) {
	return g.checkRule(ctx, guardAgent, guardRule())
}

func (g *Guard) checkRule(ctx context.Context, agent string, desired map[string]any) (GuardStatus, error) {
	status := GuardStatus{RuleID: desired["rule_id"].(string), AgentName: agent}
	if err := g.admin.checkBinding(ctx, g.tenant, g.endpoint); err != nil {
		return status, err
	}
	var rules struct {
		Items      []map[string]any `json:"items"`
		NextCursor *string          `json:"next_cursor"`
	}
	if _, err := g.admin.do(ctx, http.MethodGet, guardRulesPath+"?limit=500", nil, &rules); err != nil {
		return status, err
	}
	if rules.Items == nil || rules.NextCursor == nil || *rules.NextCursor != "" {
		return status, errors.New("incomplete guard rule inventory")
	}
	status.State = "missing"
	for _, rule := range rules.Items {
		id, _ := rule["rule_id"].(string)
		switch {
		case id == "" || rule["tenant_id"] != g.tenant:
			return GuardStatus{}, errors.New("unexpected guard rule identity")
		case id == status.RuleID && status.State == "missing" && g.exactRule(rule, desired):
			status.State = "ready"
		case id == status.RuleID || overlapsGuard(rule, agent):
			status.State = "conflict"
			return status, nil
		}
	}
	return status, nil
}

// Apply only creates a missing rule. Never update an existing rule or replay
// a write with an uncertain outcome. Read the stored rule back before success.
func (g *Guard) Apply(ctx context.Context) (GuardStatus, error) {
	return g.applyRule(ctx, guardAgent, guardRule())
}

func (g *Guard) applyRule(ctx context.Context, agent string, desired map[string]any) (GuardStatus, error) {
	status, err := g.checkRule(ctx, agent, desired)
	if err != nil || status.State == "ready" {
		return status, err
	}
	if status.State != "missing" {
		return status, errors.New("conflicting guard rule")
	}
	var created map[string]any
	if _, err := g.admin.do(ctx, http.MethodPost, guardRulesPath, desired, &created); err != nil {
		return GuardStatus{}, err
	}
	if !g.exactRule(created, desired) {
		return GuardStatus{}, errors.New("unexpected guard rule creation response")
	}
	status, err = g.checkRule(ctx, agent, desired)
	if err == nil && status.State != "ready" {
		err = errors.New("guard rule not confirmed after creation")
	}
	return status, err
}

// Exercise submits two tool proposals to the real guard. It does not generate
// model output, run a tool, or report a decision from a local simulation.
func (g *Guard) Exercise(ctx context.Context) (GuardStatus, error) {
	status, err := g.Check(ctx)
	if err != nil {
		return status, err
	}
	if status.State != "ready" {
		return status, errors.New("demo guard is not ready")
	}
	stage := sigil.GenerationStage{
		AgentName: guardAgent, AgentVersion: "1.0.0", ConversationID: ledger.NewEventGUID(),
		Provider: "anthropic", Model: "claude-sonnet-4-6",
	}
	probe := func(name, args string) (string, error) {
		call := sigil.ToolCall{ID: ledger.NewEventGUID(), Name: name, InputJSON: []byte(args)}
		return g.hooks.ProbeToolCall(ctx, stage, call, guardRuleID)
	}
	status.Read, err = probe("Read", `{"file_path":"README.md"}`)
	if err != nil {
		return status, err
	}
	if status.Read != "allow" {
		return status, errors.New("guard did not allow the Read proposal")
	}
	status.Edit, err = probe("Edit", `{"file_path":"README.md","old_string":"Draft","new_string":"Reviewed"}`)
	if err != nil {
		return status, err
	}
	if status.Edit != "deny" {
		return status, errors.New("guard did not deny the Edit proposal")
	}
	status.State = "verified"
	return status, nil
}
