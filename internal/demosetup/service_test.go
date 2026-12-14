// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/rknightion/synthkit/internal/config"
)

func TestCheckAndApplyScopedMapping(t *testing.T) {
	var writes atomic.Int32
	var stage atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			if r.URL.Path != promRules || r.Method != http.MethodPut || stage.Load() != 1 {
				t.Errorf("unexpected write %s %s", r.Method, r.URL.Path)
				w.WriteHeader(403)
				return
			}
			writes.Add(1)
			var rule map[string]any
			if json.NewDecoder(r.Body).Decode(&rule) != nil || !reflect.DeepEqual(rule, mappingDefinition()) {
				t.Error("wrong mapping")
			}
			return
		}
		switch r.URL.Path {
		case pluginPath + "/settings":
			origin := "https://otlp.example"
			if stage.Load() == -1 {
				origin = "https://other.example"
			}
			fmt.Fprintf(w, `{"enabled":true,"jsonData":{"tenantId":"123","agento11yApiURL":"https://ingest.example","otlpGatewayUrl":%q}}`, origin)
		case guardRulesPath:
			fmt.Fprint(w, guardInventory(""))
		case pluginPath + "/resources/eval/evaluators", pluginPath + "/resources/eval/rules", pluginPath + "/resources/eval/collections":
			fmt.Fprint(w, `{"items":[],"next_cursor":""}`)
		case pluginPath + "/resources/eval/review-queues":
			fmt.Fprint(w, `{"items":[]}`)
		case kgAPI + "stack/status":
			fmt.Fprint(w, `{"enabled":true,"graphInstanceCreated":true,"status":"complete"}`)
		case promRules:
			if writes.Load() == 0 {
				fmt.Fprint(w, `{"ruleNames":[]}`)
			} else {
				fmt.Fprint(w, `{"ruleNames":["grot-matchdesk"]}`)
			}
		case promRules + "/grot-matchdesk":
			switch {
			case stage.Load() == 2:
				fmt.Fprint(w, `{"name":"grot-matchdesk","groups":[],"active":false}`)
			case writes.Load() > 0:
				_ = json.NewEncoder(w).Encode(mappingDefinition())
			default:
				fmt.Fprint(w, `{"groups":[]}`)
			}
		case "/api/datasources/proxy/uid/grafanacloud-prom/api/v1/query":
			switch r.URL.Query().Get("query") {
			case spanQuery:
				fmt.Fprint(w, `{"status":"success","data":{"result":[{"metric":{}},{"metric":{"blueprint":"grot-matchdesk"}}]}}`)
			case graphQuery:
				fmt.Fprint(w, `{"status":"success","data":{"result":[{"metric":{}}]}}`)
			default:
				t.Error("unexpected PromQL")
			}
		case "/api/datasources/proxy/uid/grafanacloud-logs/loki/api/v1/query_range":
			fmt.Fprint(w, `{"status":"success","data":{"result":[{"values":[["123","private"]]}]}}`)
		case pluginPath + "/resources/query/agents":
			fmt.Fprint(w, `{"items":[{"agent_name":"grot-orchestrator","generation_count":5,"system_prompt_prefix":"private"}]}`)
		case "/api/frontend/settings":
			w.WriteHeader(403)
		default:
			t.Errorf("unexpected read %s", r.URL.Path)
		}
	}))
	defer server.Close()
	cfg := &config.Config{ControlToken: "control", DemoGrafanaToken: "private", DemoGrafanaURL: server.URL, OTLPEndpoint: "https://otlp.example/otlp", OTLPUser: "123", SigilTenantID: "123", SigilEndpoint: "https://ingest.example", SigilToken: "ingest-only", FaroCollector: "url", FaroAppKey: "private"}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.guard.admin.client.Transport = server.Client().Transport
	ctx := t.Context()
	result, err := s.Run(ctx, "check", "")
	raw, _ := json.Marshal(result)
	if !strings.Contains(string(raw), `"review":"missing"`) {
		t.Errorf("check should show an empty review inventory: %s", raw)
	}
	if !strings.Contains(string(raw), `"evaluation":{"state":"missing"`) {
		t.Errorf("check should show an empty evaluation inventory: %s", raw)
	}
	if err != nil || !result.Enabled || result.Generator.State != "unavailable" || !strings.HasPrefix(result.Frontend, "Browser events") || !strings.HasPrefix(result.Conversations, "Recorded") || !strings.HasPrefix(result.SpanMetrics, "Both") || result.ServiceGraph != "Stack projection seen" || result.Guard.State != "missing" || result.Mapping != "missing" || strings.Contains(string(raw), "private") || writes.Load() != 0 {
		t.Errorf("readiness: %+v %v", result, err)
	}
	stage.Store(-1)
	for _, action := range []string{"guard", "graph", "exercise", "generator", "evaluation", "feedback", "review"} {
		if _, err := s.Run(ctx, action, ""); err == nil {
			t.Errorf("%s allowed a different OTLP origin", action)
		}
	}
	stage.Store(1)
	for range 2 {
		v, err := s.Run(ctx, "graph", "")
		encoded, _ := json.Marshal(v)
		if err != nil || v.Mapping != "ready" || writes.Load() != 1 || !strings.Contains(string(encoded), `"review":"missing"`) {
			t.Fatalf("mapping failed: %+v %v writes=%d", v, err, writes.Load())
		}
	}
	stage.Store(2)
	if _, err := s.Run(ctx, "graph", ""); err == nil || writes.Load() != 1 {
		t.Fatal("overwrote conflicting mapping")
	}
	cfg.OTLPUser = "456"
	if _, err := New(cfg); err == nil {
		t.Error("multiple stack identities accepted")
	}
}

