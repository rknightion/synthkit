// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
)

const (
	kgAPI       = "/api/plugins/grafana-asserts-app/resources/asserts/api-server/v1/"
	promRules   = kgAPI + "config/prom-rules"
	mappingName = "grot-matchdesk"

	// Both endpoints belong to this demo's production cluster. Cloud can
	// label the environment unknown, and a local projection can use the
	// server as service. Derive both ends from the prefixed identities.
	callsExpr = `label_replace(sum by (asserts_env, dst_asserts_env, namespace, service, dst_namespace, dst_service) (
  label_replace(label_replace(label_replace(label_replace(label_replace(label_replace(
    rate(traces_service_graph_request_total{client_k8s_cluster_name="grot-sports",server_k8s_cluster_name="grot-sports",client_service_namespace="grot",server_service_namespace="grot",client=~"grot-.+",server=~"grot-.+",connection_type=""}[5m]),
    "service", "$1", "client", "(.+)"),
    "namespace", "$1", "client_service_namespace", "(.+)"),
    "dst_service", "$1", "server", "(.+)"),
    "dst_namespace", "$1", "server_service_namespace", "(.+)"),
    "asserts_env", "production", "client", ".+"),
    "dst_asserts_env", "production", "server", ".+")
), "asserts_source", "app_o11y_servicegraph", "service", "grot-site-web")`
)

func mappingDefinition() map[string]any {
	return map[string]any{"name": mappingName, "groups": []any{
		map[string]any{"name": "grot-matchdesk-calls", "interval": "1m", "rules": []any{
			map[string]any{"record": "asserts:relation:calls", "expr": callsExpr},
		}},
	}}
}

func (a *adminClient) graphStatus(ctx context.Context) string {
	var status struct {
		Enabled bool   `json:"enabled"`
		Graph   bool   `json:"graphInstanceCreated"`
		Status  string `json:"status"`
	}
	if _, err := a.do(ctx, http.MethodGet, kgAPI+"stack/status", nil, &status); err != nil {
		return "Unavailable"
	}
	if !status.Enabled || !status.Graph || status.Status != "complete" {
		return "Onboarding incomplete"
	}
	return "Enabled"
}

// Read both the list and the named definition. This API returns 200 and
// {"groups":[]} for an absent name. A disabled or customised rule belongs
// to the operator, even if its name is the same.
func (a *adminClient) mapping(ctx context.Context) string {
	var index struct {
		Names []string `json:"ruleNames"`
	}
	if _, err := a.do(ctx, http.MethodGet, promRules, nil, &index); err != nil || index.Names == nil {
		return "unavailable"
	}
	var current map[string]any
	if _, err := a.do(ctx, http.MethodGet, promRules+"/"+mappingName, nil, &current); err != nil {
		return "unavailable"
	}
	if !slices.Contains(index.Names, mappingName) && reflect.DeepEqual(current, map[string]any{"groups": []any{}}) {
		return "missing"
	}
	if slices.Contains(index.Names, mappingName) && reflect.DeepEqual(current, mappingDefinition()) {
		return "ready"
	}
	return "conflict"
}

func (a *adminClient) applyMapping(ctx context.Context) error {
	switch a.mapping(ctx) {
	case "ready":
		return nil
	case "missing":
		if _, err := a.do(ctx, http.MethodPut, promRules, mappingDefinition(), nil); err != nil {
			return err
		}
		if a.mapping(ctx) == "ready" {
			return nil
		}
		return errors.New("could not verify the Grot mapping")
	default:
		return errors.New("existing Grot mapping unavailable or conflicting")
	}
}
