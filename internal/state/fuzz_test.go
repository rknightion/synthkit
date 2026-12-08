// SPDX-License-Identifier: AGPL-3.0-only

package state

import (
	"math"
	"strings"
	"testing"
	"time"
)

// FuzzStateObserveAndCollect verifies that State operations (Add, Set, Observe, ObserveNative,
// Collect, CollectHistos, formatLE) never panic on arbitrary names, labels, float inputs, or
// LEStyle values, and preserve histogram structural invariants on valid finite inputs.
func FuzzStateObserveAndCollect(f *testing.F) {
	f.Add("http_requests_total", "prod", 0.05, 1.0, int32(3), uint8(2))
	f.Add("latency_seconds", "staging", 0.0, 250.0, int32(0), uint8(1))
	f.Add("rpc_duration_seconds", "", 1e-6, 1e6, int32(8), uint8(0))
	f.Add("edge_case", "a=b;c=d", -1.0, 0.0, int32(3), uint8(2))
	f.Add("huge", "k", 1e300, 1e-300, int32(3), uint8(2))

	f.Fuzz(func(t *testing.T, name, env string, v1, v2 float64, rawSchema int32, rawStyle uint8) {
		style := LEStyle(rawStyle % 3)
		// Native histogram schemas in Prometheus are bounded to [0, 8] on ingest.
		schema := rawSchema % 9
		if schema < 0 {
			schema = -schema
		}

		st := NewState()
		labels := map[string]string{"env": env}
		bounds := []float64{0.005, 0.01, 0.05, 0.1, 0.5, 1, 5, 10}
		now := time.Unix(1_780_000_000, 0).UTC()

		if !math.IsNaN(v1) && !math.IsInf(v1, 0) {
			st.Add(name+"_counter", labels, math.Abs(v1))
			st.Set(name+"_gauge", labels, v1)
			st.Observe(name+"_hist", labels, bounds, style, v1)
			if v1 >= 0 && v1 < 1e100 {
				st.ObserveNative(name+"_native", labels, schema, v1)
			}
			le := formatLE(v1, style)
			if le == "" {
				t.Fatalf("formatLE(%v, %d) returned empty string", v1, style)
			}
			if style == LEPromV3 && !strings.ContainsAny(le, ".e") {
				t.Fatalf("LEPromV3(%v) = %q lacks decimal or exponent", v1, le)
			}
		}
		if !math.IsNaN(v2) && !math.IsInf(v2, 0) {
			st.Observe(name+"_hist", labels, bounds, style, v2)
			if v2 >= 0 && v2 < 1e100 {
				st.ObserveNative(name+"_native", labels, schema, v2)
			}
		}

		batch := st.Collect(now)
		histos := st.CollectHistos()
		for _, h := range histos {
			var sumBuckets uint64
			for _, c := range h.BucketCounts {
				sumBuckets += c
			}
			if sumBuckets != h.Count {
				t.Fatalf("CollectHistos %q: bucket sum %d != Count %d", h.Name, sumBuckets, h.Count)
			}
		}
		_ = batch
	})
}
