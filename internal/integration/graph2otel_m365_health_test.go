// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestGraph2otelM365HealthCompletedPolls(t *testing.T) {
	t.Run("populated-report", func(t *testing.T) { testGraph2otelM365HealthPolls(t, 2) })
	t.Run("empty-report", func(t *testing.T) { testGraph2otelM365HealthPolls(t, 0) })
}

func testGraph2otelM365HealthPolls(t *testing.T, users int) {
	t.Helper()
	reg := runner.Catalog()
	const tenantID = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	resolved, err := blueprint.Load([]byte(fmt.Sprintf(`name: t8-proof
label: t8-proof
environments:
  - name: prod
integrations:
  graph2otel:
    tenant: {id: %s, domain: example.com, user_count: %d}
    m365_health: {enabled: true}
    selfobs_collectors: {enabled: true}
`, tenantID, users)), reg)
	if err != nil {
		t.Fatal(err)
	}
	world, err := common.NewWorld(resolved.Constructs[0].Fixtures.Seed, common.TenantConfig{ID: tenantID, Domain: "example.com", UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	const month = 28 * 24 * time.Hour
	phase := time.Duration(world.Seed%uint64(month/time.Minute)) * time.Minute
	issueStart := time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC).Add(-phase).Truncate(month).Add(phase)
	start := issueStart.Add(5 * time.Minute)
	end := issueStart.Add(6*time.Hour + 7*time.Minute)
	var mu sync.Mutex
	var logRequests, metricRequests [][]byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reader, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer reader.Close()
		data, err := io.ReadAll(reader)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/v1/logs":
			logRequests = append(logRequests, data)
		case "/v1/metrics":
			metricRequests = append(metricRequests, data)
		default:
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	r := runner.New(runner.Sinks{OTLPLogs: otlp.NewLogs(srv.URL, "", "", false), OTLPMetrics: otlp.NewMetrics(srv.URL, "", "", false)}, reg, runner.Options{SendShards: 1, SendDrainDeadline: time.Second})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	}()
	if err := r.AddBlueprint(resolved); err != nil {
		t.Fatal(err)
	}
	// Tick 1 exports cached gauges without a poll. The final tick polls a
	// healthy service snapshot without an issue or post log.
	collection := []time.Time{start, start.Add(time.Minute), start.Add(15 * time.Minute), start.Add(time.Hour), end.Add(3 * time.Minute), end.Add(18 * time.Minute)}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, at := range collection {
		if err := r.RunOnce(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(logRequests) != 4 || len(metricRequests) != len(collection) {
		t.Fatalf("got logs=%d metrics=%d; want logs=4 metrics=%d", len(logRequests), len(metricRequests), len(collection))
	}
	join := map[string]string{}
	for _, u := range world.Users {
		join[u.ID] = u.UPN
	}
	seen := map[string]int{}
	var issueID string
	for i, payload := range logRequests {
		var resources []*logspb.ResourceLogs
		for _, frame := range graph2otelResourceFrames(t, payload) {
			resource := new(logspb.ResourceLogs)
			if err := proto.Unmarshal(frame, resource); err != nil {
				t.Fatal(err)
			}
			// Process startup is owned and tested separately. Its log may
			// share the first request but not the M365 resource.
			if graph2otelString(resource.GetResource().GetAttributes(), "graph2otel.event_domain") == "graph2otel" {
				continue
			}
			resources = append(resources, resource)
		}
		if len(resources) != 1 {
			t.Fatalf("want one m365 resource, got %d", len(resources))
		}
		attrs, scopes := resources[0].GetResource().GetAttributes(), resources[0].GetScopeLogs()
		if len(attrs) != 2 || graph2otelString(attrs, "service.name") != "graph2otel" || graph2otelString(attrs, "graph2otel.event_domain") != "m365" || len(scopes) != 1 || scopes[0].GetScope().GetName() != "github.com/rknightion/graph2otel" {
			t.Fatalf("wrong envelope: %v", resources[0])
		}
		now := collection[i]
		if i > 0 {
			now = collection[i+1]
		}
		for _, rec := range scopes[0].GetLogRecords() {
			a := rec.GetAttributes()
			event := rec.GetEventName()
			seen[event]++
			if graph2otelString(a, "tenant_id") != tenantID || graph2otelString(a, "ingest_transport") != "graph" || rec.GetObservedTimeUnixNano() != uint64(now.UnixNano()) {
				t.Fatalf("missing native event envelope: %v", rec)
			}
			switch event {
			case "m365.service_health_issue":
				id := graph2otelString(a, "id")
				if issueID == "" {
					issueID = id
				}
				if id == "" || id != issueID || graph2otelString(a, "service") != "Microsoft Teams" {
					t.Fatalf("unlinked issue: %v", rec)
				}
				if graph2otelString(a, "is_resolved") == "true" {
					if rec.GetTimeUnixNano() != uint64(end.UnixNano()) || graph2otelString(a, "description") == "" {
						t.Fatalf("unlinked closure: %v", rec)
					}
				} else if rec.GetTimeUnixNano() != 0 {
					t.Fatalf("open issue time was rewritten: %v", rec)
				}
			case "m365.service_health_post":
				if graph2otelString(a, "issue_id") != issueID || graph2otelValue(a, "description_original_length") != nil || graph2otelString(a, "body_truncated") != "false" || (rec.GetTimeUnixNano() != uint64(issueStart.Add(20*time.Minute).UnixNano()) && rec.GetTimeUnixNano() != uint64(end.Add(2*time.Minute).UnixNano())) {
					t.Fatalf("unlinked post: %v", rec)
				}
			case "m365.service_message":
				services := graph2otelValue(a, "services").GetValue()
				if v, ok := services.(*commonpb.AnyValue_StringValue); !ok || v.StringValue != "Microsoft Teams" {
					t.Errorf("services = %T %v, want an OTLP string with the Teams service", services, services)
				}
				category := graph2otelString(a, "category")
				wantMajor := "false"
				if category == "planForChange" {
					wantMajor = "true"
				}
				if graph2otelString(a, "is_major_change") != wantMajor || graph2otelString(a, "has_attachments") != "false" {
					t.Errorf("message flags must be strings: %v", rec)
				}
				deadline := graph2otelValue(a, "action_required_by_date_time")
				if category == "preventOrFixIssue" {
					if _, err := time.Parse(time.RFC3339Nano, deadline.GetStringValue()); err != nil {
						t.Errorf("expected a string deadline: %v", rec)
					}
				} else if deadline != nil {
					t.Errorf("deadline must be omitted when absent at source: %v", rec)
				}
				if rec.GetTimeUnixNano() != 0 {
					t.Fatalf("message event time was rewritten: %v", rec)
				}
			case "m365.collaboration_activity_user":
				if graph2otelString(a, "workload") == "teams" {
					id := graph2otelString(a, "user_id")
					upn := graph2otelString(a, "user_principal_name")
					_, numeric := graph2otelValue(a, "team_chat_message_count").GetValue().(*commonpb.AnyValue_DoubleValue)
					if upn == "" || upn != join[id] || graph2otelValue(a, "files_shared_externally_count") != nil || !numeric || graph2otelString(a, "report_period") != "7" || rec.GetTimeUnixNano() != 0 {
						t.Fatalf("not a pinned Teams row: %v", rec)
					}
				}
			default:
				t.Fatalf("novel event: %v", rec)
			}
		}
	}
	if seen["m365.service_health_issue"] != 4 || seen["m365.service_health_post"] != 2 || seen["m365.collaboration_activity_user"] != 6*users || seen["m365.service_message"] != 12 {
		t.Fatalf("event cadence mismatch: %v", seen)
	}
	units := map[string]string{"m365.service_health.status": "1", "m365.service_health.issues.total": "{issue}", "m365.service_health.services.total": "{service}", "m365.service_messages.total": "{message}", "m365.collaboration_activity.actions": "{action}", "m365.collaboration_activity.users": "{user}", "m365.collaboration_activity.users.deleted": "{user}", "m365.collaboration_activity.shared_externally": "{file}"}
	for i, payload := range metricRequests {
		frames := graph2otelResourceFrames(t, payload)
		if len(frames) != 1 {
			t.Fatalf("want one metric resource, got %d", len(frames))
		}
		var resource metricspb.ResourceMetrics
		if err := proto.Unmarshal(frames[0], &resource); err != nil {
			t.Fatal(err)
		}
		a, scopes := resource.GetResource().GetAttributes(), resource.GetScopeMetrics()
		if len(a) != 1 || graph2otelString(a, "service.name") != "graph2otel" || len(scopes) != 1 || scopes[0].GetScope().GetName() != "github.com/rknightion/graph2otel" {
			t.Fatalf("wrong metric envelope: %v", &resource)
		}
		metrics := make(map[string]*metricspb.Metric)
		var snapshots int
		var teamsStatus bool
		for _, m := range scopes[0].GetMetrics() {
			if metrics[m.GetName()] != nil {
				t.Fatalf("duplicate instrument %q", m.GetName())
			}
			metrics[m.GetName()] = m
			if !strings.HasPrefix(m.GetName(), "m365.") {
				continue
			}
			snapshots++
			if m.GetUnit() != units[m.GetName()] || len(m.GetGauge().GetDataPoints()) == 0 {
				t.Fatalf("wrong instrument or absent gauge: %v", m)
			}
			for _, p := range m.GetGauge().GetDataPoints() {
				if p.GetTimeUnixNano() != uint64(collection[i].UnixNano()) || graph2otelString(p.GetAttributes(), "tenant_id") != tenantID {
					t.Fatalf("wrong gauge stamp: %v", p)
				}
				if m.GetName() == "m365.service_health.status" && graph2otelString(p.GetAttributes(), "service") == "Microsoft Teams" {
					teamsStatus = true
					want := 4.0
					if i >= 4 {
						want = 0
					}
					if p.GetAsDouble() != want {
						t.Fatalf("Teams status=%v want %v", p.GetAsDouble(), want)
					}
				}
			}
		}
		if snapshots != len(units) {
			t.Fatalf("snapshot gauges = %d, want %d", snapshots, len(units))
		}
		if !teamsStatus {
			t.Fatal("missing Teams status gauge")
		}
		assertGraph2otelM365Polls(t, metrics, collection, i, tenantID, users == 0)
	}
	t.Logf("decoded %d metric exports and %d log exports; event samples %v", len(metricRequests), len(logRequests), seen)
}

func assertGraph2otelM365Polls(t *testing.T, metrics map[string]*metricspb.Metric, collection []time.Time, i int, tenantID string, emptyReport bool) {
	t.Helper()
	for _, name := range []string{"graph2otel.collector.watermark_timestamp", "io.m7kni.exporter.collector.errors"} {
		if metrics[name] != nil {
			t.Fatalf("snapshot fixture unexpectedly emitted %s", name)
		}
	}
	outcomes := metrics["graph2otel.collection.outcomes"].GetSum()
	if outcomes == nil {
		t.Fatal("no completed-poll outcomes for the three M365 collectors")
	}
	if !outcomes.GetIsMonotonic() || outcomes.GetAggregationTemporality() != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE || len(outcomes.GetDataPoints()) != 3 {
		t.Fatalf("expected three cumulative outcome series, got %v", outcomes)
	}
	for _, want := range []struct {
		name     string
		interval float64
		due      []int
	}{
		{"m365.servicehealth", 900, []int{0, 2, 3, 4, 5}},
		{"m365.servicemessages", 3600, []int{0, 3, 4}},
		{"m365.collaboration_activity", 21600, []int{0, 4}},
	} {
		find := func(name string, points []*metricspb.NumberDataPoint) *metricspb.NumberDataPoint {
			t.Helper()
			var found *metricspb.NumberDataPoint
			for _, p := range points {
				if graph2otelString(p.GetAttributes(), "io.m7kni.exporter.collector.name") == want.name {
					if found != nil {
						t.Fatalf("duplicate %s for %s", name, want.name)
					}
					found = p
				}
			}
			if found == nil || found.GetTimeUnixNano() != uint64(collection[i].UnixNano()) || graph2otelString(found.GetAttributes(), "tenant_id") != tenantID {
				t.Fatalf("export %d: wrong or missing %s for %s: %v", i, name, want.name, found)
			}
			return found
		}
		var finish time.Time
		var runs float64
		for _, due := range want.due {
			if due <= i {
				finish = collection[due]
				runs++
			}
		}
		result, state := "success", "healthy"
		if emptyReport && want.name == "m365.collaboration_activity" {
			result, state = "empty", "healthy_empty"
		}
		p := find("outcomes", outcomes.GetDataPoints())
		if p.GetAsDouble() != runs || p.GetStartTimeUnixNano() != uint64(collection[0].UnixNano()) || graph2otelString(p.GetAttributes(), "result") != result || graph2otelString(p.GetAttributes(), "ingest_transport") != "graph" {
			t.Fatalf("export %d: %s expected %g cumulative %s polls, got %v", i, want.name, runs, result, p)
		}
		gauge := func(name string) *metricspb.NumberDataPoint {
			return find(name, metrics[name].GetGauge().GetDataPoints())
		}
		a := gauge("graph2otel.collector.availability")
		if a.GetAsDouble() != 1 || graph2otelString(a.GetAttributes(), "state") != state || graph2otelString(a.GetAttributes(), "reason") != result || graph2otelString(a.GetAttributes(), "collector.transport") != "graph" {
			t.Fatalf("%s wrong availability: %v", want.name, a)
		}
		var durPoint *metricspb.HistogramDataPoint
		for _, p := range metrics["io.m7kni.exporter.collector.duration"].GetHistogram().GetDataPoints() {
			if graph2otelString(p.GetAttributes(), "io.m7kni.exporter.collector.name") == want.name {
				durPoint = p
			}
		}
		if durPoint == nil || durPoint.GetCount() != uint64(runs) || durPoint.GetSum() <= 0 || durPoint.GetSum()/float64(runs) > 10 {
			t.Fatalf("export %d: %s invalid duration histogram: %v", i, want.name, durPoint)
		}
		duration := durPoint.GetSum() / float64(runs)
		for name, value := range map[string]float64{
			"graph2otel.collector.expected_interval":             want.interval,
			"graph2otel.collection.budget":                       duration / want.interval,
			"graph2otel.collection.success":                      1,
			"graph2otel.collection.last_timestamp":               float64(finish.Unix()),
			"io.m7kni.exporter.collector.last_success.timestamp": float64(finish.Unix()),
		} {
			if p := gauge(name); p.GetAsDouble() != value {
				t.Fatalf("export %d: %s %s = %g, want %g", i, want.name, name, p.GetAsDouble(), value)
			}
		}
	}
}

func graph2otelResourceFrames(t *testing.T, data []byte) (frames [][]byte) {
	t.Helper()
	for len(data) != 0 {
		num, typ, tag := protowire.ConsumeTag(data)
		if tag < 0 || num != 1 || typ != protowire.BytesType {
			t.Fatalf("expected OTLP resource field, got %d type %d", num, typ)
		}
		frame, n := protowire.ConsumeBytes(data[tag:])
		if n < 0 {
			t.Fatal(protowire.ParseError(n))
		}
		frames = append(frames, frame)
		data = data[tag+n:]
	}
	return frames
}

func graph2otelString(attrs []*commonpb.KeyValue, name string) string {
	return graph2otelValue(attrs, name).GetStringValue()
}

func graph2otelValue(attrs []*commonpb.KeyValue, key string) *commonpb.AnyValue {
	for _, attr := range attrs {
		if attr.GetKey() == key {
			return attr.GetValue()
		}
	}
	return nil
}
