// SPDX-License-Identifier: AGPL-3.0-only

package causal

import (
	"testing"
	"time"
)

func TestSharedConcurrencyJointDemand(t *testing.T) {
	group := &SharedConcurrency{Group: "regional", Limit: 10}
	idle := 500.0
	a := Resource{Name: "a", Kind: KindConcurrency, Size: 30, HoldMS: 1000, HoldMSIdle: &idle, Demand: &Demand{OffPeakRPS: 2, PeakRPS: 10}, SharedConcurrency: group}
	b := Resource{Name: "b", Kind: KindConcurrency, Size: 30, HoldMS: 500, Demand: constant(10), SharedConcurrency: group}
	down := Resource{Name: "down", Kind: KindQuota, LimitRPS: 100, Demand: &Demand{From: "a"}}
	clk := newClock()
	clk.factor = func(t time.Time) float64 {
		if t.Equal(t0) {
			return 1
		}
		return 0
	}
	for _, s := range []Set{set(a, b, down), set(down, b, a)} {
		s.Loads = []Load{{Resource: "a", Share: 1, Policy: CallPolicy{Retries: 1, RetryOn: []string{RetryThrottle}}}}
		m := mustCompile(t, s)
		m.Advance(at(1), clk)
		x, _ := m.State("a", t0)
		y, _ := m.State("b", t0)
		z, _ := m.State("down", t0)
		// A retries once. At rejection p, the two offers are 10(1+p) and 5.
		// (1-p)(15+10p)=10 gives p=1/2, including the resend on its first grid step.
		if !near(x.Demand, 15) || !near(x.RejectShare, .5) || !near(y.RejectShare, .5) || !near(x.InUse, 7.5) || !near(y.InUse, 2.5) || !near(z.Demand, 7.5) {
			t.Fatalf("joint state a=%+v b=%+v downstream=%+v", x, y, z)
		}
		for _, instant := range []time.Time{at(-1), at(1)} {
			x, _ := m.State("a", instant)
			if x.RejectShare != 0 || x.Demand != 2 || x.InUse != 1 {
				t.Fatalf("off peak %+v", x)
			}
		}
		if peak := m.PeakConcurrency([]string{"a", "b"}, at(-2), at(1)); !near(peak, 10) {
			t.Fatalf("joint peak %v", peak)
		}
	}
}
