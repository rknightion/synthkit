// SPDX-License-Identifier: AGPL-3.0-only

package ledger

import (
	"fmt"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/rknightion/synthkit/internal/shape"
)

type fixedMinter struct {
	workload string
	count    int
	seq      int
}

func (m *fixedMinter) Workload() string { return m.workload }

func (m *fixedMinter) Mint(now time.Time, _ float64, _ *shape.Engine) []*Request {
	out := make([]*Request, m.count)
	for i := range m.count {
		m.seq++
		out[i] = &Request{
			Correlation: Correlation{
				TraceID: fmt.Sprintf("%s-trace-%06d", m.workload, m.seq),
				SpanID:  fmt.Sprintf("%016x", m.seq),
			},
			Workload: m.workload,
			Env:      "prod",
			Start:    now,
			Duration: 25 * time.Millisecond,
		}
	}
	return out
}

// TestRapidLedgerBoundsAndRollup pins the ledger's core contracts:
//   - Len() never exceeds the configured retention cap.
//   - Active(now, window) returns only requests with Start in (now-window, now].
//   - RenderOffset is deterministic per TraceID and strictly in [0, RenderJitterWindow).
//   - WindowStats reports the exact cap-independent count over minute-aligned windows
//     even when the ring has been cap-trimmed far below total minted volume.
func TestRapidLedgerBoundsAndRollup(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		capSize := rapid.IntRange(1, 50).Draw(t, "cap")
		retainMin := rapid.IntRange(2, 30).Draw(t, "retainMin")
		retain := time.Duration(retainMin) * time.Minute
		eng := shape.New("UTC", nil)
		l := New(eng, capSize, retain)

		m1 := &fixedMinter{workload: "svc-a"}
		m2 := &fixedMinter{workload: "svc-b"}
		l.AddMinter(m1)
		l.AddMinter(m2)

		// Anchor at a whole minute boundary so minute-bucket rollup assertions are exact.
		cur := time.Unix(1_780_000_020, 0).UTC().Truncate(time.Minute)
		nTicks := rapid.IntRange(1, 25).Draw(t, "nTicks")

		type mintedRecord struct {
			at       time.Time
			workload string
			count    int
		}
		var history []mintedRecord
		offsets := map[string]time.Duration{}

		for range nTicks {
			stepSec := rapid.IntRange(5, 120).Draw(t, "stepSec")
			cur = cur.Add(time.Duration(stepSec) * time.Second)
			m1.count = rapid.IntRange(0, 12).Draw(t, "c1")
			m2.count = rapid.IntRange(0, 12).Draw(t, "c2")

			batch := l.Mint(cur)
			if len(batch) != m1.count+m2.count {
				t.Fatalf("Mint returned %d requests, want %d", len(batch), m1.count+m2.count)
			}
			if m1.count > 0 {
				history = append(history, mintedRecord{at: cur, workload: m1.workload, count: m1.count})
			}
			if m2.count > 0 {
				history = append(history, mintedRecord{at: cur, workload: m2.workload, count: m2.count})
			}

			for _, r := range batch {
				if r.RenderOffset < 0 || r.RenderOffset >= RenderJitterWindow {
					t.Fatalf("RenderOffset=%v out of [0, %v)", r.RenderOffset, RenderJitterWindow)
				}
				if prev, ok := offsets[r.TraceID]; ok && prev != r.RenderOffset {
					t.Fatalf("RenderOffset not deterministic for %q: %v vs %v", r.TraceID, prev, r.RenderOffset)
				}
				offsets[r.TraceID] = r.RenderOffset
				// RenderStart must backdate trace completion to <= Start.
				if end := r.RenderStart().Add(r.Duration); end.After(r.Start) {
					t.Fatalf("trace end %v after Start %v", end, r.Start)
				}
			}

			if l.Len() > capSize {
				t.Fatalf("Len()=%d exceeded cap=%d", l.Len(), capSize)
			}

			winSec := rapid.IntRange(1, int(retain/time.Second)).Draw(t, "winSec")
			win := time.Duration(winSec) * time.Second
			from := cur.Add(-win)
			for _, r := range l.Active(cur, win) {
				if !r.Start.After(from) || r.Start.After(cur) {
					t.Fatalf("Active(%v, %v) returned Start=%v outside (%v, %v]", cur, win, r.Start, from, cur)
				}
			}
		}

		// Verify WindowStats agrees exactly with minute-bucketed history within retain,
		// regardless of ring cap-trimming.
		statsWinMin := rapid.IntRange(1, retainMin-1).Draw(t, "statsWinMin")
		statsWin := time.Duration(statsWinMin) * time.Minute
		got := l.WindowStats(cur, statsWin)

		nowMin := cur.Unix() / 60
		fromMin := cur.Add(-statsWin).Unix() / 60
		wantCount := 0
		wantWorkloads := map[string]struct{}{}
		for _, rec := range history {
			recMin := rec.at.Unix() / 60
			if recMin >= fromMin && recMin <= nowMin {
				wantCount += rec.count
				wantWorkloads[rec.workload] = struct{}{}
			}
		}
		if got.Count != wantCount {
			t.Fatalf("WindowStats(%v).Count = %d, want %d (ring Len=%d, cap=%d)", statsWin, got.Count, wantCount, l.Len(), capSize)
		}
		if len(got.Workloads) != len(wantWorkloads) {
			t.Fatalf("WindowStats(%v).Workloads = %v, want %d distinct workloads", statsWin, got.Workloads, len(wantWorkloads))
		}
	})
}
