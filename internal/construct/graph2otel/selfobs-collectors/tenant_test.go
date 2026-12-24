// SPDX-License-Identifier: AGPL-3.0-only

package selfobscollectors

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"
)

func TestTeamsTenantPickerFromOTLP(t *testing.T) {
	query, err := os.ReadFile("testdata/teams-tenant-query.txt")
	if err != nil {
		t.Fatal(err)
	}
	// This is the pinned Grafana label-values query, not a PromQL engine.
	// Parse its metric, regex selector and returned label independently of
	// the emitter; rejecting a changed query shape is intentional.
	parts := regexp.MustCompile("^label_values\\(([a-z0-9_]+)\\{([a-z0-9_]+)=~`([^`]+)`\\}, ([a-z_]+)\\)$").FindStringSubmatch(strings.TrimSpace(string(query)))
	if parts == nil {
		t.Fatalf("unsupported tenant variable query: %s", query)
	}
	collectorFilter := regexp.MustCompile("^(?:" + parts[3] + ")$")

	const tenant = "00000000-0000-4000-8000-000000000001"
	const other = "00000000-0000-4000-8000-000000000002"
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	project := func(id string, spec collectorSpec) otlp.MetricResource {
		return otlp.MetricResource{
			Attrs:   map[string]any{"service.name": "graph2otel"},
			Scope:   otlp.Scope{Name: "github.com/rknightion/graph2otel"},
			Metrics: newProjection(id, now, []collectorSpec{spec}).metrics(now, nil),
		}
	}
	teams := collectorSpec{name: "teams.call_records", transport: "graph", interval: 5 * time.Minute}
	negativeControl := collectorSpec{name: "entra.users", transport: "graph", interval: time.Hour}
	resources := []otlp.MetricResource{project(tenant, teams), project(other, negativeControl), project("", teams)}
	wire := make(chan *collector.ExportMetricsServiceRequest, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/metrics" || r.Header.Get("Content-Encoding") != "gzip" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		body, err := gzip.NewReader(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer body.Close()
		buf, err := io.ReadAll(body)
		var req collector.ExportMetricsServiceRequest
		if err != nil || proto.Unmarshal(buf, &req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		wire <- &req
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := otlp.NewMetrics(server.URL, "", "", false).Write(ctx, resources); err != nil {
		t.Fatal(err)
	}

	attr := func(attrs []*commonpb.KeyValue, key string) string {
		for _, a := range attrs {
			if strings.ReplaceAll(a.Key, ".", "_") == key {
				return a.GetValue().GetStringValue()
			}
		}
		return ""
	}
	tenants := make(map[string]bool)
	for _, rm := range (<-wire).ResourceMetrics {
		if attrs := rm.Resource.Attributes; len(attrs) != 1 || attrs[0].Key != "service.name" || attrs[0].GetValue().GetStringValue() != "graph2otel" {
			t.Fatalf("wrong resource identity: %v", attrs)
		}
		for _, sm := range rm.ScopeMetrics {
			if sm.GetScope().GetName() != "github.com/rknightion/graph2otel" {
				t.Fatalf("wrong scope: %v", sm.Scope)
			}
			for _, m := range sm.Metrics {
				name := strings.ReplaceAll(m.Name, ".", "_")
				switch m.Unit {
				case "1":
					name += "_ratio"
				case "s":
					name += "_seconds"
				}
				if name != parts[1] {
					continue
				}
				for _, dp := range m.GetGauge().GetDataPoints() {
					if dp.GetAsDouble() != 1 || attr(dp.Attributes, "collector_transport") != "graph" || attr(dp.Attributes, "ingest_transport") != "" {
						t.Fatalf("wrong availability point: %v", dp)
					}
					if id := attr(dp.Attributes, parts[4]); id != "" && collectorFilter.MatchString(attr(dp.Attributes, parts[2])) {
						tenants[id] = true
					}
				}
			}
		}
	}
	if len(tenants) != 1 || !tenants[tenant] {
		t.Fatalf("tenant query returned %v; want only %q", tenants, tenant)
	}
}
