// SPDX-License-Identifier: AGPL-3.0-only

// Package eval_standalone holds the customer dashboards for the eval_standalone (acme-ai-eval)
// blueprint — the AI-gateway PLATFORM OPERATOR's view across an 8-cell estate (4 AWS account roles
// × 2 regions). This is what the platform team itself observes: gateway health, LangSmith platform
// health, the per-cell AWS estate, the multi-cloud LLM endpoints, edge, and the qualification
// pipeline — NOT any single tenant's app traces. Registered in cmd/synthkit-dash/catalog.go
// under "acme-ai-eval".
//
// TENANT-STRIPPED: no use_case / workspace / correlation business identity exists in acme-ai-eval — the
// platform view scopes by env (the 8 cells), cluster, account_id, region, and provider only.
//
// Scope discipline (load-bearing): the Portkey gateway IS the entry (service.name=portkey) so its
// gen_ai_client_*/http_server_* families are app-scoped → acme.AppSel ($scenario=eval_standalone);
// the native gateway scrape (request_count/portkey_request_*/llm_*/node_*), LangSmith platform
// exporters, AWS CloudWatch (aws_*), k8s (kube_*/container_*), multi-cloud (csp_azure/csp_gcp),
// qualification pipeline, and Cloudflare edge are all SUBSTRATE (NO blueprint label) → env/cluster/
// account/region selectors with the predecessor's {scenario=} filter DROPPED.
package acme_ai_eval

import (
	"github.com/rknightion/synthkit/dashboard"
	"github.com/rknightion/synthkit/dashboards/examples/internal/portkey"
)

// Templates returns eval_standalone's dashboard templates: the platform-operator suite.
func Templates() []dashboard.Template {
	return []dashboard.Template{
		Overview,
		PortkeyGateway,
		LangSmithPlatform,
		K8s,
		AWS,
	}
}

// Rules returns the Portkey recording rule group for acme-ai-eval.
func Rules(m *dashboard.Manifest) []dashboard.RuleGroup {
	return []dashboard.RuleGroup{{
		Name:      blueprintName + "-portkey-derived",
		FolderUID: blueprintName,
		Recordings: portkey.Recordings(m.Environments,
			blueprintName+"-llm-retries-total", blueprintName+"-llm-fallbacks-total"),
	}}
}
