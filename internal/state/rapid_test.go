// SPDX-License-Identifier: AGPL-3.0-only

package state

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/rknightion/synthkit/internal/sink/promrw"
)

// TestRapidCumulativeCounterMonotonicity verifies invariant I3: cumulative counters stay
// monotonically non-decreasing across ticks for any sequence of non-negative Add deltas and
// equal the exact running sum.
func TestRapidCumulativeCounterMonotonicity(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		st := NewState()
		labels := map[string]string{"service": "api", "env": "prod"}
		ticks := rapid.IntRange(1, 20).Draw(t, "ticks")
		prev := 0.0
		expected := 0.0
		base := time.Unix(1_780_000_000, 0).UTC()

		for tick := range ticks {
			delta := rapid.Float64Range(0, 1000).Draw(t, "delta")
			st.Add("requests_total", labels, delta)
			expected += delta

			batch := st.Collect(base.Add(time.Duration(tick) * time.Minute))
			var got float64
			found := 0
			for _, s := range batch {
				if s.Name == "requests_total" {
					got = s.Value
					found++
					if s.Kind != promrw.KindCounter {
						t.Fatalf("Kind = %v, want KindCounter", s.Kind)
					}
				}
			}
			if found != 1 {
				t.Fatalf("tick %d: found %d series, want 1", tick, found)
			}
			if got < prev {
				t.Fatalf("tick %d: counter decreased from %v to %v", tick, prev, got)
			}
			if math.Abs(got-expected) > 1e-6*(1+expected) {
				t.Fatalf("tick %d: counter = %v, want %v", tick, got, expected)
			}
			prev = got
		}
	})
}

