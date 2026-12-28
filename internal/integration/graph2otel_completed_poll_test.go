// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"compress/gzip"
	"context"
	"fmt"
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
	"github.com/rknightion/synthkit/internal/construct/graph2otel"
	m365health "github.com/rknightion/synthkit/internal/construct/graph2otel/m365-health"
	m365teams "github.com/rknightion/synthkit/internal/construct/graph2otel/m365-teams"
	teamsnetwork "github.com/rknightion/synthkit/internal/construct/graph2otel/teams-network"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	collectorpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"go.yaml.in/yaml/v3"
	"google.golang.org/protobuf/proto"
)

func TestGraph2otelMultiFamilyCompletedPolls(t *testing.T) {
	const fullID = "00000000-0000-4000-8000-000000000101"
	const smallID = "00000000-0000-4000-8000-000000000102"
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	times := []time.Time{start, start.Add(time.Minute), start.Add(15 * time.Minute), start.Add(time.Hour), start.Add(6 * time.Hour), start.Add(6*time.Hour + time.Minute)}
	type tenant struct {
		id, config     string
		census, writer bool
	}
	full := tenant{fullID, fmt.Sprintf("{id: %s, domain: example.com, user_count: 12}", fullID), true, true}
	small := tenant{smallID, fmt.Sprintf("{id: %s, domain: example.net, user_count: 0, trunks: []}", smallID), false, false}
	reg := runner.Catalog()
	load := func(t *testing.T, v tenant, observe bool) *blueprint.Resolved {
		t.Helper()
		b, err := blueprint.Load(fmt.Appendf(nil, `name: poll-proof-%s
environments: [{name: prod}]
integrations:
  graph2otel:
    tenant: %s
    teams_network: {enabled: true}
    m365_teams: {enabled: %t}
    m365_health: {enabled: true}
    selfobs_collectors: {enabled: %t}
    selfobs_exporter: {enabled: %t}
`, v.id[len(v.id)-3:], v.config, v.census, observe, v.writer), reg)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	all := map[string]map[string]pollProofSchedule{
		fullID:  pollProofSchedules(true),
		smallID: pollProofSchedules(false),
	}
	t.Run("typed", func(t *testing.T) {
		for _, v := range []tenant{full, small} {
			// The real construct owns the poll batch. A passive after-poll reader
			// exposes its typed facts without adding a hook to the production runner.
			b := load(t, v, true)
			var cfg common.TenantConfig
			if err := yaml.Unmarshal([]byte(v.config), &cfg); err != nil {
				t.Fatal(err)
			}
			topology, err := graph2otel.ResolveDeclaration(cfg, b.Constructs[0].Fixtures)
			if err != nil {
				t.Fatal(err)
			}
			var families []common.Family
			for _, build := range []func() (common.Family, error){
				(teamsnetwork.Config{Enabled: true}).Build,
				(m365teams.Config{Enabled: v.census}).Build,
				(m365health.Config{Enabled: true}).Build,
			} {
				f, err := build()
				if err != nil {
					t.Fatal(err)
				}
				families = append(families, f)
			}
			var polls []common.CompletedPoll
			families = append(families, common.Family{AfterPolls: func(_ context.Context, tick *common.Tick) error {
				polls = tick.Polls.Completed()
				return nil
			}})
			model, err := graph2otel.BuildWithTopology(topology, families, nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			for i, now := range times {
				polls = nil
				if err := model.Tick(ctx, now, &core.World{}); err != nil {
					cancel()
					t.Fatal(err)
				}
				want := map[string]common.PollResult{}
				for name, sched := range all[v.id] {
					if slices.Contains(sched.ticks, i) {
						want[name] = sched.result
					}
				}
				for _, p := range polls {
					result, due := want[p.Collector]
					if !due || p.Result != result || !p.Finished.Equal(now) || p.Watermark != nil || p.Err != nil || p.Panicked {
						t.Errorf("tenant %s export %d: unexpected typed completion %+v; due=%t result=%q finish=%v", v.id, i, p, due, result, now)
					}
					delete(want, p.Collector)
				}
				if len(want) != 0 {
					t.Errorf("tenant %s export %d: missing typed completed polls %v", v.id, i, want)
				}
			}
			cancel()
		}
	})

	matchPicker := loadPollProofPicker(t)
	for _, tc := range []struct {
		name         string
		observeSmall bool
	}{
		{"both-visible", true},
		{"second-health-disabled", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := []*blueprint.Resolved{load(t, small, tc.observeSmall), load(t, full, true)}
			if err := blueprint.ValidateSet(set); err != nil {
				t.Fatal(err)
			}
			server, take := newPollProofReceiver(t)
			r := runner.New(runner.Sinks{OTLPMetrics: otlp.NewMetrics(server.URL, "", "", false)}, reg, runner.Options{SendShards: 1, SendDrainDeadline: 2 * time.Second})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				r.DrainQueues(ctx)
			})
			for _, b := range set {
				if err := r.AddBlueprint(b); err != nil {
					t.Fatal(err)
				}
			}
			want := map[string]map[string]pollProofSchedule{fullID: all[fullID]}
			if tc.observeSmall {
				want[smallID] = all[smallID]
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			for i, now := range times {
				if err := r.RunOnce(ctx, now); err != nil {
					t.Fatal(err)
				}
				assertPollProofExport(t, take(), times, i, want, fullID, smallID, matchPicker)
			}
		})
	}
}

