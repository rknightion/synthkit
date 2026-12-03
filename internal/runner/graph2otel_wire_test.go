// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/construct/graph2otel"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

// This test injects a small typed cohort, not a second implementation of the
// production family scheduler. It checks the actual instance, runner and OTLP wire.
func TestGraph2otelPreparedNativeWire(t *testing.T) {
	clock := common.Clock{Interval: 5 * time.Minute, PublicationLag: time.Minute}
	t0 := time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)
	const tenant = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	const scope = "github.com/rknightion/graph2otel"
	type batch struct {
		source time.Time
		total  float64
	}
	prepared := 0
	reg0 := Catalog()
	cr, ok := reg0.Construct(graph2otel.Kind)
	if !ok {
		t.Fatal("catalogue has no graph2otel kind")
	}
	cr.Build = func(cfg any, fx *fixture.Set) (core.Construct, error) {
		bridge := common.NewPrepared(func(_ context.Context, tick *common.Tick) (*batch, error) {
			prepared++
			_, source := clock.EventWindow(tick.Now)
			return &batch{source: source, total: float64(prepared)}, nil
		})
		logs := bridge.Project(func(_ context.Context, tick *common.Tick, b *batch) error {
			// Two families can emit into one domain resource; the different
			// namespace must get its own resource. Startup has no transport.
			for _, event := range []string{"teams.call", "teams.call_participant", "m365.audit"} {
				tick.Emitter.Log(common.TransportGraph, otlp.LogRecord{EventName: event, Time: b.source, Severity: otlp.SeverityInfo})
			}
			if b.total == 1 {
				tick.Emitter.StartupLog(otlp.LogRecord{EventName: "graph2otel.startup", Time: tick.Now, Severity: otlp.SeverityInfo})
			}
			return nil
		})
		metrics := bridge.Project(func(_ context.Context, tick *common.Tick, b *batch) error {
			tick.Emitter.Metric(otlp.Metric{Name: "teams.calls", Kind: otlp.MetricSum, Unit: "{call}", Monotonic: true,
				Numbers: []otlp.NumberPoint{{Time: tick.Now, Start: t0.Add(-clock.Interval), Value: b.total}},
			})
			return nil
		})
		families := []common.Family{{Signals: []core.SignalClass{core.OTLPLogs}, Emit: logs}, {Signals: []core.SignalClass{core.OTLPMetrics}, Emit: metrics}}
		return graph2otel.Build(cfg.(*graph2otelConfig).Tenant, fx, families, bridge.Prepare)
	}
	reg := core.NewRegistry()
	reg.RegisterConstruct(cr)
	resolved, err := blueprint.Load([]byte(graph2otelDecl+"    tenant: {id: "+tenant+"}\n"), reg)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	payloads := make(map[string][][]byte)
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
		payloads[r.URL.Path] = append(payloads[r.URL.Path], data)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	r := New(Sinks{OTLPLogs: otlp.NewLogs(srv.URL, "", "", false), OTLPMetrics: otlp.NewMetrics(srv.URL, "", "", false)}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	if err := r.AddBlueprint(resolved); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if err := r.RunOnce(context.Background(), t0.Add(time.Duration(i)*clock.Interval)); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if prepared != 2 || len(payloads["/v1/logs"]) != 2 || len(payloads["/v1/metrics"]) != 2 || len(payloads) != 2 {
		t.Fatalf("prepare=%d, log exports=%d, metrics exports=%d", prepared, len(payloads["/v1/logs"]), len(payloads["/v1/metrics"]))
	}
	for i := range 2 {
		now := t0.Add(time.Duration(i) * clock.Interval)
		_, source := clock.EventWindow(now)
		domains := map[string]int{"m365": 1, "teams": 2}
		if i == 0 {
			domains["graph2otel"] = 1
		}
		for _, data := range graph2otelResourceFrames(t, payloads["/v1/logs"][i]) {
			var rl logspb.ResourceLogs
			if err := proto.Unmarshal(data, &rl); err != nil {
				t.Fatal(err)
			}
			attrs := rl.GetResource().GetAttributes()
			domain := graph2otelString(attrs, "graph2otel.event_domain")
			scopes := rl.GetScopeLogs()
			if len(attrs) != 2 || graph2otelString(attrs, "service.name") != "graph2otel" || len(scopes) != 1 || scopes[0].GetScope().GetName() != scope || domains[domain] == 0 || len(scopes[0].GetLogRecords()) != domains[domain] {
				t.Fatalf("domain %q resource or grouping mismatch: %v", domain, &rl)
			}
			delete(domains, domain)
			for _, record := range scopes[0].GetLogRecords() {
				attrs := record.GetAttributes()
				wantEventTime, transport, wantAttrs := source, "graph", 2
				if domain == "graph2otel" {
					wantEventTime, transport, wantAttrs = now, "", 1
				}
				if len(attrs) != wantAttrs || graph2otelString(attrs, "tenant_id") != tenant || graph2otelString(attrs, "ingest_transport") != transport || record.GetTimeUnixNano() != uint64(wantEventTime.UnixNano()) || record.GetObservedTimeUnixNano() != uint64(now.UnixNano()) {
					t.Fatalf("wrong time, stamp or event-name placement: %v", record)
				}
				switch record.GetEventName() {
				case "teams.call", "teams.call_participant", "m365.audit", "graph2otel.startup":
				default:
					t.Fatalf("missing or unexpected native event_name field: %v", record)
				}
			}
		}
		if len(domains) != 0 {
			t.Fatalf("missing log domains %v", domains)
		}
		frames := graph2otelResourceFrames(t, payloads["/v1/metrics"][i])
		if len(frames) != 1 {
			t.Fatalf("metrics resource blocks = %d", len(frames))
		}
		var rm metricspb.ResourceMetrics
		if err := proto.Unmarshal(frames[0], &rm); err != nil {
			t.Fatal(err)
		}
		attrs, scopes := rm.GetResource().GetAttributes(), rm.GetScopeMetrics()
		if len(attrs) != 1 || graph2otelString(attrs, "service.name") != "graph2otel" || len(scopes) != 1 || scopes[0].GetScope().GetName() != scope || len(scopes[0].GetMetrics()) != 1 {
			t.Fatalf("metrics resource mismatch: %v", &rm)
		}
		m := scopes[0].GetMetrics()[0]
		sum := m.GetSum()
		points := sum.GetDataPoints()
		if m.GetName() != "teams.calls" || !sum.GetIsMonotonic() || sum.GetAggregationTemporality() != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE || len(points) != 1 {
			t.Fatalf("not a native cumulative sum: %v", m)
		}
		point := points[0]
		if point.GetAsDouble() != float64(i+1) || point.GetStartTimeUnixNano() != uint64(t0.Add(-clock.Interval).UnixNano()) || point.GetTimeUnixNano() != uint64(now.UnixNano()) || graph2otelString(point.GetAttributes(), "tenant_id") != tenant {
			t.Fatalf("point did not share the prepared cohort and retain cumulative time: %v", point)
		}
	}
}

func graph2otelResourceFrames(t *testing.T, data []byte) (frames [][]byte) {
	t.Helper()
	for len(data) != 0 {
		num, kind, tag := protowire.ConsumeTag(data)
		if tag < 0 || num != 1 || kind != protowire.BytesType {
			t.Fatal(fmt.Errorf("expected Resource field: number=%d kind=%d length=%d", num, kind, tag))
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

func graph2otelString(attrs []*commonpb.KeyValue, key string) string {
	for _, attr := range attrs {
		if attr.GetKey() == key {
			return attr.GetValue().GetStringValue()
		}
	}
	return ""
}
