// SPDX-License-Identifier: AGPL-3.0-only

// Package acme_ai_platform_eval holds the customer dashboards for the acme_ai_platform_eval blueprint —
// the gateway-NATIVE reality of the same AI-assistant estate as acme-ai-platform, but with the AI Evaluation
// AI gateway exposed so the LLM call is observed as a CONNECTED trace (a real Path-B gateway SERVER
// span, service.name=portkey) plus a native gateway scrape (request_count/portkey_request_*/llm_*/
// node_*) and the LangSmith platform-health scrape. Registered in cmd/synthkit-dash/catalog.go
// under the blueprint key "acme-ai-platform-eval".
//
// Scope discipline (load-bearing — wrong scope = empty panel), via the shared acme seam:
//   - APP families (http_server_*, gen_ai_client_*, RUM web-vitals) → acme.AppSel (blueprint pinned
//     to $scenario = "acme_ai_platform_eval").
//   - SUBSTRATE families (native gateway request_count/portkey_request_*/llm_*/node_*, aws_bedrock_*,
//     langsmith platform exporters, kube_*/container_*, otelcol_*) → acme.IntSel (env-scoped, NO
//     blueprint label); the predecessor's {scenario=} filter is DROPPED.
//   - langsmith_eval_* → acme.LangsmithSel(false, …): acme_ai_platform_eval uses the "-gw" projects.
//   - Metrics-generator families (traces_spanmetrics_*, traces_service_graph_*) carry NO blueprint
//     label → hand-written selectors.
package acme_ai_platform_eval

import (
	"github.com/rknightion/synthkit/dashboard"
	"github.com/rknightion/synthkit/dashboards/examples/internal/portkey"
)

const blueprintName = "acme-ai-platform-eval"

// Templates returns acme_ai_platform_eval's dashboard templates. The 6 structural clones of the
// acme_ai_platform per-construct dashboards (bedrock/agentcore/langsmith-evals/langgraph/apm-rum/sigil)
// are intentionally NOT re-authored here — they differ from acme_ai_platform only by the scenario
// selector. acme_ai_platform_eval ships the 7 NET-NEW dashboards whose content genuinely differs
// under the gateway-native unlock.
func Templates() []dashboard.Template {
	return []dashboard.Template{
		ObservabilityHub,
		Exec,
		PortkeyGateway,
		LangSmithPlatform,
		PipelineHealth,
		RequestCorrelation,
		ConnectedGateway,
	}
}

// Rules returns the Portkey recording rule group for acme-ai-platform-eval.
func Rules(m *dashboard.Manifest) []dashboard.RuleGroup {
	return []dashboard.RuleGroup{{
		Name:      blueprintName + "-portkey-derived",
		FolderUID: blueprintName,
		Recordings: portkey.Recordings(m.Environments,
			blueprintName+"-llm-retries-total", blueprintName+"-llm-fallbacks-total"),
	}}
}
