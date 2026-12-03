// SPDX-License-Identifier: AGPL-3.0-only

package m365teams

import (
	"maps"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestUsageReportNameConcealment(t *testing.T) {
	const gaugeName = "m365.teams_usage.names_concealed"
	const cohortUnit = "{overlapping_user_count}"
	refresh := time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC)
	now := refresh.Add(48 * time.Hour)
	d7, d30 := reportMeta{refresh, "7"}, reportMeta{refresh, "30"}
	for _, tc := range []struct {
		name                       string
		setting                    answer
		teamID, teamName, uid, upn string
		wantGauge                  []float64
		wantFlag                   any
	}{
		{
			name: "displayConcealedNames_false", setting: no,
			teamID: "synthetic-team", teamName: "Planning", uid: "synthetic-user", upn: "member@example.org",
			wantGauge: []float64{0}, wantFlag: false,
		},
		{
			name: "displayConcealedNames_true", setting: yes,
			teamID: "opaque-team-id", teamName: "opaque-team-name", uid: "opaque-user-id", upn: "opaque-user-upn",
			wantGauge: []float64{1}, wantFlag: true,
		},
		{
			// The same opaque fields with no setting must not trigger a heuristic.
			name: "displayConcealedNames_missing", setting: unknown,
			teamID: "opaque-team-id", teamName: "opaque-team-name", uid: "opaque-user-id", upn: "opaque-user-upn",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// These are explicit report observations, not a model for how Graph
			// conceals names. Supplied opaque strings pass through; blanks stay absent.
			snapshot := usage{
				concealed: tc.setting,
				teams: []teamRow{
					{reportMeta: d7, id: tc.teamID, name: tc.teamName, counts: map[string]int{"active_users_count": 3}},
					{reportMeta: d7, counts: map[string]int{"active_users_count": 0, "guests_count": -1}},
				},
				devices: []deviceRow{
					{reportMeta: d7, id: tc.uid, upn: tc.upn, flags: [8]answer{yes, yes, no}},
					{reportMeta: d7, flags: [8]answer{no, unknown, no}},
				},
				trend: []trendRow{
					{reportMeta: d30, day: refresh.AddDate(0, 0, -2), counts: map[string]int{"meetings": 2}},
				},
			}
			var c capture
			projectUsage(now, &snapshot, c.sink())

			// Panel 112 A filters for a measured 1; B filters for 0. C requires
			// availability for this collector and no matching series, not a 0.
			// This projection can prove the gauge operand only, not availability.
			if len(tc.wantGauge) == 0 {
				if m, ok := c.metrics[gaugeName]; ok {
					t.Errorf("missing setting emitted a concealment gauge: %+v", m)
				}
			} else if p := c.gauge(t, gaugeName, "1", 1)[0]; p.Value != tc.wantGauge[0] || len(p.Attrs) != 0 || !p.Time.Equal(now) {
				t.Errorf("concealment point = %+v, want unlabelled %g at poll time", p, tc.wantGauge[0])
			}

			teamAttrs := []map[string]any{
				{"id": tc.teamID, "display_name": tc.teamName, "active_users_count": int64(3)},
				{"active_users_count": int64(0)},
			}
			for _, attrs := range teamAttrs {
				if tc.wantFlag != nil {
					attrs["names_concealed"] = tc.wantFlag
				}
			}
			deviceAttrs := []map[string]any{
				{"user_id": tc.uid, "user_principal_name": tc.upn, "used_web": true, "used_windows": true, "used_mac": false},
				{"used_web": false, "used_mac": false},
			}
			assertUsageAttrs(t, c.logs["m365.team_activity"], teamAttrs, refresh)
			assertUsageAttrs(t, c.logs["m365.teams_device_usage"], deviceAttrs, refresh)

			// Both rows contribute regardless of identity or concealment. An
			// unknown Windows flag prevents a count; a measured Mac zero remains.
			platformCounts := map[string]float64{}
			for _, p := range c.gauge(t, "teams.device_usage.users", cohortUnit, 2) {
				platform, ok := p.Attrs["platform"].(string)
				if !ok || len(p.Attrs) != 1 {
					t.Errorf("unexpected platform dimensions: %v", p.Attrs)
				}
				platformCounts[platform] = p.Value
			}
			if want := (map[string]float64{"web": 1, "mac": 0}); !maps.Equal(platformCounts, want) {
				t.Errorf("platform counts = %v, want %v", platformCounts, want)
			}
			if p := c.gauge(t, "m365.teams_usage.activity.users", cohortUnit, 1)[0]; p.Value != 2 ||
				!maps.Equal(p.Attrs, map[string]any{"activity": "meetings", "days_ago": int64(0)}) {
				t.Errorf("activity count = %+v, want only two users in meetings on the latest source day", p)
			}
		})
	}
}

func assertUsageAttrs(t *testing.T, got []otlp.LogRecord, want []map[string]any, refresh time.Time) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("report rows = %+v, want %d dated rows", got, len(want))
	}
	for i, attrs := range want {
		attrs["report_refresh_date"] = refresh.Format(time.DateOnly)
		attrs["report_period"] = "7"
		if !got[i].Time.Equal(refresh) || !maps.Equal(got[i].Attrs, attrs) {
			t.Errorf("report row %d = %+v, want %v at refresh time", i, got[i], attrs)
		}
	}
}