func TestServiceRunReview(t *testing.T) {
	const settings = `{"enabled":true,"jsonData":{"tenantId":"123","agento11yApiURL":"https://ingest.example","otlpGatewayUrl":"https://otlp.example"}}`
	const query = "/api/datasources/proxy/uid/grafanacloud-prom/api/v1/query?query="
	create, _ := reviewFixture()
	calls := []reviewCall{
		{pluginPath + "/settings", "", settings},
		{kgAPI + "stack/status", "", "{}"},
	}
	calls = append(calls, create...)
	calls = append(calls, []reviewCall{
		{pluginPath + "/settings", "", settings},
		{guardRulesPath + "?limit=500", "", guardInventory("")},
		{query + url.QueryEscape(spanQuery), "", "{}"},
		{query + url.QueryEscape(graphQuery), "", "{}"},
		{pluginPath + "/resources/query/agents?limit=100", "", "{}"},
		{"/api/frontend/settings", "", "{}"},
		{evaluationAPI + "evaluators?limit=500", "", evaluationList(create[7].reply)},
		{evaluationAPI + "rules?limit=500", "", evaluationList("")},
	}...)
	s := reviewService(t, calls)
	s.guard.endpoint = "https://ingest.example"
	s.otlp = "https://otlp.example"
	got, err := s.Run(t.Context(), "review", "")
	raw, _ := json.Marshal(got)
	if err != nil || !strings.Contains(string(raw), `"review":"ready"`) || got.Feedback.Available != 2 ||
		got.Feedback.Verified || strings.Contains(string(raw), turnOne) || strings.Contains(string(raw), "private") {
		t.Errorf("unexpected review result %s, %v", raw, err)
	}
}

func TestMappingDerivesBothEndsAndFrontend(t *testing.T) {
	for _, part := range []string{`"service", "$1", "client"`, `"dst_service", "$1", "server"`, `"asserts_source", "app_o11y_servicegraph", "service", "grot-site-web"`, `client_k8s_cluster_name="grot-sports"`, `server_k8s_cluster_name="grot-sports"`, `client_service_namespace="grot"`, `server_service_namespace="grot"`} {
		if !strings.Contains(callsExpr, part) {
			t.Errorf("missing mapping component %q", part)
		}
	}
}
