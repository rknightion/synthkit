// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

const (
	generatorTestPath = "/apis/metricsgenerator.ext.grafana.com/v1/namespaces/demo/tempometricsgeneratorconfigs/global"
	generatorTestDoc  = `{"apiVersion":"metricsgenerator.ext.grafana.com/v1","kind":"TempoMetricsGeneratorConfig","metadata":{"name":"global","namespace":"demo","resourceVersion":"7"},"spec":%s}`
)

func testGenerator(t *testing.T, namespace string, resource http.HandlerFunc) *adminClient {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer unit-test" {
			t.Error("missing Grafana credentials")
		}
		if r.URL.RequestURI() == "/api/frontend/settings" && r.Method == http.MethodGet {
			fmt.Fprintf(w, `{"namespace":%q,"featureToggles":{}}`, namespace)
			return
		}
		resource(w, r)
	}))
	t.Cleanup(srv.Close)
	a, err := newAdmin(srv.URL, "unit-test")
	if err != nil {
		t.Fatal(err)
	}
	a.client.Transport = srv.Client().Transport
	return a
}

func TestGeneratorPreview(t *testing.T) {
	for _, tc := range []struct {
		spec   string
		add    []string
		enable bool
	}{
		{`{"processors":["span-metrics","service-graphs"]}`, nil, false},
		{`{"processors":["span-metrics","service-graphs-request"]}`, nil, false},
		{`{"processors":["span-metrics","service-graphs-request"],"disable_collection":true}`, nil, true},
		{`{"processors":["service-graphs","span-metrics-count"]}`, []string{"span-metrics-latency"}, false},
		{`{"processors":["span-metrics-latency","span-metrics-count","service-graphs-latency"]}`, []string{"service-graphs-request"}, false},
		{`{"processors":["host-info"],"disable_collection":true}`, []string{"span-metrics", "service-graphs-request"}, true},
		{`{}`, []string{"span-metrics", "service-graphs-request"}, false},
	} {
		t.Run(tc.spec, func(t *testing.T) {
			a := testGenerator(t, "demo", func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != generatorTestPath {
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
				}
				fmt.Fprintf(w, generatorTestDoc, tc.spec)
			})
			got, err := a.CheckGenerator(t.Context())
			wantState := "ready"
			if len(tc.add) > 0 || tc.enable {
				wantState = "missing"
			}
			if err != nil || got.State != wantState || !slices.Equal(got.Add, tc.add) || got.EnableCollection != tc.enable {
				t.Fatalf("preview %+v, err %v", got, err)
			}
		})
	}
}

func TestGeneratorPreviewFailsClosed(t *testing.T) {
	valid := fmt.Sprintf(generatorTestDoc, `{"processors":["span-metrics"]}`)
	for _, body := range []string{
		"", "{}", strings.Replace(valid, "demo", "another", 1), strings.Replace(valid, "global", "other", 1),
		strings.Replace(valid, `"7"`, `""`, 1), strings.Replace(valid, "span-metrics", "private", 1),
		fmt.Sprintf(generatorTestDoc, `{"processors":null}`), fmt.Sprintf(generatorTestDoc, `{"disable_collection":null}`),
		fmt.Sprintf(generatorTestDoc, `{"processors":["span-metrics","span-metrics"]}`),
	} {
		a := testGenerator(t, "demo", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.RequestURI() != generatorTestPath {
				t.Error("unsupported write or legacy fallback")
			}
			if body == "" {
				http.Error(w, "private", http.StatusNotFound)
				return
			}
			fmt.Fprint(w, body)
		})
		got, err := a.CheckGenerator(t.Context())
		if err == nil || strings.Contains(err.Error(), "private") || got.State != "unavailable" || got.Revision != "" {
			t.Fatalf("unsafe report %+v, err %v", got, err)
		}
	}
	a := testGenerator(t, "../other", func(http.ResponseWriter, *http.Request) { t.Error("used untrusted namespace") })
	if _, err := a.CheckGenerator(t.Context()); err == nil {
		t.Fatal("accepted unsafe namespace")
	}
}
