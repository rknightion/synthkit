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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	logspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricdata "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

const vaacAnswer = "teams.call_queue.answer_rate"
const vaacAbandon = "teams.call_queue.abandon_rate"

type vaacRateKey struct{ queue, name string }

func TestRegisteredVAACBatchGaugeCadence(t *testing.T) {
	var mu sync.Mutex
	var metrics metricspb.ExportMetricsServiceRequest
	var logs logspb.ExportLogsServiceRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		z, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer z.Close()
		payload, err := io.ReadAll(z)
		if err == nil {
			mu.Lock()
			defer mu.Unlock()
			merge := proto.UnmarshalOptions{Merge: true}
			switch r.URL.Path {
			case "/v1/metrics":
				err = merge.Unmarshal(payload, &metrics)
			case "/v1/logs":
				err = merge.Unmarshal(payload, &logs)
			default:
				http.NotFound(w, r)
				return
			}
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	reg := Catalog()
	r := New(Sinks{OTLPMetrics: otlp.NewMetrics(server.URL, "", "", false), OTLPLogs: otlp.NewLogs(server.URL, "", "", false)}, reg,
		Options{SendShards: 1, SendDrainDeadline: 3 * time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	raw, err := os.ReadFile("../../e2e/fixtures/graph2otel-voice-coverage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// Use the registered fixture source with its collector observer. The
	// second tenant has a faster reader and fewer test arrivals.
	const primary = "cccccccc-cccc-8ccc-cccc-cccccccccccc"
	const sibling = "dddddddd-dddd-8ddd-dddd-dddddddddddd"
	type reader struct {
		interval                              time.Duration
		first, grid, finished                 time.Time
		waiting, published, standing, cleared int
		emptyRuns                             float64
		want                                  map[vaacRateKey]float64
	}
	readers := map[string]*reader{}
	for _, tc := range []struct {
		tenant, name, override string
		interval               time.Duration
	}{
		{primary, "vaac-minute", "", time.Minute},
		{sibling, "vaac-fast", "high_dpm: {metric_interval: 10s}\n", 10 * time.Second},
	} {
		decl := strings.NewReplacer("name: graph2otel-voice-coverage\n", "name: "+tc.name+"\n"+tc.override, primary, tc.tenant,
			"    teams_phone: {enabled: true}", "    selfobs_collectors: {enabled: true}").Replace(string(raw))
		if tc.tenant == sibling {
			// Give this test tenant quiet source windows while its peer stays busy.
			decl = strings.Replace(decl, "offered_inbound_per_busy_hour: 96", "offered_inbound_per_busy_hour: 18", 1)
		}
		bp, err := blueprint.Load([]byte(decl), reg)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.AddBlueprint(bp); err != nil {
			t.Fatal(err)
		}
		readers[tc.tenant] = &reader{interval: tc.interval}
	}
	r.startQueues()
	start := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	r.seedPhases(start)
	var isolated, zeroShares, lateStanding int
	step := func(at time.Time, duplicate, skipped bool) {
		t.Helper()
		for _, bp := range r.blueprintSet() {
			if !duplicate {
				bp.resetBudgetWindow(at)
				if err := r.masterTickOne(t.Context(), bp, at); err != nil {
					t.Fatal(err)
				}
			}
			r.tickBlueprintInstances(t.Context(), bp, at)
		}
		if err := r.Flush(t.Context()); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		mf, lf := metrics.ResourceMetrics, logs.ResourceLogs
		metrics.Reset()
		logs.Reset()
		mu.Unlock()
		if duplicate && (len(mf) != 0 || len(lf) != 0) {
			t.Fatalf("%s: repeated dispatch emitted native frames", at)
		}
		if duplicate {
			return
		}
		ns := uint64(at.UnixNano())
		points := map[string]map[vaacRateKey]float64{}
		finished, emptyRuns := map[string]float64{}, map[string]float64{}
		cumulative := map[string]bool{}
		for _, frame := range mf {
			for _, scope := range frame.ScopeMetrics {
				for _, m := range scope.Metrics {
					switch m.Name {
					case "graph2otel.collection.last_timestamp":
						for _, p := range m.GetGauge().GetDataPoints() {
							a := vaacAttrs(p.Attributes)
							if a["io.m7kni.exporter.collector.name"].GetStringValue() == "teams.voice_apps" {
								finished[a["tenant_id"].GetStringValue()] = p.GetAsDouble()
							}
						}
					case "graph2otel.collection.outcomes":
						for _, p := range m.GetSum().GetDataPoints() {
							a := vaacAttrs(p.Attributes)
							if a["io.m7kni.exporter.collector.name"].GetStringValue() == "teams.voice_apps" && a["result"].GetStringValue() == "empty" {
								emptyRuns[a["tenant_id"].GetStringValue()] = p.GetAsDouble()
							}
						}
					case "teams.auto_attendant.calls", "teams.call_queue.wait_time":
						for _, p := range m.GetSum().GetDataPoints() {
							cumulative[vaacAttrs(p.Attributes)["tenant_id"].GetStringValue()] = true
						}
						for _, p := range m.GetHistogram().GetDataPoints() {
							cumulative[vaacAttrs(p.Attributes)["tenant_id"].GetStringValue()] = true
						}
					case vaacAnswer, vaacAbandon:
						if m.Unit != "1" || len(m.GetGauge().GetDataPoints()) == 0 || scope.GetScope().GetName() != "github.com/rknightion/graph2otel" {
							t.Fatalf("%s: %s missing dimensionless native gauge or scope", at, m.Name)
						}
						for _, p := range m.GetGauge().GetDataPoints() {
							a := vaacAttrs(p.Attributes)
							tenant, queue := a["tenant_id"].GetStringValue(), a["queue"].GetStringValue()
							if readers[tenant] == nil || queue == "" || len(p.Attributes) != 2 || p.TimeUnixNano != ns || p.StartTimeUnixNano != 0 {
								t.Fatalf("%s: bad VAAC rate identity or clock: %v", at, p)
							}
							key := vaacRateKey{queue, m.Name}
							if points[tenant] == nil {
								points[tenant] = map[vaacRateKey]float64{}
							}
							if _, exists := points[tenant][key]; exists {
								t.Fatalf("%s: repeated %s point", at, m.Name)
							}
							value, ok := p.Value.(*metricdata.NumberDataPoint_AsDouble)
							if !ok {
								t.Fatalf("%s: missing double value for %s", at, m.Name)
							}
							points[tenant][key] = value.AsDouble
						}
					}
				}
			}
		}
		batches := map[string]map[vaacRateKey]float64{}
		voiceLogs := map[string]int{}
		for _, frame := range lf {
			for _, scope := range frame.ScopeLogs {
				for _, row := range scope.LogRecords {
					a := vaacAttrs(row.Attributes)
					if a["ingest_transport"].GetStringValue() != "vaac" {
						continue
					}
					tenant := a["tenant_id"].GetStringValue()
					voiceLogs[tenant]++
					if readers[tenant] == nil || row.ObservedTimeUnixNano != ns {
						t.Fatalf("%s: bad VAAC log observation", at)
					}
					if row.EventName != "teams.call_queue_batch" {
						if row.TimeUnixNano > uint64(at.Truncate(5*time.Minute).Add(-15*time.Minute).UnixNano()) {
							t.Fatalf("%s: early VAAC leg (before the source lag)", at)
						}
						continue
					}
					queue, n := a["queue"].GetStringValue(), a["known_result_legs"].GetIntValue()
					if row.TimeUnixNano != ns || queue == "" || n <= 0 {
						t.Fatalf("%s: bad batch clock or known-result fixture batch", at)
					}
					if batches[tenant] == nil {
						batches[tenant] = map[vaacRateKey]float64{}
					}
					for _, ratio := range []struct{ name, field, count string }{
						{vaacAnswer, "answer_share", "answered_legs"}, {vaacAbandon, "abandon_share", "abandoned_legs"},
					} {
						k := vaacRateKey{queue, ratio.name}
						want := float64(a[ratio.count].GetIntValue()) / float64(n)
						value, ok := a[ratio.field].GetValue().(*commonpb.AnyValue_DoubleValue)
						_, repeated := batches[tenant][k]
						if !ok || value.DoubleValue != want || repeated {
							t.Fatalf("%s: wrong or repeated atomic %s share", at, ratio.name)
						}
						batches[tenant][k] = want
						if want == 0 {
							zeroShares++
						}
					}
				}
			}
		}
		for id, q := range readers {
			finish, dispatched := finished[id]
			if q.first.IsZero() && dispatched {
				if at.Sub(start) >= q.interval {
					t.Fatalf("%s: first dispatch missed its %s interval", at, q.interval)
				}
				q.first = at
			}
			if !q.first.IsZero() {
				// One deliberately omitted master tick is caught up at the next
				// invocation, rather than replayed at its old point time.
				wantDispatch := at.Sub(q.first)%q.interval == 0 || (skipped && at.Add(-5*time.Second).Sub(q.first)%q.interval == 0)
				if wantDispatch != dispatched {
					t.Fatalf("%s %s reader: dispatched=%t, want %t", at, q.interval, dispatched, wantDispatch)
				}
			}
			if !dispatched {
				if len(points[id]) != 0 || voiceLogs[id] != 0 || cumulative[id] {
					t.Fatalf("%s: %s VAAC output outside dispatch", at, q.interval)
				}
				continue
			}
			grid := at.Truncate(5 * time.Minute)
			if grid.After(q.grid) {
				q.grid, q.finished = grid, at
				if len(batches[id]) > 0 {
					q.published++
				} else if len(q.want) > 0 && emptyRuns[id] == q.emptyRuns+1 && voiceLogs[id] == 0 {
					q.cleared++
				}
				q.want = batches[id]
			} else {
				if voiceLogs[id] != 0 || cumulative[id] {
					t.Fatalf("%s: %s re-observed batch replayed logs or due-only cumulative instruments", at, q.interval)
				}
				if len(q.want) > 0 {
					q.standing++
					if skipped && at.Sub(q.first)%q.interval != 0 {
						lateStanding++
					}
					for sibling, batch := range batches {
						if sibling != id && len(batch) > 0 {
							isolated++
						}
					}
				} else if q.published == 0 {
					q.waiting++
				}
			}
			q.emptyRuns = emptyRuns[id]
			if finish != float64(q.finished.Unix()) {
				t.Fatalf("%s: %s reader moved the source completion clock", at, q.interval)
			}
			if !maps.Equal(points[id], q.want) {
				t.Fatalf("%s: %s reader has %d native rate points, want %d exact points from the last published batch", at, q.interval, len(points[id]), len(q.want))
			}
		}
	}
	for at := start; !at.After(start.Add(55 * time.Minute)); at = at.Add(5 * time.Second) {
		if at.Sub(start) == 22*time.Minute+15*time.Second {
			continue
		}
		step(at, false, at.Sub(start) == 22*time.Minute+20*time.Second)
		step(at, true, false)
	}
	for _, q := range readers {
		t.Logf("%s: cold quiet=%d nonempty batches=%d standing observations=%d empty replacements=%d", q.interval, q.waiting, q.published, q.standing, q.cleared)
		if q.waiting == 0 || q.published < 2 || q.standing == 0 {
			t.Fatal("fixture did not exercise cold absence, replacement and quiet reads at both dispatch cadences")
		}
	}
	t.Logf("%d quiet reads coincided with a sibling tenant's new nonempty batch; %d measured zero shares", isolated, zeroShares)
	if isolated == 0 || readers[sibling].cleared == 0 || zeroShares == 0 || lateStanding == 0 {
		t.Fatalf("missing witness: isolated=%d cleared=%d zero=%d late=%d", isolated, readers[sibling].cleared, zeroShares, lateStanding)
	}
}

func vaacAttrs(attrs []*commonpb.KeyValue) map[string]*commonpb.AnyValue {
	out := make(map[string]*commonpb.AnyValue, len(attrs))
	for _, a := range attrs {
		out[a.Key] = a.Value
	}
	return out
}
