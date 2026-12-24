// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"compress/gzip"
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

func TestGraph2otelCollectorHealthSelectedSet(t *testing.T) {
	const (
		owner    = "00000000-0000-4000-8000-000000000001"
		other    = "00000000-0000-4000-8000-000000000002"
		third    = "00000000-0000-4000-8000-000000000003"
		disabled = "00000000-0000-4000-8000-000000000004"
		scope    = "github.com/rknightion/graph2otel"
		team     = "    teams_network: {enabled: true}\n"
		health   = "    selfobs_collectors: {enabled: true}\n"
		writer   = "    selfobs_exporter: {enabled: true}\n"
	)
	query, err := os.ReadFile("../construct/graph2otel/selfobs-collectors/testdata/teams-tenant-query.txt")
	if err != nil {
		t.Fatal(err)
	}
	parts := regexp.MustCompile("^label_values\\(([a-z0-9_]+)\\{([a-z0-9_]+)=~`([^`]+)`\\}, ([a-z_]+)\\)$").FindStringSubmatch(strings.TrimSpace(string(query)))
	if parts == nil {
		t.Fatalf("unexpected Teams tenant variable query: %q", query)
	}
	filter := regexp.MustCompile("^(?:" + parts[3] + ")$")
	fpShape := regexp.MustCompile(`^[a-f0-9]{16}$`)
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name         string
		tenants      []string
		publishOwner bool
	}{
		{"three-tenants", []string{owner, other, third, disabled}, true},
		{"reversed", []string{disabled, third, other, owner}, true},
		{"single-without-process-owner", []string{other, disabled}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := Catalog()
			var set []*blueprint.Resolved
			want := map[string]bool{}
			for _, id := range tc.tenants {
				cfg := team
				if id != disabled {
					cfg += health
					want[id] = true
				}
				if id == owner && tc.publishOwner {
					cfg += writer
				}
				set = append(set, loadGraph2otelCase(t, reg, "tenant-"+id[len(id)-1:], id, cfg))
			}
			if err := blueprint.ValidateSet(set); err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			payloads := map[string][][]byte{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := gzip.NewReader(r.Body)
				if err != nil {
					http.Error(w, "invalid gzip", http.StatusBadRequest)
					return
				}
				defer body.Close()
				data, err := io.ReadAll(body)
				if err != nil {
					http.Error(w, "invalid payload", http.StatusBadRequest)
					return
				}
				mu.Lock()
				payloads[r.URL.Path] = append(payloads[r.URL.Path], data)
				mu.Unlock()
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()
			r := New(Sinks{OTLPLogs: otlp.NewLogs(srv.URL, "", "", false), OTLPMetrics: otlp.NewMetrics(srv.URL, "", "", false)}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
			defer func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				r.DrainQueues(ctx)
			}()
			for _, b := range set {
				if err := r.AddBlueprint(b); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			due := start.Add(time.Hour)
			times := []time.Time{start, start.Add(time.Minute), start.Add(3 * time.Minute), due}
			finished := map[uint64]time.Time{}
			for _, now := range times {
				finished[uint64(now.UnixNano())] = start
				if now.Equal(due) {
					finished[uint64(now.UnixNano())] = due
				}
				if err := r.RunOnce(ctx, now); err != nil {
					t.Fatal(err)
				}
			}
			mu.Lock()
			metrics, logs := slices.Clone(payloads["/v1/metrics"]), slices.Clone(payloads["/v1/logs"])
			mu.Unlock()
			picker := make(map[uint64]map[string]bool)
			buildPoints := make(map[uint64]int)
			type healthPoint struct {
				name, tenant, collector string
				at                      uint64
			}
			seen := map[healthPoint]bool{}
			check := func(name, id, collector string, at uint64) float64 {
				t.Helper()
				key := healthPoint{name, id, collector, at}
				duration, known := graph2otelNetworkPollDurations[collector]
				if !want[id] || !known || finished[at].IsZero() || seen[key] {
					t.Fatalf("unexpected or duplicate health point: %+v", key)
				}
				seen[key] = true
				return duration
			}
			var version, goVersion string
			for _, raw := range metrics {
				for _, frame := range graph2otelResourceFrames(t, raw) {
					var resource metricspb.ResourceMetrics
					if err := proto.Unmarshal(frame, &resource); err != nil {
						t.Fatal(err)
					}
					a, sm := resource.GetResource().GetAttributes(), resource.GetScopeMetrics()
					if len(a) != 1 || graph2otelString(a, "service.name") != "graph2otel" || len(sm) != 1 || sm[0].GetScope().GetName() != scope {
						t.Fatalf("incorrect metric resource identity: %v", &resource)
					}
					privateTenants := map[string]bool{}
					hasBuild := false
					for _, m := range sm[0].Metrics {
						switch m.Name {
						case "graph2otel.collector.watermark_timestamp", "io.m7kni.exporter.collector.errors":
							t.Fatalf("successful snapshots must not publish errors or a watermark: %v", m)
						case "graph2otel.collection.outcomes":
							sum := m.GetSum()
							if m.Unit != "{run}" || !sum.GetIsMonotonic() || sum.GetAggregationTemporality() != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE || len(sum.GetDataPoints()) == 0 {
								t.Fatalf("incorrect cumulative outcomes instrument: %v", m)
							}
							for _, p := range sum.DataPoints {
								a, at := p.Attributes, p.TimeUnixNano
								check(m.Name, graph2otelString(a, "tenant_id"), graph2otelString(a, "io.m7kni.exporter.collector.name"), at)
								n := 1.0
								if finished[at].Equal(due) {
									n = 2
								}
								if len(a) != 4 || graph2otelString(a, "result") != "success" || graph2otelString(a, "ingest_transport") != "teams_admin" || p.StartTimeUnixNano != uint64(start.UnixNano()) || p.GetAsDouble() != n {
									t.Fatalf("incorrect snapshot outcome: %v", p)
								}
							}
						case "io.m7kni.exporter.collector.duration":
							hist := m.GetHistogram()
							if m.Unit != "s" || hist.GetAggregationTemporality() != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE || len(hist.GetDataPoints()) == 0 {
								t.Fatalf("incorrect cumulative duration histogram: %v", m)
							}
							for _, p := range hist.DataPoints {
								a, at := p.Attributes, p.TimeUnixNano
								d := check(m.Name, graph2otelString(a, "tenant_id"), graph2otelString(a, "io.m7kni.exporter.collector.name"), at)
								n := uint64(1)
								if finished[at].Equal(due) {
									n = 2
								}
								if len(a) != 2 || p.StartTimeUnixNano != uint64(start.UnixNano()) || p.GetCount() != n || p.GetSum() != float64(n)*d {
									t.Fatalf("incorrect duration histogram point: %v", p)
								}
							}
						default:
							if strings.HasPrefix(m.Name, "graph2otel.collection.") || m.Name == "io.m7kni.exporter.collector.last_success.timestamp" {
								gauge, ok := graph2otelNetworkCollectionGauges[m.Name]
								points := m.GetGauge().GetDataPoints()
								if !ok || m.Unit != gauge.unit || len(points) == 0 {
									t.Fatalf("unexpected collection instrument: %v", m)
								}
								for _, p := range points {
									a, at := p.Attributes, p.TimeUnixNano
									d := check(m.Name, graph2otelString(a, "tenant_id"), graph2otelString(a, "io.m7kni.exporter.collector.name"), at)
									if len(a) != 2 || p.StartTimeUnixNano != 0 || p.GetAsDouble() != gauge.value(d, finished[at]) {
										t.Fatalf("incorrect %s point: %v", m.Name, p)
									}
								}
							}
						}
						if m.Name == "graph2otel.build_info" {
							points := m.GetGauge().GetDataPoints()
							if m.Unit != "1" || len(points) != 1 || points[0].GetAsDouble() != 1 || len(points[0].Attributes) != 2 {
								t.Fatalf("not a process build gauge: %v", m)
							}
							p := points[0]
							version, goVersion = graph2otelString(p.Attributes, "version"), graph2otelString(p.Attributes, "go.version")
							if version != "dev" || goVersion == "" || finished[p.TimeUnixNano].IsZero() || p.StartTimeUnixNano != 0 {
								t.Fatalf("wrong build values: %v", p)
							}
							buildPoints[p.TimeUnixNano]++
							hasBuild = true
						}
						name := strings.ReplaceAll(m.Name, ".", "_")
						switch m.Unit {
						case "1":
							name += "_ratio"
						case "s":
							name += "_seconds"
						}
						if m.Name != "graph2otel.collector.availability" {
							continue
						}
						for _, point := range m.GetGauge().GetDataPoints() {
							attrs, at := point.Attributes, point.TimeUnixNano
							check(m.Name, graph2otelString(attrs, "tenant_id"), graph2otelString(attrs, "io.m7kni.exporter.collector.name"), at)
							if m.Unit != "{collector}" || len(attrs) != 5 || point.StartTimeUnixNano != 0 || point.GetAsDouble() != 1 || graph2otelString(attrs, "collector.transport") != "teams_admin" || graph2otelString(attrs, "state") != "healthy" || graph2otelString(attrs, "reason") != "success" {
								t.Fatalf("incorrect availability point: %v", point)
							}
							promAttr := func(key string) string {
								for _, a := range attrs {
									if strings.ReplaceAll(a.GetKey(), ".", "_") == key {
										return a.GetValue().GetStringValue()
									}
								}
								return ""
							}
							id := promAttr(parts[4])
							if name != parts[1] || id == "" || !filter.MatchString(promAttr(parts[2])) {
								continue
							}
							if picker[at] == nil {
								picker[at] = map[string]bool{}
							}
							picker[at][id], privateTenants[id] = true, true
						}
					}
					if hasBuild && (!tc.publishOwner || !maps.Equal(privateTenants, map[string]bool{owner: true})) {
						t.Errorf("build gauge published by wrong declaration: %v", privateTenants)
					}
				}
			}
			instruments := append(slices.Collect(maps.Keys(graph2otelNetworkCollectionGauges)), "graph2otel.collector.availability", "graph2otel.collection.outcomes", "io.m7kni.exporter.collector.duration")
			for _, now := range times {
				at := uint64(now.UnixNano())
				for id := range want {
					for collector := range graph2otelNetworkPollDurations {
						for _, name := range instruments {
							if !seen[healthPoint{name, id, collector, at}] {
								t.Errorf("missing %s for %s/%s on %s", name, id, collector, now)
							}
						}
					}
				}
				if !maps.Equal(picker[at], want) {
					t.Errorf("Teams picker got %v; want %v", picker[at], want)
				}
				wantBuild := 0
				if tc.publishOwner {
					wantBuild = 1
				}
				if buildPoints[at] != wantBuild {
					t.Errorf("build writers at %s = %d; want %d", now, buildPoints[at], wantBuild)
				}
			}
			markers, fingerprints := map[string]bool{}, map[string]bool{}
			networkEvents := []string{"teams.network_region", "teams.network_site", "teams.network_subnet", "teams.pstn_gateway", "teams.sip_devices_configuration", "teams.ip_phone_policy"}
			type snapshot struct {
				tenant, name string
				at           uint64
			}
			seenLogs := map[snapshot]bool{}
			for _, raw := range logs {
				for _, frame := range graph2otelResourceFrames(t, raw) {
					var res logspb.ResourceLogs
					if err := proto.Unmarshal(frame, &res); err != nil {
						t.Fatal(err)
					}
					a, sl := res.GetResource().GetAttributes(), res.GetScopeLogs()
					domain := graph2otelString(a, "graph2otel.event_domain")
					if len(a) != 2 || graph2otelString(a, "service.name") != "graph2otel" || (domain != "graph2otel" && domain != "teams") || len(sl) != 1 || sl[0].GetScope().GetName() != scope {
						t.Fatalf("incorrect startup or snapshot resource identity: %v", &res)
					}
					for _, record := range sl[0].LogRecords {
						if domain == "teams" {
							a, at := record.Attributes, record.ObservedTimeUnixNano
							id := graph2otelString(a, "tenant_id")
							key := snapshot{id, record.EventName, at}
							if !slices.Contains(tc.tenants, id) || !slices.Contains(networkEvents, record.EventName) || seenLogs[key] ||
								(at != uint64(start.UnixNano()) && at != uint64(due.UnixNano())) || record.TimeUnixNano != 0 ||
								graph2otelString(a, "ingest_transport") != "teams_admin" || record.SeverityNumber != logspb.SeverityNumber_SEVERITY_NUMBER_INFO {
								t.Fatalf("unexpected, duplicate or incorrectly timed network snapshot: %v", record)
							}
							seenLogs[key] = true
							continue
						}
						a := record.Attributes
						id, fp := graph2otelString(a, "tenant_id"), graph2otelString(a, "config.fingerprint")
						v, goV := graph2otelString(a, "version"), graph2otelString(a, "go.version")
						var count int64
						for _, kv := range a {
							if kv.Key == "config.tenant_count" {
								count = kv.Value.GetIntValue()
							}
						}
						if record.EventName != "graph2otel.startup" || count != 1 || len(a) != 5 || graph2otelString(a, "ingest_transport") != "" || !want[id] || markers[id] || fingerprints[fp] || !fpShape.MatchString(fp) || record.TimeUnixNano != uint64(start.UnixNano()) || record.ObservedTimeUnixNano != record.TimeUnixNano || record.SeverityNumber != logspb.SeverityNumber_SEVERITY_NUMBER_INFO || record.SeverityText != "INFO" || v != "dev" || goV == "" || record.GetBody().GetStringValue() != "graph2otel "+v+" started; config fingerprint "+fp || (tc.publishOwner && (v != version || goV != goVersion)) {
							t.Fatalf("incorrect per-declaration startup: %v", record)
						}
						markers[id], fingerprints[fp] = true, true
					}
				}
			}
			// The health-disabled tenant still takes its own business snapshots.
			for _, id := range tc.tenants {
				for _, name := range networkEvents {
					for _, at := range []uint64{uint64(start.UnixNano()), uint64(due.UnixNano())} {
						if !seenLogs[snapshot{id, name, at}] {
							t.Errorf("missing network snapshot %s for %s at %d", name, id, at)
						}
					}
				}
			}
			if !maps.Equal(markers, want) {
				t.Errorf("startup tenants = %v; want %v", markers, want)
			}
		})
	}
}