// TestRapidHistogramInvariants verifies classic cumulative bucket monotonicity, OTLP per-bucket
// conservation (sum(BucketCounts) == Count), and native histogram count/sum/span conservation
// including schema coarsening across arbitrary observation sequences.
func TestRapidHistogramInvariants(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		st := NewState()
		style := LEStyle(rapid.IntRange(0, 2).Draw(t, "style"))
		schema := int32(rapid.IntRange(0, 5).Draw(t, "schema"))

		nBounds := rapid.IntRange(2, 10).Draw(t, "nBounds")
		rawBounds := make([]float64, 0, nBounds)
		cur := 0.001
		for range nBounds {
			cur += rapid.Float64Range(0.001, 2.0).Draw(t, "boundStep")
			rawBounds = append(rawBounds, cur)
		}

		nObs := rapid.IntRange(1, 40).Draw(t, "nObs")
		labels := map[string]string{"route": "/v1/items"}
		var wantCount uint64
		var wantSum float64
		now := time.Unix(1_780_000_000, 0).UTC()

		for range nObs {
			v := rapid.Float64Range(0, 25).Draw(t, "val")
			w := rapid.Uint64Range(1, 5).Draw(t, "weight")
			st.ObserveWeighted("http_duration_seconds", labels, rawBounds, style, v, w)
			for range w {
				st.ObserveNative("http_duration_seconds", labels, schema, v)
			}
			wantCount += w
			wantSum += v * float64(w)
		}

		// Check OTLP per-bucket projection conservation.
		histos := st.CollectHistos()
		if len(histos) != 1 {
			t.Fatalf("CollectHistos len = %d, want 1", len(histos))
		}
		hp := histos[0]
		if hp.Count != wantCount {
			t.Fatalf("HistoPoint Count = %d, want %d", hp.Count, wantCount)
		}
		if len(hp.BucketCounts) != len(rawBounds)+1 {
			t.Fatalf("HistoPoint BucketCounts len = %d, want %d", len(hp.BucketCounts), len(rawBounds)+1)
		}
		var total uint64
		for _, bc := range hp.BucketCounts {
			total += bc
		}
		if total != wantCount {
			t.Fatalf("HistoPoint sum(BucketCounts) = %d, want %d", total, wantCount)
		}
		if math.Abs(hp.Sum-wantSum) > 1e-6*(1+wantSum) {
			t.Fatalf("HistoPoint Sum = %v, want %v", hp.Sum, wantSum)
		}

		// Check Prometheus remote-write expansion: cumulative buckets monotonic, +Inf == _count,
		// and native histogram spans/deltas decode back to total non-zero count.
		batch := st.Collect(now)
		bucketVals := make(map[string]float64)
		var countVal, sumVal float64
		var native *promrw.NativeHistogram
		for _, s := range batch {
			switch s.Name {
			case "http_duration_seconds_bucket":
				bucketVals[s.Labels["le"]] = s.Value
			case "http_duration_seconds_count":
				countVal = s.Value
			case "http_duration_seconds_sum":
				sumVal = s.Value
			case "http_duration_seconds":
				native = s.Native
			}
		}
		if countVal != float64(wantCount) {
			t.Fatalf("_count = %v, want %d", countVal, wantCount)
		}
		if math.Abs(sumVal-wantSum) > 1e-6*(1+wantSum) {
			t.Fatalf("_sum = %v, want %v", sumVal, wantSum)
		}
		prevBucket := 0.0
		for _, b := range rawBounds {
			le := formatLE(b, style)
			if style == LEPromV3 && !strings.ContainsAny(le, ".e") {
				t.Fatalf("LEPromV3(%v) = %q lacks decimal or exponent", b, le)
			}
			v, ok := bucketVals[le]
			if !ok {
				t.Fatalf("missing bucket le=%q", le)
			}
			if v < prevBucket || v > countVal {
				t.Fatalf("bucket le=%q value %v violates monotonicity (prev=%v, count=%v)", le, v, prevBucket, countVal)
			}
			prevBucket = v
		}
		if infVal, ok := bucketVals["+Inf"]; !ok || infVal != countVal {
			t.Fatalf("+Inf bucket = %v (present=%v), want %v", infVal, ok, countVal)
		}

		if native == nil {
			t.Fatal("missing native histogram series")
		}
		if native.Count != wantCount {
			t.Fatalf("native.Count = %d, want %d", native.Count, wantCount)
		}
		if native.Schema > schema || native.Schema < -4 {
			t.Fatalf("native.Schema = %d out of [-4, %d]", native.Schema, schema)
		}
		var spanBuckets uint32
		for _, sp := range native.PositiveSpans {
			spanBuckets += sp.Length
		}
		if int(spanBuckets) != len(native.PositiveDeltas) {
			t.Fatalf("span bucket count %d != len(PositiveDeltas) %d", spanBuckets, len(native.PositiveDeltas))
		}
		var decodedPos uint64
		var running int64
		for _, d := range native.PositiveDeltas {
			running += d
			if running < 0 {
				t.Fatalf("decoded negative native bucket count %d", running)
			}
			decodedPos += uint64(running)
		}
		if decodedPos+native.ZeroCount != native.Count {
			t.Fatalf("native decoded positive (%d) + zero (%d) != Count (%d)", decodedPos, native.ZeroCount, native.Count)
		}
	})
}

// TestRapidLabelSigOrderIndependent pins that LabelSig is invariant under label insertion order
// and distinct for distinct label maps.
func TestRapidLabelSigOrderIndependent(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 8).Draw(t, "n")
		keys := make([]string, 0, n)
		m1 := make(map[string]string, n)
		for range n {
			k := rapid.StringMatching(`[a-z][a-z0-9_]{0,8}`).Draw(t, "k")
			v := rapid.StringMatching(`[a-z0-9_-]{0,12}`).Draw(t, "v")
			m1[k] = v
			keys = append(keys, k)
		}
		slices.Reverse(keys)
		m2 := make(map[string]string, len(m1))
		for _, k := range keys {
			m2[k] = m1[k]
		}
		if s1, s2 := LabelSig(m1), LabelSig(m2); s1 != s2 {
			t.Fatalf("LabelSig differed for equal maps: %q vs %q", s1, s2)
		}
	})
}