type pollProofSchedule struct {
	transport common.Transport
	result    common.PollResult
	ticks     []int
}

func pollProofSchedules(populated bool) map[string]pollProofSchedule {
	hourly, sixHourly := []int{0, 3, 4}, []int{0, 4}
	gateway, report := common.PollSuccess, common.PollSuccess
	if !populated {
		gateway, report = common.PollEmpty, common.PollEmpty
	}
	out := map[string]pollProofSchedule{
		"teams.network_topology":      {common.TransportTeamsAdmin, common.PollSuccess, hourly},
		"teams.pstn_gateways":         {common.TransportTeamsAdmin, gateway, hourly},
		"teams.sip_device_policy":     {common.TransportTeamsAdmin, common.PollSuccess, hourly},
		"m365.servicehealth":          {common.TransportGraph, common.PollSuccess, []int{0, 2, 3, 4}},
		"m365.servicemessages":        {common.TransportGraph, common.PollSuccess, hourly},
		"m365.collaboration_activity": {common.TransportGraph, report, sixHourly},
	}
	if populated {
		out["m365.teams"] = pollProofSchedule{common.TransportGraph, common.PollSuccess, hourly}
		out["m365.teams_usage"] = pollProofSchedule{common.TransportGraph, common.PollSuccess, sixHourly}
	}
	return out
}

func newPollProofReceiver(t *testing.T) (*httptest.Server, func() []*metricspb.ResourceMetrics) {
	t.Helper()
	const limit = 1 << 20
	var mu sync.Mutex
	var resources []*metricspb.ResourceMetrics
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/metrics" {
			http.NotFound(w, r)
			return
		}
		body, err := gzip.NewReader(http.MaxBytesReader(w, r.Body, limit))
		if err != nil {
			http.Error(w, "invalid gzip", http.StatusBadRequest)
			return
		}
		defer body.Close()
		raw, err := io.ReadAll(io.LimitReader(body, limit+1))
		var req collectorpb.ExportMetricsServiceRequest
		if err != nil || len(raw) > limit || proto.Unmarshal(raw, &req) != nil {
			http.Error(w, "invalid metrics request", http.StatusBadRequest)
			return
		}
		mu.Lock()
		resources = append(resources, req.ResourceMetrics...)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	return server, func() []*metricspb.ResourceMetrics {
		mu.Lock()
		defer mu.Unlock()
		got := resources
		resources = nil
		return got
	}
}

