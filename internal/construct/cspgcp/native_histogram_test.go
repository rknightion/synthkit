// SPDX-License-Identifier: AGPL-3.0-only

package cspgcp

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"github.com/rknightion/synthkit/internal/state"
)

type histogramCapture struct{ resources []otlp.MetricResource }

func (c *histogramCapture) Write(_ context.Context, resources []otlp.MetricResource) error {
	c.resources = append(c.resources, resources...)
	return nil
}

func TestNativeHistogramDeltaBuckets(t *testing.T) {
	const scrape = "stackdriver_pubsub_subscription_pubsub_googleapis_com_subscription_push_request_latencies"
	const native = "pubsub.googleapis.com/subscription/push_request_latencies"
	c := &Construct{st: state.NewState(), otlpState: newNativeOTLPState()}
	bounds := []float64{1, 2} // milliseconds
	now := time.Unix(0, 0)
	for i, n := range []uint64{1, 2, 3, 0, 1} {
		tick := i + 1
		if tick == 5 {
			// Restart the source after an idle interval, retaining the receiver's baseline.
			c.st = state.NewState()
		}
		want := map[string][]uint64{
			"ack":  {n, 2 * n, n},
			"nack": {0, n, 0},
		}
		for code, buckets := range want {
			labels := map[string]string{"subscription_id": "events", "response_code": code}
			for j, weight := range buckets {
				c.st.ObserveWeighted(scrape, labels, bounds, state.LEPromV3, float64(j+1), weight)
			}
		}
		capture := &histogramCapture{}
		now = now.Add(time.Minute)
		if err := c.writeNativeMetrics(t.Context(), now, &core.World{OTLPMetrics: capture}); err != nil {
			t.Fatal(err)
		}
		if len(capture.resources) != 1 || capture.resources[0].Attrs["subscription_id"] != "events" || len(capture.resources[0].Metrics) != 1 {
			t.Fatalf("tick %d: unexpected resources %+v", tick, capture.resources)
		}
		m := capture.resources[0].Metrics[0]
		if m.Name != native || m.Unit != "us" || m.Temporality != otlp.TemporalityDelta {
			t.Fatalf("tick %d: unexpected metric %+v", tick, m)
		}
		for _, point := range m.Histograms {
			code, _ := point.Attrs["response_code"].(string)
			buckets, ok := want[code]
			if !ok {
				t.Fatalf("tick %d: unexpected response code %q", tick, code)
			}
			delete(want, code)
			var total uint64
			for _, count := range point.BucketCounts {
				total += count
			}
			if total != point.Count {
				t.Fatalf("tick %d: bucket total %d differs from count %d for %s", tick, total, point.Count, code)
			}
			if !slices.Equal(point.BucketCounts, buckets) || !slices.Equal(point.Bounds, []float64{1000, 2000}) ||
				point.Sum != float64(buckets[0]+2*buckets[1]+3*buckets[2])*1000 {
				t.Fatalf("tick %d: got %+v, want buckets %v at [1000 2000] us", tick, point, buckets)
			}
		}
		if len(want) != 0 {
			t.Fatalf("tick %d: missing points %v", tick, want)
		}
		for _, snapshot := range c.otlpState.histogramPrev {
			if !slices.Equal(snapshot.bounds, []float64{1, 2}) {
				t.Errorf("tick %d: cached bounds %v, want [1 2] ms", tick, snapshot.bounds)
			}
		}
	}
}
