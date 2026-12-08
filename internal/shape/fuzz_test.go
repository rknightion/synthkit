// SPDX-License-Identifier: AGPL-3.0-only

package shape

import (
	"math"
	"testing"
	"time"
)

// FuzzParseIncidentSchedule verifies that shape.New never panics on arbitrary timezone or
// incident-schedule strings and that Factor, BusinessFactor, and Eval stay finite and within
// their documented bounds across arbitrary timestamps.
func FuzzParseIncidentSchedule(f *testing.F) {
	seeds := []struct {
		tz  string
		raw string
		ts  int64
	}{
		{"", "", 1_780_000_000},
		{"UTC", "latency_spike@2026-06-22T14:00:00Z/20m", 1_782_137_000},
		{"Europe/Zurich", "error_burst@2026-06-22T15:00/45m#0.7@prod", 1_782_141_000},
		{"America/New_York", "db_slow@09:00/30m#0.5@svc:checkout", 1_782_133_500},
		{"Asia/Tokyo", "cpu_spike@every1h/10m#1.5@cluster:eks", 1_782_136_900},
		{"Invalid/Zone", "bad_entry_without_at", 0},
		{"UTC", "mode@2026-06-22T14:00:00Z/-5m#NaN@scope", -1_000},
		{"UTC", "mode@25:99/48h#inf@", 1_782_137_000},
		{"UTC", "mode@every0s/0s#-1.0", 1_782_137_000},
		{"UTC", "   @/@#@  ", 1_782_137_000},
	}
	for _, s := range seeds {
		f.Add(s.tz, s.raw, s.ts)
	}

	f.Fuzz(func(t *testing.T, tz, raw string, ts int64) {
		// Clamp timestamps to a safe Go time.Time range around modern epochs.
		if ts < -62135596800 || ts > 253402300799 {
			ts = ts % 2_000_000_000
		}
		eng := New(tz, []string{raw})
		if eng.Loc() == nil {
			t.Fatalf("New(%q, %q) returned nil Loc", tz, raw)
		}
		now := time.Unix(ts, 0).UTC()
		bf := eng.BusinessFactor(now)
		if math.IsNaN(bf) || math.IsInf(bf, 0) || bf < 0 {
			t.Fatalf("BusinessFactor(%v) = %v, want finite >= 0", now, bf)
		}
		fac := eng.Factor(now, 1.0, false)
		if math.IsNaN(fac) || math.IsInf(fac, 0) || fac < 0 {
			t.Fatalf("Factor(%v) = %v, want finite >= 0", now, fac)
		}
		_, intensity := eng.Eval(now, "latency_spike", "prod")
		if math.IsNaN(intensity) || math.IsInf(intensity, 0) || intensity < 0 || intensity > 1 {
			t.Fatalf("Eval intensity = %v, want finite in [0,1]", intensity)
		}
		_ = eng.Warnings()
	})
}
