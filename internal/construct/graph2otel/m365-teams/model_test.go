// SPDX-License-Identifier: AGPL-3.0-only

package m365teams

import (
	"fmt"
	"maps"
	"reflect"
	"testing"
	"time"
)

func TestTeamChatUsesWritableCohorts(t *testing.T) {
	const cohortSize = 12
	users := make([]tenantUser, 2*cohortSize)
	for i := range users {
		users[i] = tenantUser{id: fmt.Sprintf("synthetic-%03d", i), upn: fmt.Sprintf("member-%03d@example.org", i), site: fmt.Sprintf("site-%d", i/cohortSize)}
	}
	refresh := time.Date(2027, 1, 6, 0, 0, 0, 0, time.UTC)
	type activityDay struct {
		age      int64
		activity string
	}
	project := func(m *model) (capture, [trendDays]float64, map[activityDay]float64) {
		var out capture
		report := m.makeUsage(refresh)
		projectUsage(refresh, &report, out.sink())
		var chat [trendDays]float64
		other := map[activityDay]float64{}
		for _, p := range out.gauge(t, "m365.teams_usage.activity.users", overlappingUserUnit, trendDays*len(activityNames)) {
			age, activity := p.Attrs["days_ago"].(int64), p.Attrs["activity"].(string)
			if activity == "team_chat_messages" {
				chat[age] = p.Value
			} else {
				other[activityDay{age, activity}] = p.Value
			}
		}
		return out, chat, other
	}
	archived := newModel("synthetic-tenant-10", "example.org", users[:cohortSize])
	if len(archived.inventory.teams) != 1 || !archived.inventory.teams[0].archived {
		t.Fatal("fixture must have one archived team")
	}
	archivedOut, archivedChat, archivedOther := project(archived)
	rows := archivedOut.logs["m365.team_activity"]
	if len(rows) != 1 || rows[0].Attrs["channel_messages_count"] != int64(0) || rows[0].Attrs["active_channels_count"] != int64(0) {
		t.Fatalf("archived team reported channel activity: %v", rows)
	}
	for age, got := range archivedChat {
		if got != 0 {
			t.Fatalf("archived-only cohort: D30 team-chat users at age %d = %g, but D7 channel activity is zero", age, got)
		}
	}

	// Opening the same synthetic cohort should affect team chat, not client usage or other activities.
	archived.inventory.teams[0].archived = false
	openedOut, openedChat, openedOther := project(archived)
	if openedChat[0] == 0 || openedOut.logs["m365.team_activity"][0].Attrs["channel_messages_count"].(int64) == 0 {
		t.Fatal("writable control did not produce team chat and channel activity")
	}
	if !maps.Equal(archivedOther, openedOther) || !reflect.DeepEqual(archivedOut.logs["m365.teams_device_usage"], openedOut.logs["m365.teams_device_usage"]) {
		t.Error("team archive state changed non-team-chat activity or device usage")
	}

	mixed := newModel("synthetic-tenant-10", "example.org", users)
	active := newModel("synthetic-tenant-10", "example.org", users[cohortSize:])
	if len(mixed.inventory.teams) != 2 || !mixed.inventory.teams[0].archived || mixed.inventory.teams[1].archived {
		t.Fatal("fixture must have one archived and one writable team")
	}
	mixedOut, mixedChat, _ := project(mixed)
	activeOut, activeChat, _ := project(active)
	mixedRows, activeRows := mixedOut.logs["m365.team_activity"], activeOut.logs["m365.team_activity"]
	if activeChat[0] == 0 || mixedChat != activeChat {
		t.Error("archived neighbours changed the writable cohort's D30 counts")
	}
	if len(mixedRows) != 2 || len(activeRows) != 1 || activeRows[0].Attrs["channel_messages_count"].(int64) == 0 {
		t.Fatalf("writable control did not produce D7 activity: mixed %v, writable %v", mixedRows, activeRows)
	}
	for _, key := range teamCountKeys {
		if mixedRows[1].Attrs[key] != activeRows[0].Attrs[key] {
			t.Errorf("archived neighbours changed the writable team's %s", key)
		}
	}
}

