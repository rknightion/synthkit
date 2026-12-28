// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"compress/gzip"
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/pushhook"
	"github.com/rknightion/synthkit/internal/semconv"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"github.com/rknightion/synthkit/internal/sink/promrw"
	pyroscope "github.com/rknightion/synthkit/internal/sink/pyroscope"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func TestStampedMetricsDerivesProducerFromSeriesJob(t *testing.T) {
	var got []promrw.Series
	w := &stampedMetrics{
		sink:     metricWriterFunc(func(_ context.Context, batch []promrw.Series) error { got = batch; return nil }),
		producer: producerPromRW,
		budget:   newSeriesBudget(0),
	}
	input := []promrw.Series{{Name: "up", Labels: map[string]string{"job": "integrations/kubernetes/kubelet"}}}
	if err := w.Write(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if got[0].Producer != "promrw/integrations/kubernetes/kubelet" {
		t.Fatalf("producer=%q, want composite transport/job identity", got[0].Producer)
	}
	if input[0].Producer != "" {
		t.Fatalf("source series producer=%q, want clone-before-stamp", input[0].Producer)
	}
}

func TestStampedMetricsKeepsTransportProducerWhenJobIsAbsent(t *testing.T) {
	var got []promrw.Series
	w := &stampedMetrics{
		sink:     metricWriterFunc(func(_ context.Context, batch []promrw.Series) error { got = batch; return nil }),
		producer: producerPromRW,
		budget:   newSeriesBudget(0),
	}
	if err := w.Write(context.Background(), []promrw.Series{{Name: "up", Labels: map[string]string{"cluster": "test"}}}); err != nil {
		t.Fatal(err)
	}
	if got[0].Producer != producerPromRW {
		t.Fatalf("producer=%q, want transport-only identity %q", got[0].Producer, producerPromRW)
	}
}

// captureProfileSink implements core.PyroscopeWriter and captures the last Write call.
type captureProfileSink struct {
	last []pyroscope.Series
}

func (c *captureProfileSink) Write(_ context.Context, series []pyroscope.Series) error {
	c.last = series
	return nil
}

// hasProfLabel reports whether any series in the batch has a label with the given key and value.
func hasProfLabel(series []pyroscope.Series, key, value string) bool {
	for _, s := range series {
		for _, lp := range s.Labels {
			if lp.Name == key && lp.Value == value {
				return true
			}
		}
	}
	return false
}

// hasProfLabelKey reports whether any series in the batch has a label with the given key
// (regardless of value).
func hasProfLabelKey(series []pyroscope.Series, key string) bool {
	for _, s := range series {
		for _, lp := range s.Labels {
			if lp.Name == key {
				return true
			}
		}
	}
	return false
}

func TestStampedProfiles(t *testing.T) {
	// ScopeBlueprint: label must be stamped.
	cap := &captureProfileSink{}
	input := []pyroscope.Series{{Labels: []pyroscope.LabelPair{{Name: "service_name", Value: "x"}}}}
	if err := (&stampedProfiles{sink: cap, label: "acme"}).Write(context.Background(), input); err != nil {
		t.Fatalf("Write error: %v", err)
	}
	if !hasProfLabel(cap.last, BlueprintLabel, "acme") {
		t.Fatal("blueprint must be stamped for ScopeBlueprint")
	}

	// Verify clone-before-stamp: original input labels slice must not be mutated.
	if len(input[0].Labels) != 1 {
		t.Fatalf("original labels slice was mutated (len=%d, want 1)", len(input[0].Labels))
	}

	// ScopeSubstrate (label=""): blueprint label must NOT be stamped.
	cap.last = nil
	if err := (&stampedProfiles{sink: cap, label: ""}).Write(context.Background(), input); err != nil {
		t.Fatalf("Write error: %v", err)
	}
	if hasProfLabelKey(cap.last, BlueprintLabel) {
		t.Fatal("substrate must NOT stamp blueprint label")
	}
}

func TestStampedTracesPreserveInstrumentationScopeOnWire(t *testing.T) {
	const service, spanName = "test-service", "GET /"
	scope := otlp.Scope{Name: "test.instrumentation", Version: "1.2.3"}
	resources := func() []otlp.Resource {
		return []otlp.Resource{{
			Attrs: map[string]any{semconv.AttrServiceName: service},
			Scope: scope,
			Spans: []otlp.Span{{
				Name: spanName, TraceID: "0123456789abcdef0123456789abcdef", SpanID: "0123456789abcdef",
				Kind: otlp.KindServer, Start: time.Unix(1, 0), End: time.Unix(2, 0),
			}},
		}}
	}
	for _, tc := range []struct {
		name  string
		label string
	}{
		{name: "blueprint", label: "test-blueprint"},
		{name: "substrate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := make(chan []byte, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/traces" {
					t.Errorf("unexpected trace export request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				reader, err := gzip.NewReader(r.Body)
				if err != nil {
					t.Errorf("open trace export gzip body: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				defer reader.Close()
				body, err := io.ReadAll(reader)
				if err != nil {
					t.Errorf("read trace export gzip body: %v", err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				select {
				case payload <- body:
				default:
					t.Error("received multiple trace exports")
				}
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			writer := &stampedTraces{sink: otlp.New(srv.URL, "", "", false), label: tc.label}
			input := resources()
			if err := writer.Write(t.Context(), input); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(input, resources()) {
				t.Errorf("trace writer mutated caller resources: %+v", input)
			}

			// TracesData and ExportTraceServiceRequest both carry ResourceSpans in field 1.
			var exported tracepb.TracesData
			select {
			case body := <-payload:
				if err := proto.Unmarshal(body, &exported); err != nil {
					t.Fatalf("decode trace export: %v", err)
				}
			default:
				t.Fatal("received no trace export")
			}
			blocks := exported.GetResourceSpans()
			if len(blocks) != 1 {
				t.Fatalf("wire resource blocks = %d, want 1", len(blocks))
			}
			attrs := map[string]string{}
			for _, attr := range blocks[0].GetResource().GetAttributes() {
				attrs[attr.GetKey()] = attr.GetValue().GetStringValue()
			}
			wantAttrs := map[string]string{semconv.AttrServiceName: service}
			if tc.label != "" {
				wantAttrs["blueprint"] = tc.label
			}
			if !maps.Equal(attrs, wantAttrs) {
				t.Errorf("wire resource attributes = %v, want %v", attrs, wantAttrs)
			}
			scopes := blocks[0].GetScopeSpans()
			if len(scopes) != 1 {
				t.Fatalf("wire scope blocks = %d, want 1", len(scopes))
			}
			if spans := scopes[0].GetSpans(); len(spans) != 1 || spans[0].GetName() != spanName {
				t.Errorf("wire spans = %v, want one span named %q", spans, spanName)
			}
			got := scopes[0].GetScope()
			if got.GetName() != scope.Name || got.GetVersion() != scope.Version {
				t.Errorf("wire instrumentation scope = %q version %q, want %q version %q",
					got.GetName(), got.GetVersion(), scope.Name, scope.Version)
			}
		})
	}
}

func TestStampedOTLPMetricsStampsBlueprintAttr(t *testing.T) {
	var got []otlp.MetricResource
	fake := otlpMetricWriterFunc(func(ctx context.Context, rs []otlp.MetricResource) error { got = rs; return nil })
	w := &stampedOTLPMetrics{sink: fake, label: "acme", producer: producerOTLPNative}
	in := []otlp.MetricResource{{Attrs: map[string]any{"service.name": "svc"}}}
	if err := w.Write(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if got[0].Attrs["blueprint"] != "acme" {
		t.Errorf("blueprint attr = %v, want acme", got[0].Attrs["blueprint"])
	}
	if got[0].Producer != producerOTLPNative {
		t.Errorf("producer = %q, want %q", got[0].Producer, producerOTLPNative)
	}
	if _, ok := in[0].Attrs["blueprint"]; ok {
		t.Error("source resource was mutated (must clone before stamp)")
	}
}

func TestStampedOTLPMetricsSubstrateNoStamp(t *testing.T) {
	var got []otlp.MetricResource
	fake := otlpMetricWriterFunc(func(ctx context.Context, rs []otlp.MetricResource) error { got = rs; return nil })
	w := &stampedOTLPMetrics{sink: fake, label: "", producer: producerOTLPNative}
	_ = w.Write(context.Background(), []otlp.MetricResource{{Attrs: map[string]any{"service.name": "svc"}}})
	if _, ok := got[0].Attrs["blueprint"]; ok {
		t.Error("substrate writer must not stamp blueprint")
	}
	if got[0].Producer != producerOTLPNative {
		t.Errorf("producer = %q, want %q", got[0].Producer, producerOTLPNative)
	}
}

func TestStampedMetricsRecordsAllowListSuppressionWithCatalogProducer(t *testing.T) {
	var got MetricSuppression
	w := &stampedMetrics{
		producer: producerPromRW,
		recordSuppression: func(suppression MetricSuppression) {
			got = suppression
		},
	}
	w.RecordMetricSuppression("node_disk_read_bytes_total", "4.5.0", "node-exporter=default")
	want := MetricSuppression{
		Name: "node_disk_read_bytes_total", Producer: producerPromRW,
		AllowListVersion: "4.5.0", AllowListVariant: "node-exporter=default",
	}
	if got != want {
		t.Fatalf("suppression=%+v, want %+v", got, want)
	}
}

func TestShardMetricResourceStableBySvc(t *testing.T) {
	a := otlp.MetricResource{Attrs: map[string]any{"service.name": "svc", "service.namespace": "ns", "blueprint": "bp"}}
	b := otlp.MetricResource{Attrs: map[string]any{"service.name": "svc", "service.namespace": "ns", "blueprint": "bp"}}
	c := otlp.MetricResource{Attrs: map[string]any{"service.name": "other", "service.namespace": "ns", "blueprint": "bp"}}
	if shardMetricResource(a) != shardMetricResource(b) {
		t.Error("same identity must shard identically")
	}
	if shardMetricResource(a) == shardMetricResource(c) {
		t.Error("different service must (almost always) shard differently")
	}
}

// otlpMetricWriterFunc adapts a func to core.OTLPMetricWriter for tests.
type otlpMetricWriterFunc func(context.Context, []otlp.MetricResource) error

func (f otlpMetricWriterFunc) Write(ctx context.Context, rs []otlp.MetricResource) error {
	return f(ctx, rs)
}

func TestSeriesBudgetSharedWithOTLPMetrics(t *testing.T) {
	ctx := t.Context()
	prom := promrw.New("", "", "", true, nil)
	prom.Capture = true
	native := otlp.NewMetrics("", "", "", true)
	native.Capture = true
	points := 0
	native.Observe = func(_ context.Context, event pushhook.Event) { points += event.Items }
	r := New(Sinks{Metrics: prom, OTLPMetrics: native}, core.NewRegistry(), Options{DryRun: true, SendShards: 1})
	r.startQueues()
	defer r.DrainQueues(ctx)

	bp := &bpRuntime{name: "alpha", budget: newSeriesBudget(3)}
	start := time.Unix(1_700_000_000, 0)
	bp.resetBudgetWindow(start)
	world, _ := r.buildWorld(bp, "web_service", "api", []core.SignalClass{core.Metrics, core.OTLPMetrics},
		bp.name, nil, nil, nil, metricProducerSet{promRW: producerPromRW, otlp: producerOTLPNative})
	series := []promrw.Series{{Name: "up", Value: 1, T: start}}
	first := otlp.HistogramPoint{Count: 7, Sum: 3, Bounds: []float64{1}, BucketCounts: []uint64{6, 1}}
	resources := []otlp.MetricResource{
		{Metrics: []otlp.Metric{{Name: "k8s.pod.phase", Kind: otlp.MetricGauge, Numbers: []otlp.NumberPoint{{Value: 1}}}}},
		{
			Attrs:             map[string]any{semconv.AttrServiceName: "api"},
			Scope:             otlp.Scope{Name: "server", Version: "1"},
			ResourceSchemaURL: "https://opentelemetry.io/schemas/1.27.0",
			Metrics: []otlp.Metric{
				{Name: "http.server.request.duration", Kind: otlp.MetricHistogram, Unit: "s",
					Histograms: []otlp.HistogramPoint{first, {Count: 2, BucketCounts: []uint64{2}}}},
				{Name: "http.server.active_requests", Kind: otlp.MetricSum, Numbers: []otlp.NumberPoint{{Value: 2}}},
			},
		},
	}
	if err := world.Metrics.Write(ctx, series); err != nil {
		t.Fatal(err)
	}
	if err := world.OTLPMetrics.Write(ctx, resources); err != nil {
		t.Fatal(err)
	}
	if err := r.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if points != 2 {
		t.Fatalf("OTLP sink received %d points, want 2 after one remote-write sample", points)
	}
	got := native.Captured()
	if len(got) != 2 || len(got[0].Metrics) != 1 || len(got[1].Metrics) != 1 {
		t.Fatalf("want one metric per resource, got %+v", got)
	}
	last := got[1]
	if last.Producer != producerOTLPNative || last.Attrs[BlueprintLabel] != bp.name || last.Attrs[semconv.AttrServiceName] != "api" ||
		last.Scope != resources[1].Scope || last.ResourceSchemaURL != resources[1].ResourceSchemaURL ||
		!reflect.DeepEqual(last.Metrics[0].Histograms, []otlp.HistogramPoint{first}) {
		t.Fatalf("truncation changed the resource or histogram: %+v", last)
	}

	// Reuse the input to catch in-place truncation. OTLP now spends the entire minute.
	bp.resetBudgetWindow(start.Add(time.Minute))
	if err := world.OTLPMetrics.Write(ctx, resources); err != nil {
		t.Fatal(err)
	}
	if err := world.Metrics.Write(ctx, series); err != nil {
		t.Fatal(err)
	}
	if err := world.OTLPMetrics.Write(ctx, resources); err != nil {
		t.Fatal(err)
	}
	if err := r.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if points != 5 || len(native.Captured()) != 4 || len(prom.Captured()) != 1 {
		t.Fatalf("after reset got %d OTLP points in %d resources and %d remote-write samples, want 5, 4 and 1",
			points, len(native.Captured()), len(prom.Captured()))
	}
}
