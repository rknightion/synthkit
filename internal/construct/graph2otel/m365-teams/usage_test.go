// SPDX-License-Identifier: AGPL-3.0-only

package m365teams

import (
	"reflect"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestUsageProjection(t *testing.T) {
	refresh := time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC)
	now := refresh.Add(54 * time.Hour)
	latest := refresh.AddDate(0, 0, -2)
	d7, d30 := reportMeta{refresh, "7"}, reportMeta{refresh, "30"}
	inv := census{teams: []team{{id: "synthetic-team", name: "Planning", visibility: "private"}}}
	snapshot := usage{
		concealed: no,
		devices: []deviceRow{
			{reportMeta: d7, id: "synthetic-user-a", upn: "member-a@example.org", last: latest, deleted: no, licensed: yes,
				flags: [8]answer{yes, yes, no, yes, no, no, yes, yes}},
			{reportMeta: d7, id: "synthetic-user-b", upn: "member-b@example.org", deletedOn: latest, deleted: yes, licensed: no,
				flags: [8]answer{no, yes, no, no, yes, unknown, no, no}},
		},
		teams: []teamRow{
			{reportMeta: d7, id: "synthetic-team", name: "Planning", teamType: "Private", last: latest, deleted: no,
				counts: map[string]int{"active_users_count": 4, "active_channels_count": 2, "channel_messages_count": 7, "reactions_count": 3, "meetings_organized_count": 1, "post_messages_count": 3, "reply_messages_count": 4, "urgent_messages_count": 0, "mentions_count": 2, "guests_count": 1, "active_shared_channels_count": 1, "active_external_users_count": 1}},
			{reportMeta: reportMeta{period: "7"}, id: "undated", name: "Not published"},
		},
		trend: []trendRow{
			{reportMeta: d30, day: latest.AddDate(0, 0, -29), counts: map[string]int{"meetings": 7}},
			{reportMeta: d30, day: latest, counts: map[string]int{"team_chat_messages": 2, "private_chat_messages": 3, "calls": 0, "meetings": 1, "other_actions": 3}},
			{reportMeta: d30, day: latest, counts: map[string]int{"calls": 9}},
			{reportMeta: d30, day: latest.AddDate(0, 0, -30), counts: map[string]int{"other_actions": 8}},
			{reportMeta: d30, counts: map[string]int{"other_actions": 8}},
		},
	}
	var censusCapture, c capture
	projectCensus(now, &inv, censusCapture.sink())
	projectUsage(now, &snapshot, c.sink())
	const overlapping = "{overlapping_user_count}"
	if p := c.gauge(t, "m365.teams_usage.names_concealed", "1", 1)[0]; p.Value != 0 || len(p.Attrs) != 0 {
		t.Errorf("known unconcealed setting = %+v", p)
	}
	platforms := map[string]float64{}
	for _, p := range c.gauge(t, "teams.device_usage.users", overlapping, 6) {
		if len(p.Attrs) != 1 {
			t.Errorf("platform gauge has extra dimensions: %v", p.Attrs)
		}
		platforms[p.Attrs["platform"].(string)] = p.Value
	}
	if want := (map[string]float64{"web": 1, "windows": 2, "mac": 0, "ios": 1, "android": 1, "chrome_os": 1}); !reflect.DeepEqual(platforms, want) {
		t.Errorf("platforms = %v, want %v (missing Linux measurement is not zero)", platforms, want)
	}
	trend := map[int64]map[string]float64{0: {}, 29: {}}
	for _, p := range c.gauge(t, "m365.teams_usage.activity.users", overlapping, 6) {
		if len(p.Attrs) != 2 || !p.Time.Equal(now) {
			t.Errorf("unexpected daily activity point: %+v", p)
		}
		trend[p.Attrs["days_ago"].(int64)][p.Attrs["activity"].(string)] = p.Value
	}
	if want := (map[int64]map[string]float64{0: {"team_chat_messages": 2, "private_chat_messages": 3, "calls": 0, "meetings": 1, "other_actions": 3}, 29: {"meetings": 7}}); !reflect.DeepEqual(trend, want) {
		t.Errorf("D30 ages are relative to the latest source date: got %v want %v", trend, want)
	}
	periods := map[string]bool{}
	for _, p := range c.gauge(t, "m365.teams_usage.report_refresh_timestamp", "s", 2) {
		if p.Value != float64(refresh.Unix()) || len(p.Attrs) != 1 {
			t.Errorf("freshness point = %+v, want an exact UTC refresh timestamp", p)
		}
		periods[p.Attrs["report_period"].(string)] = true
	}
	if !periods["7"] || !periods["30"] || len(c.metrics) != 4 {
		t.Errorf("unexpected report freshness periods or metrics: %v, %v", periods, c.metrics)
	}
	devices, teams := c.logs["m365.teams_device_usage"], c.logs["m365.team_activity"]
	if len(devices) != 2 || len(teams) != 1 || len(c.logs) != 2 {
		t.Fatalf("unexpected usage twins: %+v", c.logs)
	}
	if want := (map[string]any{"report_refresh_date": refresh.Format(time.DateOnly), "report_period": "7", "user_id": "synthetic-user-a", "user_principal_name": "member-a@example.org", "last_activity_date": latest.Format(time.DateOnly), "is_deleted": false, "is_licensed": true, "used_web": true, "used_windows": true, "used_mac": false, "used_ios": true, "used_android_phone": false, "used_linux": false, "used_chrome_os": true, "used_windows_phone": true}); !reflect.DeepEqual(devices[0].Attrs, want) || devices[0].Body != "Teams device usage summary" || devices[0].Severity != otlp.SeverityInfo || !devices[0].Time.Equal(refresh) {
		t.Errorf("first device twin: %+v", devices[0])
	}
	if _, ok := devices[1].Attrs["used_linux"]; ok || devices[1].Attrs["deleted_date"] != latest.Format(time.DateOnly) || devices[1].Attrs["is_deleted"] != true {
		t.Errorf("retired device twin: %+v", devices[1])
	}
	a := teams[0].Attrs
	if a["id"] != censusCapture.logs["m365.team"][0].Attrs["id"] || a["display_name"] != "Planning" || a["team_type"] != "Private" || a["last_activity_date"] != latest.Format(time.DateOnly) || a["report_refresh_date"] != refresh.Format(time.DateOnly) || a["report_period"] != "7" || a["names_concealed"] != false || a["is_deleted"] != false || !teams[0].Time.Equal(refresh) || teams[0].Body != "Teams activity summary" || teams[0].Severity != otlp.SeverityInfo {
		t.Errorf("team activity twin: %+v", teams[0])
	}
	for key, value := range snapshot.teams[0].counts {
		if a[key] != int64(value) {
			t.Errorf("%s = %#v, want int64(%d)", key, a[key], value)
		}
	}

	// Unknown metadata does not invalidate otherwise known measurements.
	snapshot.concealed = unknown
	snapshot.devices[0].refresh = time.Time{}
	snapshot.trend[0].period = "7"
	delete(snapshot.teams[0].counts, "meetings_organized_count")
	projectUsage(now, &snapshot, c.sink())
	if len(c.metrics) != 2 || len(c.logs["m365.teams_device_usage"]) != 1 {
		t.Fatalf("unknown refresh or setting leaked into output: %+v", c)
	}
	for _, field := range []string{"names_concealed", "meetings_organized_count"} {
		if _, present := c.logs["m365.team_activity"][0].Attrs[field]; present {
			t.Errorf("unknown %s must be omitted", field)
		}
	}
	projectUsage(now, &usage{}, c.sink())
	if len(c.metrics)+len(c.logs) != 0 {
		t.Fatal("unavailable reports must not emit measured zeroes")
	}
	projectUsage(now, &usage{devices: []deviceRow{}}, c.sink())
	for _, pt := range c.gauge(t, "teams.device_usage.users", overlapping, 7) {
		if pt.Value != 0 {
			t.Errorf("successful header-only device report: %+v", pt)
		}
	}
	if len(c.metrics) != 1 || len(c.logs) != 0 {
		t.Fatal("header-only report supplies neither twins nor refresh dates")
	}
}
