// SPDX-License-Identifier: AGPL-3.0-only

package m365teams

import (
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type answer uint8

const (
	unknown answer = iota
	no
	yes
)

type reportMeta struct {
	refresh time.Time
	period  string
}

type deviceRow struct {
	reportMeta
	id, upn           string
	last, deletedOn   time.Time
	deleted, licensed answer
	flags             [8]answer
}

type teamRow struct {
	reportMeta
	id, name, teamType string
	last               time.Time
	deleted            answer
	counts             map[string]int
}

type trendRow struct {
	reportMeta
	day    time.Time
	counts map[string]int
}

type usage struct {
	concealed answer
	devices   []deviceRow
	teams     []teamRow
	trend     []trendRow
}

const overlappingUserUnit = "{overlapping_user_count}"

var platforms = [...]struct{ label, attr string }{
	{"web", "used_web"}, {"windows", "used_windows"}, {"mac", "used_mac"},
	{"ios", "used_ios"}, {"android", "used_android_phone"}, {"linux", "used_linux"},
	{"chrome_os", "used_chrome_os"}, {"", "used_windows_phone"},
}

var activityNames = [...]string{"team_chat_messages", "private_chat_messages", "calls", "meetings", "other_actions"}

var teamCountKeys = [...]string{
	"active_users_count", "active_channels_count", "channel_messages_count", "reactions_count",
	"meetings_organized_count", "post_messages_count", "reply_messages_count", "urgent_messages_count",
	"mentions_count", "guests_count", "active_shared_channels_count", "active_external_users_count",
}

// projectUsage follows the graph2otel teamsusage mappers at 752c2ae. Report
// refresh is a source date, separate from the caller's observation time.
func projectUsage(now time.Time, u *usage, out projection) {
	if u == nil {
		return
	}
	if u.concealed != unknown {
		value := 0
		if u.concealed == yes {
			value = 1
		}
		out.metric(gauge("m365.teams_usage.names_concealed", "1", "Whether Microsoft Graph usage reports conceal names (1: on, 0: off, absent: unknown).", []otlp.NumberPoint{point(now, value, nil)}))
	}
	projectDevices(now, u.devices, out)
	if out.log != nil {
		projectTeamActivity(u.teams, u.concealed, out.log)
	}
	projectTrend(now, u.trend, out)

	var freshness []otlp.NumberPoint
	if p, ok := refreshPoint(now, "7", len(u.devices), func(i int) reportMeta { return u.devices[i].reportMeta }); ok {
		freshness = append(freshness, p)
	}
	if p, ok := refreshPoint(now, "30", len(u.trend), func(i int) reportMeta { return u.trend[i].reportMeta }); ok {
		freshness = append(freshness, p)
	}
	if len(freshness) > 0 {
		out.metric(gauge("m365.teams_usage.report_refresh_timestamp", "s", "UTC midnight of the source Report Refresh Date, in Unix seconds, for the D7 device and D30 user activity counts reports. Absent if not established.", freshness))
	}
}

func projectTeamActivity(rows []teamRow, concealed answer, log func(otlp.LogRecord)) {
	for _, row := range rows {
		if row.refresh.IsZero() {
			continue
		}
		attrs := row.reportMeta.attrs()
		put(attrs, "id", row.id)
		put(attrs, "display_name", row.name)
		put(attrs, "team_type", row.teamType)
		putDate(attrs, "last_activity_date", row.last)
		row.deleted.put(attrs, "is_deleted")
		concealed.put(attrs, "names_concealed")
		for _, key := range teamCountKeys {
			if count, ok := row.counts[key]; ok && count >= 0 {
				attrs[key] = int64(count)
			}
		}
		log(otlp.LogRecord{EventName: "m365.team_activity", Time: row.refresh, Severity: otlp.SeverityInfo, Body: "Teams activity summary", Attrs: attrs})
	}
}

func projectDevices(now time.Time, rows []deviceRow, out projection) {
	if rows == nil {
		return // An unavailable report is not a successful header-only report.
	}
	var used [len(platforms)]int
	var incomplete [len(platforms)]bool
	for _, row := range rows {
		for i, value := range row.flags {
			switch value {
			case yes:
				used[i]++
			case unknown:
				incomplete[i] = true
			}
		}
		if out.log == nil || row.refresh.IsZero() {
			continue // Platform counts do not depend on producing dated events.
		}
		attrs := row.reportMeta.attrs()
		put(attrs, "user_id", row.id)
		put(attrs, "user_principal_name", row.upn)
		putDate(attrs, "last_activity_date", row.last)
		putDate(attrs, "deleted_date", row.deletedOn)
		row.deleted.put(attrs, "is_deleted")
		row.licensed.put(attrs, "is_licensed")
		for i, platform := range platforms {
			row.flags[i].put(attrs, platform.attr)
		}
		out.log(otlp.LogRecord{EventName: "m365.teams_device_usage", Time: row.refresh, Severity: otlp.SeverityInfo, Body: "Teams device usage summary", Attrs: attrs})
	}
	var points []otlp.NumberPoint
	for i, platform := range platforms {
		if platform.label != "" && !incomplete[i] {
			points = append(points, point(now, used[i], map[string]any{"platform": platform.label}))
		}
	}
	if len(points) > 0 {
		out.metric(gauge("teams.device_usage.users", overlappingUserUnit, "Users who used each Teams client platform in the D7 report. A user can use more than one platform.", points))
	}
}

const trendDays = 30

func projectTrend(now time.Time, rows []trendRow, out projection) {
	var latest time.Time
	for _, row := range rows {
		if row.day.After(latest) {
			latest = row.day
		}
	}
	var seen [trendDays]bool
	var points []otlp.NumberPoint
	for _, row := range rows {
		if row.day.IsZero() {
			continue
		}
		age := int(latest.Sub(row.day) / (24 * time.Hour))
		if age < 0 || age >= len(seen) || seen[age] {
			continue
		}
		for _, activity := range activityNames {
			if count, ok := row.counts[activity]; ok && count >= 0 {
				points = append(points, point(now, count, map[string]any{"activity": activity, "days_ago": int64(age)}))
				seen[age] = true
			}
		}
	}
	if len(points) > 0 {
		out.metric(gauge("m365.teams_usage.activity.users", overlappingUserUnit, "Daily Teams users per activity in the D30 report, by days before its latest Report Date. Activity groups overlap.", points))
	}
}

func refreshPoint(now time.Time, period string, n int, meta func(int) reportMeta) (otlp.NumberPoint, bool) {
	if n == 0 {
		return otlp.NumberPoint{}, false
	}
	first := meta(0)
	if first.refresh.IsZero() || first.period != period {
		return otlp.NumberPoint{}, false
	}
	for i := 1; i < n; i++ {
		row := meta(i)
		if row.period != period || !row.refresh.Equal(first.refresh) {
			return otlp.NumberPoint{}, false
		}
	}
	return otlp.NumberPoint{Time: now, Value: float64(first.refresh.Unix()), Attrs: map[string]any{"report_period": period}}, true
}

func (r reportMeta) attrs() map[string]any {
	attrs := map[string]any{"report_refresh_date": r.refresh.Format(time.DateOnly)}
	put(attrs, "report_period", r.period)
	return attrs
}

func (a answer) put(attrs map[string]any, key string) {
	if a != unknown {
		attrs[key] = a == yes
	}
}

func putDate(attrs map[string]any, key string, date time.Time) {
	if !date.IsZero() {
		attrs[key] = date.Format(time.DateOnly)
	}
}
