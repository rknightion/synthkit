// SPDX-License-Identifier: AGPL-3.0-only

package teamspstn

import (
	"testing"
	"time"
)

type testWindowRow struct {
	reportTimes
	id string
}

func TestReportWindowReleasesLateRowsOnce(t *testing.T) {
	start := time.Date(2026, 1, 12, 14, 0, 0, 0, time.UTC)
	w := reportWindow[testWindowRow]{pending: []testWindowRow{
		{reportTimes{start, start.Add(21 * time.Minute)}, "late"},
		{reportTimes{start, start.Add(time.Minute)}, "boundary"},
	}}
	check := func(elapsed time.Duration, wantPoll bool, wantID string) {
		t.Helper()
		rows, scan := w.collect(start.Add(elapsed))
		if polled := !scan.to.IsZero(); polled != wantPoll {
			t.Fatalf("at %s: polled %t, want %t", elapsed, polled, wantPoll)
		}
		if wantID == "" {
			if len(rows) != 0 {
				t.Fatalf("at %s: unexpected rows: %+v", elapsed, rows)
			}
		} else if len(rows) != 1 || rows[0].id != wantID || !rows[0].SourceTime().Equal(start) {
			t.Fatalf("at %s: rows %+v, want %s at original source time", elapsed, rows, wantID)
		}
	}
	check(14*time.Minute, true, "")
	check(15*time.Minute, true, "boundary")
	check(20*time.Minute, true, "")
	check(21*time.Minute, false, "")
	check(25*time.Minute, true, "late")
	check(30*time.Minute, true, "")
}

func TestReportWindowPinnedLowerBounds(t *testing.T) {
	start := time.Date(2026, 1, 12, 14, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		before time.Duration
		warm   bool
		from   time.Time
	}{
		{"cold_overlap", 0, false, start.Add(-15*time.Minute - 24*time.Hour)},
		{"overlap_behind_previous_cursor", 6 * time.Minute, true, start.Add(-15*time.Minute - 24*time.Hour)},
		{"source_horizon_after_gap", 8*24*time.Hour + time.Minute, true, start.Add(8*24*time.Hour + time.Minute - 165*time.Hour)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var w reportWindow[testWindowRow]
			if tc.warm {
				w.collect(start)
			}
			w.pending = []testWindowRow{
				{reportTimes{tc.from.Add(-time.Nanosecond), tc.from}, "out_of_range"},
				{reportTimes{tc.from, tc.from}, "lower_bound"},
			}
			now := start.Add(tc.before)
			rows, scan := w.collect(now)
			if scan.to.IsZero() || len(rows) != 1 || rows[0].id != "lower_bound" {
				t.Fatalf("at %s: want exactly the inclusive lower-bound row %s, got %+v (polled %t)", now, tc.from, rows, !scan.to.IsZero())
			}
			if again, scan := w.collect(now.Add(5 * time.Minute)); scan.to.IsZero() || len(again) != 0 {
				t.Fatalf("next due poll replayed consumed rows: %+v (polled %t)", again, !scan.to.IsZero())
			}
		})
	}
}
