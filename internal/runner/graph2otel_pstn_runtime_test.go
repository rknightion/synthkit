// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/construct/graph2otel"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/selfobs-collectors"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/teams-calls"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/teams-pstn"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

func TestGraph2otelAssignedPSTNNativeWire(t *testing.T) {
	t.Run("with_graph_record_logs", func(t *testing.T) { testGraph2otelAssignedPSTNNativeWire(t, true) })
	t.Run("without_graph_record_consumers", func(t *testing.T) { testGraph2otelAssignedPSTNNativeWire(t, false) })
}

func testGraph2otelAssignedPSTNNativeWire(t *testing.T, graphRecords bool) {
	const (
		pstn    = "teams.pstn_calls"
		dr      = "teams.direct_routing_calls"
		records = "teams.call_records"
	)
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	source := map[string]*callfacts.Call{}
	versions, recorded, released := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var recordVersions int
	var inventory *voicefacts.Inventory

	// Only the registry attachment is local to the test. One real assigned
	// source drives both report functions and call records; T9 reads their polls.
	base := Catalog()
	entry, ok := base.Construct(graph2otel.Kind)
	if !ok {
		t.Fatal("missing graph2otel registration")
	}
	entry.Build = func(cfg any, fx *fixture.Set) (core.Construct, error) {
		topology, err := graph2otel.ResolveDeclaration(cfg.(*graph2otelConfig).Tenant, fx)
		if err != nil {
			return nil, err
		}
		w := topology.NewWorld()
		pool := w.PhoneRanges[0]
		inventory, err = voicefacts.New(w, voicefacts.Spec{
			Numbers: []voicefacts.NumberSpec{
				{E164: pool.Numbers[0], Route: callfacts.OperatorConnect, SubscriberID: w.Users[0].ID},
				{E164: pool.Numbers[1], Route: callfacts.DirectRouting, AppKey: "desk"},
				{E164: pool.Numbers[2], Route: callfacts.CallingPlan, AppKey: "queue"},
			},
			Attendants: []voicefacts.AttendantSpec{{Key: "desk", Name: "Welcome desk", SiteID: pool.SiteID, MenuQueueKeys: []string{"queue"}}},
			Queues:     []voicefacts.QueueSpec{{Key: "queue", Name: "Enquiries", SiteID: pool.SiteID}},
		})
		if err != nil {
			return nil, err
		}
		// Explicit stress for this short proof, not a stock tenant workload.
		prepare := teamscalls.NewPreparation(inventory, &teamscalls.WorkloadProfile{OfferedInboundPerBusyHour: 90, ServiceInboundShare: .65})
		bridge := common.NewPrepared(func(ctx context.Context, tick *common.Tick) (*callfacts.Batch, error) {
			batch, err := prepare(ctx, tick)
			if err != nil {
				return nil, err
			}
			recordVersions = len(batch.Versions)
			for _, c := range batch.Calls {
				source[c.Phone.ReportID] = c
			}
			for _, v := range batch.Versions {
				versions[v.Call.ID] = true
			}
			return batch, nil
		})
		reports, reportProject := teamspstn.NewReportFamily()
		reports.Emit = bridge.Project(reportProject)
		health, err := (selfobscollectors.Config{Enabled: true}).Build()
		if err != nil {
			return nil, err
		}
		var families []common.Family
		if graphRecords {
			calls, callProject := teamscalls.NewProjection()
			calls.Emit = bridge.Project(callProject)
			families = append(families, calls)
		}
		return graph2otel.BuildWithTopology(topology, append(families, reports, health), bridge.Prepare)
	}
	reg := core.NewRegistry()
	reg.RegisterConstruct(entry)
	resolved, err := blueprint.Load([]byte("timezone: UTC\n"+graph2otelDecl+`    tenant:
      domain: example.org
      user_count: 16
      sites:
        - {name: office, country: GB, time_zone: UTC, phone_count: 4}
      trunks:
        - {name: primary, site: office, fqdn: edge.example.org}
incidents:
  - {kind: trunk_sip_failure, target: 'trunk:edge.example.org', at: '10:25', for: 15m, intensity: 1}
`), reg)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	payloads := map[string][][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reader, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, "invalid gzip", http.StatusBadRequest)
			return
		}
		defer reader.Close()
		data, err := io.ReadAll(reader)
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
	if err := r.AddBlueprint(resolved); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	// Keys are metric name and its full report dimensions, without tenant stamping.
	type series struct{ name, a, b, c string }
	totals := map[series]float64{}
	latest := map[string]float64{}
	var cursor, finished, recordFinished time.Time
	var subscriber, pstnApp, directApp, failedApp int
	var retainedReportExport bool
	for i := range 106 {
		if i == 5 { // after a missed tick, completion is not the wall-grid boundary
			continue
		}
		now := start.Add(time.Duration(i) * time.Minute)
		recordVersions = 0
		if err := r.RunOnce(ctx, now); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		batch := payloads
		payloads = map[string][][]byte{}
		mu.Unlock()
		grid := now.Truncate(5 * time.Minute)
		drained := grid.Add(-15 * time.Minute)
		polled := drained.After(cursor)
		rows := map[string]int{}
		type pollCounts struct{ attempts, effective int64 }
		byTrunk, summaries := map[string]pollCounts{}, map[string]pollCounts{}
		for _, row := range pstnWireLogs(t, batch["/v1/logs"]) {
			str := func(k string) string { return graph2otelString(row.Attributes, k) }
			val := func(k string) *commonpb.AnyValue { return pstnWireAttr(row.Attributes, k) }
			if str("ingest_transport") != "graph" {
				t.Fatalf("%s did not use the Graph transport", row.EventName)
			}
			switch row.EventName {
			case "teams.call", "teams.call_stream", "teams.call_participant":
				if !graphRecords {
					t.Fatalf("unexpected %s without a Graph record consumer", row.EventName)
				}
				if row.EventName == "teams.call" {
					recorded[str("call_id")] = true
				}
			case "teams.direct_routing_poll":
				if !polled || row.TimeUnixNano != uint64(now.UnixNano()) || row.ObservedTimeUnixNano != row.TimeUnixNano {
					t.Fatal("trunk summary was not stamped at the actual collection time")
				}
				trunk := str("trunk_fqdn")
				if body := row.GetBody().GetStringValue(); body != fmt.Sprintf("Teams Direct Routing poll effectiveness (%x)", sha256.Sum256([]byte(trunk))) {
					t.Fatalf("Direct Routing poll lost its native body: %q", body)
				}
				if _, exists := summaries[trunk]; exists || val("source_success_sip_4xx").GetIntValue() != 0 {
					t.Fatalf("unexpected trunk poll summary: %v", row)
				}
				summaries[trunk] = pollCounts{val("poll_attempts").GetIntValue(), val("effective_attempts").GetIntValue()}
			case "teams.pstn_call", "teams.direct_routing_call":
				wantBody := "Teams PSTN call"
				if row.EventName == "teams.direct_routing_call" {
					wantBody = "Teams Direct Routing call"
				}
				if body := row.GetBody().GetStringValue(); body != wantBody {
					t.Fatalf("%s lost its native body: got %q, want %q", row.EventName, body, wantBody)
				}
				for _, key := range []string{"license_capability", "call_duration_source", "call_end_sub_reason"} {
					if val(key) != nil {
						t.Fatalf("%s invented unsupported %s", row.EventName, key)
					}
				}
				id := str("id")
				c := source[id]
				if c == nil || released[id] || !polled || c.Start.After(drained) || c.End.After(grid) || row.TimeUnixNano != uint64(c.Start.UnixNano()) || row.ObservedTimeUnixNano != uint64(now.UnixNano()) {
					t.Fatalf("report dropped its source time/join, duplicated, or ran before readiness: %v", row)
				}
				released[id] = true
				p := c.Phone
				var who callfacts.Identity
				if p.IsServiceNumber {
					for _, app := range inventory.ServiceNumbers() {
						if p.To == app.Number.E164 {
							who = callfacts.Identity{ID: app.Account.ID, DisplayName: app.Account.DisplayName, UPN: app.Account.UPN, Kind: "app"}
						}
					}
				} else {
					pair := inventory.Subscribers()[0]
					if p.To == pair.Number.E164 {
						who = callfacts.Identity{ID: pair.User.ID, DisplayName: pair.User.DisplayName, UPN: pair.User.UPN, Kind: "user"}
					}
				}
				if who.ID == "" || str("user_id") != who.ID || str("user_display_name") != who.DisplayName || str("user_principal_name") != who.UPN || str("caller_number") != p.From || str("callee_number") != p.To {
					t.Errorf("%s lost its assigned %s identity or stable call numbers", row.EventName, who.Kind)
				}
				if result := p.RoutingResult; result != nil {
					rows[dr]++
					inIncident := !c.Start.Before(start.Add(25*time.Minute)) && c.Start.Before(start.Add(40*time.Minute))
					if (result.SIPCode == 503) != inIncident {
						t.Fatal("SIP 503 did not follow the source-time trunk incident")
					}
					trunk := p.TrunkFQDN
					if row.EventName != "teams.direct_routing_call" || str("call_type") != "ByotInUcap" || trunk != "edge.example.org" || str("trunk_fqdn") != trunk || str("correlation_id") != p.RoutingCorrelationID || val("call_id") != nil || val("successful_call") == nil || val("successful_call").GetBoolValue() != result.Successful || val("final_sip_code").GetDoubleValue() != float64(result.SIPCode) || str("final_sip_code_phrase") != result.Phrase {
						t.Fatalf("Direct Routing row did not retain the single source result: %v", row)
					}
					counts := byTrunk[trunk]
					counts.attempts++
					outcome := "failed"
					if result.Successful {
						directApp++
						outcome = "answered"
						if p.VoiceApp == nil || str("start_time") != c.Start.Format(time.RFC3339Nano) || val("duration_seconds").GetDoubleValue() != c.End.Sub(c.Start).Seconds() {
							t.Fatal("connected attempt lost its duration or VAAC leg")
						}
					} else if result.SIPCode == 486 {
						outcome = "busy"
					}
					if !result.Successful {
						if p.VoiceApp != nil || val("start_time") != nil || val("end_time") != nil || val("duration_seconds") == nil || val("duration_seconds").GetDoubleValue() != 0 || str("invite_time") != c.Start.Format(time.RFC3339Nano) || str("failure_time") != c.End.Format(time.RFC3339Nano) {
							t.Fatal("failed attempt fabricated connected details or lost attempt times")
						}
						if result.SIPCode == 503 {
							failedApp++
						}
					}
					if outcome == "answered" || outcome == "busy" {
						counts.effective++
					}
					byTrunk[trunk] = counts
					totals[series{"teams.direct_routing.calls", trunk, outcome, fmt.Sprintf("%dxx", result.SIPCode/100)}]++
				} else {
					rows[pstn]++
					kind, route := "user_in", "operator_connect"
					if p.IsServiceNumber {
						pstnApp++
						kind, route = "ucap_in", "calling_plan"
					} else {
						subscriber++
					}
					seconds := c.End.Sub(c.Start).Seconds()
					if row.EventName != "teams.pstn_call" || str("call_type") != kind || str("call_id") != c.ID || val("duration_seconds").GetDoubleValue() != seconds || str("start_time") != c.Start.Format(time.RFC3339Nano) {
						t.Fatalf("PSTN row lost its connected call join: %v", row)
					}
					totals[series{"teams.pstn.calls", kind, route, ""}]++
					totals[series{name: "teams.pstn.minutes"}] += seconds
				}
			}
		}
		if !maps.Equal(summaries, byTrunk) {
			t.Fatalf("trunk summary %v does not reconcile to raw attempts %v", summaries, byTrunk)
		}
		if polled {
			cursor, finished = drained, now
			clear(latest)
			for trunk, counts := range byTrunk {
				latest[trunk] = float64(counts.effective) / float64(counts.attempts)
			}
			for _, collector := range []string{pstn, dr} {
				result := "empty"
				if rows[collector] > 0 {
					result = "success"
				}
				totals[series{"graph2otel.collection.outcomes", collector, result, ""}]++
			}
			for id, c := range source {
				if !c.Start.After(cursor) && !c.End.After(grid) && !released[id] {
					t.Fatal("completed window left a ready report undrained")
				}
			}
		}
		// The shared scheduler prepares versions in both modes. Only the
		// registered Graph collector completes a poll: once at startup and
		// once at the first actual tick of each new five-minute window.
		// The short missed tick is within catch-up, so no source gap is expected.
		if i == 0 && recordVersions != 0 {
			t.Fatal("cold Graph record poll cannot have ready versions")
		}
		if graphRecords && (recordFinished.IsZero() || grid.After(recordFinished.Truncate(5*time.Minute))) {
			result := "empty"
			if recordVersions > 0 {
				result = "success"
			}
			totals[series{"graph2otel.collection.outcomes", records, result, ""}]++
			recordFinished = now
		}
		want := maps.Clone(totals)
		if !recordFinished.IsZero() {
			// Publication readiness is not a drained source-time range.
			want[series{"graph2otel.collection.last_timestamp", records, "", ""}] = float64(recordFinished.Unix())
		}
		if seconds, ok := want[series{name: "teams.pstn.minutes"}]; ok {
			want[series{name: "teams.pstn.minutes"}] = seconds / 60
		}
		for trunk, value := range latest {
			want[series{"teams.direct_routing.network_effectiveness_ratio", trunk, "", ""}] = value
		}
		for _, collector := range []string{pstn, dr} {
			want[series{"graph2otel.collector.watermark_timestamp", collector, "", ""}] = float64(cursor.Unix())
			want[series{"graph2otel.collection.last_timestamp", collector, "", ""}] = float64(finished.Unix())
		}
		got := map[series]float64{}
		for _, m := range pstnWireMetrics(t, batch["/v1/metrics"]) {
			points := m.GetGauge().GetDataPoints()
			switch m.Name {
			case "teams.pstn.calls", "teams.pstn.minutes", "teams.direct_routing.calls", "graph2otel.collection.outcomes":
				sum := m.GetSum()
				if !sum.GetIsMonotonic() || sum.GetAggregationTemporality() != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE {
					t.Fatalf("%s is not a monotonic cumulative sum", m.Name)
				}
				points = sum.DataPoints
			case "teams.direct_routing.network_effectiveness_ratio", "graph2otel.collector.watermark_timestamp", "graph2otel.collection.last_timestamp":
				if m.GetGauge() == nil {
					t.Fatalf("%s is not a gauge", m.Name)
				}
			default:
				if strings.HasPrefix(m.Name, "teams.") {
					t.Fatalf("unexpected Teams metric %s without a call-metrics consumer", m.Name)
				}
				continue
			}
			for _, point := range points {
				str := func(k string) string { return graph2otelString(point.Attributes, k) }
				k := series{name: m.Name}
				switch m.Name {
				case "teams.pstn.calls":
					k.a, k.b = str("call_type"), str("connectivity_type")
				case "teams.direct_routing.calls":
					k.a, k.b, k.c = str("trunk_fqdn"), str("outcome"), str("sip_class")
				case "teams.direct_routing.network_effectiveness_ratio":
					k.a = str("trunk_fqdn")
				case "graph2otel.collection.outcomes":
					k.a, k.b = str("io.m7kni.exporter.collector.name"), str("result")
					if str("ingest_transport") != "graph" {
						t.Fatalf("%s outcome did not use the Graph transport", k.a)
					}
				case "graph2otel.collector.watermark_timestamp", "graph2otel.collection.last_timestamp":
					k.a = str("io.m7kni.exporter.collector.name")
				case "teams.pstn.minutes":
				default:
					continue
				}
				if _, duplicate := got[k]; duplicate || point.TimeUnixNano != uint64(now.UnixNano()) || m.GetSum() != nil && point.StartTimeUnixNano != uint64(start.UnixNano()) {
					t.Fatalf("%+v duplicated or lost sample/cumulative start time", k)
				}
				got[k] = point.GetAsDouble()
			}
		}
		if !maps.Equal(got, want) {
			t.Fatalf("%s native metric snapshot does not reconcile: got %v; want %v", now, got, want)
		}
		// Require an actual intervening export after both report collectors
		// have completed a successful window, with a non-empty DR snapshot.
		if !polled && len(latest) > 0 && got[series{"graph2otel.collection.outcomes", pstn, "success", ""}] > 0 && got[series{"graph2otel.collection.outcomes", dr, "success", ""}] > 0 {
			retainedReportExport = true
		}
	}
	if !retainedReportExport {
		t.Fatal("fixture did not re-export completed report counters and effectiveness between due polls")
	}
	var joined int
	for _, c := range source {
		failed := c.Phone.RoutingResult != nil && !c.Phone.RoutingResult.Successful
		if failed && (versions[c.ID] || recorded[c.ID] || c.Phone.VoiceApp != nil) {
			t.Fatal("failed service attempt published a call record or VAAC leg")
		}
		if !failed && c.End.Before(start.Add(50*time.Minute)) && (!versions[c.ID] || recorded[c.ID] != graphRecords) {
			t.Fatal("mature connected call lost its source version or did not honour the Graph record log mode")
		}
		if released[c.Phone.ReportID] && recorded[c.ID] {
			joined++
		}
	}
	if min(subscriber, pstnApp, directApp, failedApp) == 0 {
		t.Fatal("fixture did not exercise all assigned subscriber/service/failed routes")
	}
	if graphRecords && joined == 0 {
		t.Fatal("fixture did not exercise the native call-record join")
	}
	t.Logf("native reports: %d subscriber, %d PSTN service, %d connected Direct Routing service, %d SIP 503 service; %d call-record joins", subscriber, pstnApp, directApp, failedApp, joined)
}

func pstnWireLogs(t *testing.T, payloads [][]byte) (rows []*logspb.LogRecord) {
	t.Helper()
	for _, raw := range payloads {
		for _, frame := range graph2otelResourceFrames(t, raw) {
			var resource logspb.ResourceLogs
			if err := proto.Unmarshal(frame, &resource); err != nil {
				t.Fatal(err)
			}
			for _, scope := range resource.ScopeLogs {
				rows = append(rows, scope.LogRecords...)
			}
		}
	}
	return rows
}

func pstnWireMetrics(t *testing.T, payloads [][]byte) (metrics []*metricspb.Metric) {
	t.Helper()
	for _, raw := range payloads {
		for _, frame := range graph2otelResourceFrames(t, raw) {
			var resource metricspb.ResourceMetrics
			if err := proto.Unmarshal(frame, &resource); err != nil {
				t.Fatal(err)
			}
			for _, scope := range resource.ScopeMetrics {
				metrics = append(metrics, scope.Metrics...)
			}
		}
	}
	return metrics
}

func pstnWireAttr(attrs []*commonpb.KeyValue, key string) *commonpb.AnyValue {
	for _, attr := range attrs {
		if attr.Key == key {
			return attr.Value
		}
	}
	return nil
}