func loadPollProofPicker(t *testing.T) func(*metricspb.Metric, []*commonpb.KeyValue) (string, bool) {
	t.Helper()
	query, err := os.ReadFile("../construct/graph2otel/selfobs-collectors/testdata/teams-tenant-query.txt")
	if err != nil {
		t.Fatal(err)
	}
	parts := regexp.MustCompile("^label_values\\(([a-z0-9_]+)\\{([a-z0-9_]+)=~`([^`]+)`\\}, ([a-z_]+)\\)$").FindStringSubmatch(strings.TrimSpace(string(query)))
	if parts == nil {
		t.Fatalf("unrecognised Teams picker: %q", query)
	}
	filter := regexp.MustCompile("^(?:" + parts[3] + ")$")
	// Project the count instrument with its pinned unit, then apply just the
	// label_values selector. This is not a receiver or Prometheus simulation.
	return func(m *metricspb.Metric, attrs []*commonpb.KeyValue) (string, bool) {
		promLabel := func(name string) string {
			for _, attr := range attrs {
				if strings.ReplaceAll(attr.GetKey(), ".", "_") == name {
					return attr.GetValue().GetStringValue()
				}
			}
			return ""
		}
		return promLabel(parts[4]), m.GetUnit() == "{collector}" && strings.ReplaceAll(m.GetName(), ".", "_") == parts[1] && filter.MatchString(promLabel(parts[2]))
	}
}

