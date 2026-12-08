// SPDX-License-Identifier: AGPL-3.0-only

package shape

import (
	"math"
	"testing"
	"time"

	"pgregory.net/rapid"
)

var rapidTimezones = []string{
	"",
	"UTC",
	"Europe/Zurich",
	"America/New_York",
	"Asia/Tokyo",
}

// TestRapidShapeDeterminism pins the I12 determinism contract: two freshly constructed Engines
// with identical inputs emit bit-identical sequences of Factor, BusinessFactor, Noise, Float64,
// IntN, Wander, and Spread draws.
func TestRapidShapeDeterminism(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		tz := rapid.SampledFrom(rapidTimezones).Draw(t, "tz")
		vol := rapid.Float64Range(-10, 150).Draw(t, "vol")
		weight := rapid.Float64Range(0, 10).Draw(t, "weight")
		nonProd := rapid.Bool().Draw(t, "nonProd")
		jitter := rapid.Float64Range(0, 0.5).Draw(t, "jitter")
		nSteps := rapid.IntRange(1, 16).Draw(t, "nSteps")
		baseUnix := rapid.Int64Range(1_700_000_000, 1_900_000_000).Draw(t, "baseUnix")
		stepSec := rapid.Int64Range(1, 7200).Draw(t, "stepSec")
		key := rapid.StringMatching(`[a-z][a-z0-9_-]{0,15}`).Draw(t, "key")

		e1 := New(tz, nil)
		e2 := New(tz, nil)
		e1.SetVolumeMultiplier(vol)
		e2.SetVolumeMultiplier(vol)

		for i := range nSteps {
			now := time.Unix(baseUnix+int64(i)*stepSec, 0).UTC()
			if g1, g2 := e1.Factor(now, weight, nonProd), e2.Factor(now, weight, nonProd); g1 != g2 {
				t.Fatalf("step %d Factor diverged: %v vs %v", i, g1, g2)
			}
			if g1, g2 := e1.BusinessFactor(now), e2.BusinessFactor(now); g1 != g2 {
				t.Fatalf("step %d BusinessFactor diverged: %v vs %v", i, g1, g2)
			}
			if g1, g2 := e1.Noise(jitter), e2.Noise(jitter); g1 != g2 {
				t.Fatalf("step %d Noise diverged: %v vs %v", i, g1, g2)
			}
			if g1, g2 := e1.Float64(), e2.Float64(); g1 != g2 {
				t.Fatalf("step %d Float64 diverged: %v vs %v", i, g1, g2)
			}
			if g1, g2 := e1.IntN(100), e2.IntN(100); g1 != g2 {
				t.Fatalf("step %d IntN diverged: %d vs %d", i, g1, g2)
			}
			if g1, g2 := e1.Wander(key, now, 0.2), e2.Wander(key, now, 0.2); g1 != g2 {
				t.Fatalf("step %d Wander diverged: %v vs %v", i, g1, g2)
			}
			if g1, g2 := e1.Spread(key, 0.2), e2.Spread(key, 0.2); g1 != g2 {
				t.Fatalf("step %d Spread diverged: %v vs %v", i, g1, g2)
			}
		}
	})
}

// TestRapidShapeBounds verifies volume clamping, explicit-zero pause, finite non-negative
// multipliers, and monotonic max-union intensity semantics for LiveFailure overlays.
func TestRapidShapeBounds(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		tz := rapid.SampledFrom(rapidTimezones).Draw(t, "tz")
		rawVol := rapid.Float64Range(-50, 200).Draw(t, "rawVol")
		weight := rapid.Float64Range(0, 10).Draw(t, "weight")
		nonProd := rapid.Bool().Draw(t, "nonProd")
		ts := rapid.Int64Range(1_700_000_000, 1_900_000_000).Draw(t, "ts")
		now := time.Unix(ts, 0).UTC()

		eng := New(tz, nil)
		// Default volume before any SetVolumeMultiplier must be 1.0 and unpaused.
		if got := eng.VolumeMultiplier(); got != 1.0 || eng.Paused() {
			t.Fatalf("default VolumeMultiplier=%v Paused=%v, want 1.0/false", got, eng.Paused())
		}

		eng.SetVolumeMultiplier(rawVol)
		vol := eng.VolumeMultiplier()
		if vol < 0 || vol > 100 {
			t.Fatalf("VolumeMultiplier(%v) = %v out of [0, 100]", rawVol, vol)
		}
		if rawVol <= 0 {
			if !eng.Paused() || vol != 0 {
				t.Fatalf("rawVol=%v: Paused=%v vol=%v, want true/0", rawVol, eng.Paused(), vol)
			}
			if got := eng.Factor(now, weight, nonProd); got != 0 {
				t.Fatalf("paused Factor = %v, want 0", got)
			}
			if got := eng.BusinessFactor(now); got != 0 {
				t.Fatalf("paused BusinessFactor = %v, want 0", got)
			}
		}

		bf := eng.BusinessFactor(now)
		fac := eng.Factor(now, weight, nonProd)
		if math.IsNaN(bf) || math.IsInf(bf, 0) || bf < 0 {
			t.Fatalf("BusinessFactor = %v, want finite >= 0", bf)
		}
		if math.IsNaN(fac) || math.IsInf(fac, 0) || fac < 0 {
			t.Fatalf("Factor = %v, want finite >= 0", fac)
		}

		// Live failure union: intensity must equal the max matching enabled clamped intensity in [0,1].
		nLive := rapid.IntRange(0, 6).Draw(t, "nLive")
		live := make([]LiveFailure, nLive)
		scopes := []string{"", "prod", "staging", "svc:api"}
		callerScope := rapid.SampledFrom(scopes).Draw(t, "callerScope")
		wantMax := 0.0
		wantActive := false
		for i := range nLive {
			lf := LiveFailure{
				Enabled:   rapid.Bool().Draw(t, "enabled"),
				Intensity: rapid.Float64Range(-0.5, 2.0).Draw(t, "intensity"),
				Scope:     rapid.SampledFrom(scopes).Draw(t, "scope"),
			}
			live[i] = lf
			if lf.Enabled && scopeMatch(lf.Scope, callerScope) {
				wantActive = true
				if clamped := clamp01(lf.Intensity); clamped > wantMax {
					wantMax = clamped
				}
			}
		}
		eng.Live = func(mode string) []LiveFailure {
			if mode == "latency_spike" {
				return live
			}
			return nil
		}
		active, gotIntensity := eng.Eval(now, "latency_spike", callerScope)
		if gotIntensity < 0 || gotIntensity > 1 || math.IsNaN(gotIntensity) {
			t.Fatalf("Eval intensity = %v out of [0,1]", gotIntensity)
		}
		if active != wantActive || gotIntensity != wantMax {
			t.Fatalf("Eval = (%v, %v), want (%v, %v)", active, gotIntensity, wantActive, wantMax)
		}
	})
}
