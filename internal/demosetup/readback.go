// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

const (
	spanQuery  = `count by(blueprint) (traces_spanmetrics_calls_total{service="grot-site-api",namespace="grot"})`
	graphQuery = `count by(blueprint) (traces_service_graph_request_total{client="grot-site-api",server="grot-orchestrator",client_service_namespace="grot",server_service_namespace="grot"})`
)

// The hosted stack supplies these well-known datasource UIDs. Report a
// missing proxy or a denied read separately from a successful empty query.
func (a *adminClient) metric(ctx context.Context, query string) string {
	var result struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
			} `json:"result"`
		} `json:"data"`
	}
	endpoint := "/api/datasources/proxy/uid/grafanacloud-prom/api/v1/query?query=" + url.QueryEscape(query)
	if _, err := a.do(ctx, http.MethodGet, endpoint, nil, &result); err != nil || result.Status != "success" || result.Data.Result == nil {
		return "Unavailable"
	}
	var local, other bool
	for _, v := range result.Data.Result {
		switch v.Metric["blueprint"] {
		case mappingName:
			local = true
		case "":
			other = true
		}
	}
	switch {
	case local && other:
		return "Both sources seen. Switch off local span metrics to avoid duplicates."
	case local:
		return "Local projection seen"
	case other:
		return "Stack projection seen"
	default:
		return "No recent match desk series"
	}
}

func (a *adminClient) frontend(ctx context.Context) string {
	params := url.Values{
		"query": {`{service_name="grot-site-web",kind="event"}`},
		"start": {fmt.Sprint(time.Now().Add(-15 * time.Minute).UnixNano())},
		"limit": {"1"},
	}
	var result struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Values [][]any `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if _, err := a.do(ctx, http.MethodGet, "/api/datasources/proxy/uid/grafanacloud-logs/loki/api/v1/query_range?"+params.Encode(), nil, &result); err != nil || result.Status != "success" || result.Data.Result == nil {
		return "Unavailable"
	}
	for _, v := range result.Data.Result {
		if len(v.Values) > 0 {
			return "Browser events seen in the last 15 minutes"
		}
	}
	return "No browser events in the last 15 minutes"
}

func (a *adminClient) generations(ctx context.Context) string {
	var result struct {
		Items []struct {
			Agent string `json:"agent_name"`
			Count int64  `json:"generation_count"`
		} `json:"items"`
	}
	if _, err := a.do(ctx, http.MethodGet, pluginPath+"/resources/query/agents?limit=100", nil, &result); err != nil || result.Items == nil {
		return "Unavailable"
	}
	for _, v := range result.Items {
		if v.Agent == "grot-orchestrator" && v.Count > 0 {
			return "Recorded orchestrator generations found"
		}
	}
	return "No orchestrator generations in the first 100 agents"
}
