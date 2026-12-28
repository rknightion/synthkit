// SPDX-License-Identifier: AGPL-3.0-only

package causal

import (
	"math"
	"time"
)

type concurrencyGroup struct {
	limit   float64
	members []*compiled
}

// publish applies the same admission fraction to each member's locally admissible
// work. This proportional split is a modelling assumption. Use the actual occupancy
// (including failed holds), never a count of calls or an average across functions.
// Both flow gates and demand.from read the previous pass until all members are ready.
func (g *concurrencyGroup) publish() bool {
	total := 0.0
	for _, c := range g.members {
		total += c.pending.st.InUse
	}
	settled := true
	for _, c := range g.members {
		r := c.pending
		st := &r.st
		if total > g.limit && st.InUse > 0 {
			share := g.limit / total
			st.InUse *= share
			st.Capacity = st.InUse
			r.admitted *= share
			r.rejected = r.arrivals - r.admitted
			r.served = r.admitted
			r.failed = r.served * st.FailedShare
			st.ServedRPS = r.served / stepSec
			st.RejectShare = r.rejected / r.arrivals
			st.Utilization = finiteUtil(r.arrivals / r.admitted)
		}
		prev := c.last.st
		if math.Abs(st.RejectShare-prev.RejectShare) > 1e-12 || math.Abs(st.ServedRPS-prev.ServedRPS) > 1e-12*math.Max(1, st.ServedRPS) {
			settled = false
		}
		c.ring[mod(r.k, ringSteps)] = *r
		c.last = *r
	}
	return settled
}

// PeakConcurrency sums simultaneous occupancy across the named resources before
// taking the peak in (from, to]. A caller can round once for a whole account.
func (m *Model) PeakConcurrency(names []string, from, to time.Time) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	peak := 0.0
	for k := max(gridIndex(from)+1, m.last-ringSteps+1); k <= min(gridIndex(to), m.last); k++ {
		total := 0.0
		for _, name := range names {
			if c := m.byName[name]; c != nil {
				r := &c.ring[mod(k, ringSteps)]
				if r.valid && r.k == k {
					total += r.st.InUse
				}
			}
		}
		peak = math.Max(peak, total)
	}
	return peak
}
