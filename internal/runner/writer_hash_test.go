// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"testing"

	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/sink/loki"
	"github.com/rknightion/synthkit/internal/sink/promrw"
	"github.com/rknightion/synthkit/internal/sink/queue"
)

// One op writes 5,000 ten-label identities through inventory, optional
// stamping and the real sharded queue. Exclude network and encoding costs.
func BenchmarkWriterToQueue(b *testing.B) {
	metrics := make([]promrw.Series, 5000)
	logs := make([]loki.Stream, len(metrics))
	for i := range metrics {
		labels := map[string]string{
			"instance": strconv.Itoa(i), "job": "api", "cluster": "test", "namespace": "default",
			"source": "app", "service_name": "api", "region": "west", "zone": "a", "method": "GET", "code": "200",
		}
		metrics[i] = promrw.Series{Name: "http_requests_total", Labels: labels}
		logs[i] = loki.Stream{Labels: labels, Lines: []loki.Line{{Body: "request"}}}
	}
	for _, scope := range []struct{ name, label string }{{"substrate", ""}, {"blueprint", "test"}} {
		b.Run("promrw/"+scope.name, func(b *testing.B) {
			q := queue.New(queue.Options{}, func(context.Context, []promrw.Series) error { return nil }, shardSeries, nil)
			w := stampedMetrics{sink: q, label: scope.label, inv: newConstructInv("test", "kind", "name", nil, nil)}
			q.Start()
			defer q.Drain(b.Context())
			for b.Loop() {
				if err := w.Write(b.Context(), metrics); err != nil {
					b.Fatal(err)
				}
			}
			if got := w.inv.snapshot().DistinctSeries; got != int64(len(metrics)) {
				b.Fatalf("inventory counted %d series", got)
			}
		})
		b.Run("loki/"+scope.name, func(b *testing.B) {
			q := queue.New(queue.Options{}, func(context.Context, []loki.Stream) error { return nil }, shardStream, nil)
			w := stampedLogs{sink: q, label: scope.label, inv: newConstructInv("test", "kind", "name", nil, nil)}
			q.Start()
			defer q.Drain(b.Context())
			for b.Loop() {
				if err := w.Write(b.Context(), logs); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestWriterIdentityBoundaries(t *testing.T) {
	// The first two maps have identical NUL-separated bytes. Swapping
	// values also catches hashes that combine keys and values independently.
	labels := []map[string]string{
		{"a": "1\x00b\x002"}, {"a": "1", "b": "2"}, {"a": "2", "b": "1"}, {"a": ""}, nil,
	}
	inv := newConstructInv("test", "kind", "name", nil, nil)
	w := stampedMetrics{sink: &capSink{}, inv: inv}
	metrics := map[uint64]bool{}
	logs := map[uint64]bool{}
	for _, m := range labels {
		s := promrw.Series{Name: "m", Labels: m}
		if err := w.Write(t.Context(), []promrw.Series{s}); err != nil {
			t.Fatal(err)
		}
		metrics[shardSeries(s)] = true
		logs[shardStream(loki.Stream{Labels: m})] = true
	}
	if got := inv.snapshot().DistinctSeries; got != int64(len(labels)) {
		t.Errorf("inventory collapsed distinct label boundaries: got %d, want %d", got, len(labels))
	}
	if len(metrics) != len(labels) || len(logs) != len(labels) {
		t.Errorf("routing collapsed distinct label boundaries: metrics=%d logs=%d want=%d", len(metrics), len(logs), len(labels))
	}
	if shardSeries(promrw.Series{Name: "m"}) == shardSeries(promrw.Series{Name: "n"}) {
		t.Fatal("metric name missing from routing")
	}
	if shardStream(loki.Stream{}) != shardStream(loki.Stream{Labels: map[string]string{}}) {
		t.Fatal("empty stream labels changed routing")
	}
}

func TestWriterQueueOrderAndInventory(t *testing.T) {
	inv := newConstructInv("test", "kind", "name", nil, nil)
	var metrics coretest.MetricCapture
	var logs coretest.LogCapture
	opts := queue.Options{Shards: 4, Capacity: 128}
	mq := queue.New(opts, metrics.Write, shardSeries, nil)
	lq := queue.New(opts, logs.Write, shardStream, nil)
	mw := stampedMetrics{sink: mq, label: "test", inv: inv}
	lw := stampedLogs{sink: lq, label: "test", inv: inv}
	first := map[string]string{"source": "api", "instance": "a"}
	second := map[string]string{"instance": "a", "source": "api"}
	for i, m := range []map[string]string{first, second} {
		if shardStream(loki.Stream{Labels: m}) != shardStream(loki.Stream{Labels: first}) {
			t.Fatal("stream routing depends on label order")
		}
		if err := mw.Write(t.Context(), []promrw.Series{{Name: "m", Labels: m, Value: float64(i)}}); err != nil {
			t.Fatal(err)
		}
		if err := lw.Write(t.Context(), []loki.Stream{{Labels: m, Lines: []loki.Line{{Body: strconv.Itoa(i)}}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := mq.DrainJoined(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := lq.DrainJoined(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := metrics.All()
	if len(got) != 2 || len(logs.Streams) != 2 {
		t.Fatalf("got %d samples and %d streams", len(got), len(logs.Streams))
	}
	want := map[string]string{"source": "api", "instance": "a", "blueprint": "test"}
	for i, s := range got {
		st := logs.Streams[i]
		if s.Value != float64(i) || !maps.Equal(s.Labels, want) || !maps.Equal(st.Labels, want) || len(st.Lines) != 1 || st.Lines[0].Body != strconv.Itoa(i) {
			t.Fatalf("delivery %d: %+v %+v", i, s, st)
		}
	}
	snap := inv.snapshot()
	keys := []string{"instance", "source"}
	if snap.DistinctSeries != 1 || !slices.Equal(snap.MetricLabels, keys) || !slices.Equal(snap.LogLabelKeys, keys) || !slices.Equal(snap.LogSources, []string{"api"}) {
		t.Fatalf("pre-stamp inventory: %+v", snap)
	}
}

func TestWriterInventoryCap(t *testing.T) {
	inv := newConstructInv("test", "kind", "name", nil, nil)
	w := stampedMetrics{sink: &capSink{}, inv: inv, budget: newSeriesBudget(1)}
	// Fill the set without retaining a large batch or hashing 200,000 fixtures.
	for i := range 199_999 {
		inv.sigs[uint64(i)] = struct{}{}
	}
	if err := w.Write(t.Context(), []promrw.Series{{Name: "m"}}); err != nil {
		t.Fatal(err)
	}
	if snap := inv.snapshot(); snap.Capped || snap.DistinctSeries != 200_000 {
		t.Fatalf("last slot was not admitted: %+v", snap)
	}
	if err := w.Write(t.Context(), []promrw.Series{{Name: "n"}, {Name: "n", Labels: map[string]string{"code": "200"}}}); err != nil {
		t.Fatal(err)
	}
	snap := inv.snapshot()
	if !snap.Capped || snap.DistinctSeries != 200_000 || !slices.Equal(snap.MetricNames, []string{"m", "n"}) || !slices.Equal(snap.MetricLabels, []string{"code"}) {
		t.Fatalf("capped inventory lost metadata or exceeded limit: %+v", snap)
	}
}