func assertPollProofExport(t *testing.T, resources []*metricspb.ResourceMetrics, times []time.Time, i int, want map[string]map[string]pollProofSchedule, fullID, smallID string, matchPicker func(*metricspb.Metric, []*commonpb.KeyValue) (string, bool)) {
	t.Helper()
	const availability = "graph2otel.collector.availability"
	const outcomes = "graph2otel.collection.outcomes"
	const last = "graph2otel.collection.last_timestamp"
	const interval = "graph2otel.collector.expected_interval"
	serviceHealthIntervals := map[string]int{}
	picker := map[string]bool{}
	process := map[string]int{}
	type key struct{ metric, tenant, collector string }
	health := map[key]*metricspb.NumberDataPoint{}
	series := map[string]bool{}
	business := map[[2]string]bool{}
	at := uint64(times[i].UnixNano())
	for _, res := range resources {
		if attrs := res.GetResource().GetAttributes(); len(attrs) != 1 || pollProofLabel(attrs, "service.name") != "graph2otel" {
			t.Fatalf("export %d: unexpected metric resource %v", i, attrs)
		}
		for _, sm := range res.GetScopeMetrics() {
			if sm.GetScope().GetName() != "github.com/rknightion/graph2otel" {
				t.Fatalf("export %d: unexpected scope %v", i, sm.GetScope())
			}
			for _, m := range sm.GetMetrics() {
				name := m.GetName()
				if name == "graph2otel.collector.watermark_timestamp" || name == "io.m7kni.exporter.collector.errors" {
					t.Errorf("export %d: healthy snapshot reported %s", i, name)
				}
				if (name == availability && m.GetUnit() != "{collector}") || (name == last && m.GetUnit() != "s") {
					t.Fatalf("export %d: wrong unit for %s: %q", i, name, m.GetUnit())
				}
				points := m.GetGauge().GetDataPoints()
				if name == outcomes {
					sum := m.GetSum()
					if !sum.GetIsMonotonic() || sum.GetAggregationTemporality() != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE || m.GetUnit() != "{run}" {
						t.Fatalf("export %d: wrong outcome instrument: %v", i, m)
					}
					points = sum.GetDataPoints()
				}
				for _, p := range points {
					a := p.GetAttributes()
					id, collector := pollProofLabel(a, "tenant_id"), pollProofLabel(a, "io.m7kni.exporter.collector.name")
					// OTLP may split the same resource across requests. The collision
					// boundary is a series under that resource and scope, not the frame.
					labels := make([]string, 0, len(a))
					for _, kv := range a {
						labels = append(labels, kv.String())
					}
					slices.Sort(labels)
					identity := name + "\x00" + strings.Join(labels, "\x00")
					if series[identity] || p.GetTimeUnixNano() != at {
						t.Fatalf("export %d: duplicate or mis-timed %s point: %v", i, name, p)
					}
					series[identity] = true
					if !strings.HasPrefix(name, "graph2otel.") && !strings.HasPrefix(name, "io.m7kni.exporter.") {
						business[[2]string{id, name}] = true
						continue
					}
					if name == availability || strings.HasPrefix(name, "graph2otel.collection.") || strings.HasPrefix(name, "io.m7kni.exporter.collector.") {
						if _, ok := want[id][collector]; !ok {
							t.Fatalf("export %d: unselected tenant or collector for %s: %v", i, name, p)
						}
					}
					switch name {
					case interval:
						if collector == "m365.servicehealth" {
							if (id != fullID && id != smallID) || len(a) != 2 || m.GetUnit() != "s" || p.GetAsDouble() != 900 {
								t.Errorf("export %d: wrong service-health interval: %v (unit %q)", i, p, m.GetUnit())
							}
							serviceHealthIntervals[id]++
						}
					case "graph2otel.build_info", "graph2otel.series.total":
						if id != "" || (name == "graph2otel.build_info" && (len(a) != 2 || pollProofLabel(a, "version") == "" || pollProofLabel(a, "go.version") == "" || p.GetAsDouble() != 1)) || (name == "graph2otel.series.total" && (len(a) != 0 || p.GetAsDouble() <= 0)) {
							t.Fatalf("export %d: wrong process identity or value: %s %v", i, name, p)
						}
						process[name]++
					case availability, outcomes, last:
						k := key{name, id, collector}
						if health[k] != nil {
							t.Fatalf("export %d: duplicate %s: %v", i, name, p)
						}
						health[k] = p
					}
					if id, ok := matchPicker(m, a); ok {
						picker[id] = true
					}
				}
			}
		}
	}
	if process["graph2otel.build_info"] != 1 || process["graph2otel.series.total"] != 1 {
		t.Errorf("export %d: want one writer per process metric; got %v", i, process)
	}
	wantPicker := map[string]bool{}
	for id, collectors := range want {
		wantPicker[id] = true
		for name, sched := range collectors {
			n := 0
			for n < len(sched.ticks) && sched.ticks[n] <= i {
				n++
			}
			out, finish, available := health[key{outcomes, id, name}], health[key{last, id, name}], health[key{availability, id, name}]
			state := "healthy"
			if sched.result == common.PollEmpty {
				state = "healthy_empty"
			}
			if out.GetAsDouble() != float64(n) || out.GetStartTimeUnixNano() != uint64(times[0].UnixNano()) || pollProofLabel(out.GetAttributes(), "result") != string(sched.result) || pollProofLabel(out.GetAttributes(), "ingest_transport") != string(sched.transport) || finish.GetAsDouble() != float64(times[sched.ticks[n-1]].Unix()) || available.GetAsDouble() != 1 || pollProofLabel(available.GetAttributes(), "state") != state || pollProofLabel(available.GetAttributes(), "reason") != string(sched.result) || pollProofLabel(available.GetAttributes(), "collector.transport") != string(sched.transport) {
				t.Errorf("export %d: %s/%s want %s count=%d finished=%s; got outcome=%v finish=%v availability=%v", i, id, name, sched.result, n, times[sched.ticks[n-1]], out, finish, available)
			}
		}
	}
	if !maps.Equal(picker, wantPicker) {
		t.Errorf("export %d: Teams picker got %v; want %v", i, picker, wantPicker)
	}
	// Even without collector self-observability, service health exports
	// its registered interval and business gauges on cold and cached ticks.
	for _, id := range []string{fullID, smallID} {
		if n := serviceHealthIntervals[id]; n != 1 {
			t.Errorf("export %d: tenant %s has %d service-health interval points, want one", i, id, n)
		}
		for _, name := range []string{"teams.network_subnet.csv_coverage", "m365.service_health.status"} {
			if !business[[2]string{id, name}] {
				t.Errorf("export %d: missing business gauge %s/%s", i, id, name)
			}
		}
	}
	if !business[[2]string{fullID, "m365.teams.total"}] || business[[2]string{smallID, "m365.teams.total"}] {
		t.Errorf("export %d: M365 Teams census did not respect the tenant selection", i)
	}
}

func pollProofLabel(attrs []*commonpb.KeyValue, name string) string {
	for _, attr := range attrs {
		if attr.GetKey() == name {
			return attr.GetValue().GetStringValue()
		}
	}
	return ""
}