func TestTenantCensusAndDailyReports(t *testing.T) {
	const population = 180
	users := make([]tenantUser, population)
	for i := range users {
		users[i] = tenantUser{id: fmt.Sprintf("synthetic-%03d", i), upn: fmt.Sprintf("member-%03d@example.org", i), site: fmt.Sprintf("site-%d", i%3)}
	}
	now := time.Date(2027, 1, 8, 0, 30, 0, 0, time.UTC)
	refresh := time.Date(2027, 1, 6, 0, 0, 0, 0, time.UTC)
	m := newModel("synthetic-tenant", "example.org", users)
	var initial, next capture
	out := initial.sink()
	projectCensus(now, &m.inventory, out)
	report := m.makeUsage(refresh)
	projectUsage(now, &report, out)
	teams, apps, channels := initial.logs["m365.team"], initial.logs["m365.teams_app"], initial.logs["m365.team_channel"]
	if len(teams) < 3 || len(teams) > population/5 || len(apps) < 5*len(teams) || len(channels) < len(teams) {
		t.Fatalf("expected departmental-scale teams with apps and channels, got %d teams, %d apps, %d channels", len(teams), len(apps), len(channels))
	}
	teamIDs := map[any]any{}
	for _, log := range teams {
		teamIDs[log.Attrs["id"]] = log.Attrs["display_name"]
	}
	for _, rows := range []string{"m365.teams_app", "m365.team_channel", "m365.team_activity"} {
		for _, log := range initial.logs[rows] {
			id, name := log.Attrs["team_id"], log.Attrs["team_display_name"]
			if rows == "m365.team_activity" {
				id, name = log.Attrs["id"], log.Attrs["display_name"]
			}
			if teamIDs[id] != name || name == nil {
				t.Errorf("%s references a team not in the census: %v", rows, log.Attrs)
			}
		}
	}
	rows := initial.logs["m365.teams_device_usage"]
	if len(rows) != population || len(initial.logs["m365.team_activity"]) != len(teams) {
		t.Fatalf("missing report rows: %d devices, %d team activities", len(rows), len(initial.logs["m365.team_activity"]))
	}
	upns := map[string]string{}
	for _, u := range users {
		upns[u.id] = u.upn
	}
	for _, row := range rows {
		id := row.Attrs["user_id"].(string)
		if row.Attrs["user_principal_name"] != upns[id] || row.Attrs["report_period"] != "7" || !row.Time.Equal(refresh) {
			t.Errorf("D7 log did not join the world user or use the UTC report refresh: %+v", row)
		}
		delete(upns, id)
	}
	for _, p := range initial.gauge(t, "teams.device_usage.users", "{overlapping_user_count}", 7) {
		var count float64
		key := map[string]string{"web": "used_web", "windows": "used_windows", "mac": "used_mac", "ios": "used_ios", "android": "used_android_phone", "linux": "used_linux", "chrome_os": "used_chrome_os"}[p.Attrs["platform"].(string)]
		for _, row := range rows {
			if row.Attrs[key] == true {
				count++
			}
		}
		if key == "" || count != p.Value {
			t.Errorf("device gauge not grounded in D7 rows: %+v = %g", p, count)
		}
	}
	trendByDay := func(c *capture) map[int64]map[string]float64 {
		result := map[int64]map[string]float64{}
		for _, p := range c.gauge(t, "m365.teams_usage.activity.users", "{overlapping_user_count}", 150) {
			age := p.Attrs["days_ago"].(int64)
			if result[age] == nil {
				result[age] = map[string]float64{}
			}
			if p.Value < 0 || p.Value > population || age < 0 || age >= 30 {
				t.Errorf("D30 activity not bounded by the shared population and report window: %+v", p)
			}
			result[age][p.Attrs["activity"].(string)] = p.Value
		}
		return result
	}
	oldTrend := trendByDay(&initial)
	if oldTrend[0]["private_chat_messages"] == 0 || oldTrend[0]["private_chat_messages"] >= population {
		t.Errorf("ordinary weekday activity is not a user cohort: %v", oldTrend[0])
	}

	out = next.sink()
	projectCensus(now.Add(time.Hour), &m.inventory, out)
	for _, event := range []string{"m365.team", "m365.teams_app", "m365.team_channel"} {
		if !reflect.DeepEqual(next.logs[event], initial.logs[event]) {
			t.Errorf("observing the same inventory must preserve %s rows and identities", event)
		}
	}
	report = m.makeUsage(refresh)
	projectUsage(now.Add(6*time.Hour), &report, next.sink())
	if !reflect.DeepEqual(next.logs["m365.teams_device_usage"], rows) || !reflect.DeepEqual(next.logs["m365.team_activity"], initial.logs["m365.team_activity"]) || !reflect.DeepEqual(trendByDay(&next), oldTrend) {
		t.Error("the same source refresh date must yield the same report rows and counts")
	}
	nextRefresh := refresh.AddDate(0, 0, 1)
	report = m.makeUsage(nextRefresh)
	projectUsage(now.AddDate(0, 0, 1), &report, next.sink())
	newTrend := trendByDay(&next)
	for age := int64(0); age < 29; age++ {
		if !reflect.DeepEqual(newTrend[age+1], oldTrend[age]) {
			t.Errorf("history for source date changed when report updated: age %d", age)
		}
	}
	for _, p := range next.gauge(t, "m365.teams_usage.report_refresh_timestamp", "s", 2) {
		if p.Value != float64(nextRefresh.Unix()) {
			t.Errorf("daily refresh did not advance by a UTC date: %+v", p)
		}
	}
}
