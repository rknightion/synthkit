// SPDX-License-Identifier: AGPL-3.0-only

package m365health

import (
	"hash/fnv"
	"math/rand/v2"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const dateOnly = "2006-01-02"
const reportDays = 7

type reportAction struct {
	name, key string
	dailyMax  int
}

// Model a few chats, calls or meetings each working day, not event traffic.
// File touch/sync and visit counts can be higher; external shares are rarer
// than internal shares and often absent from a person's weekly activity.
var teamActions = [...]reportAction{
	{"team_chat_messages", "team_chat_message_count", 6},
	{"private_chat_messages", "private_chat_message_count", 16},
	{"calls", "call_count", 3},
	{"meetings_organized", "meetings_organized_count", 2},
	{"meetings_attended", "meetings_attended_count", 4},
}
var fileActions = [...]reportAction{
	{"files_viewed_or_edited", "files_viewed_or_edited_count", 8},
	{"files_synced", "files_synced_count", 12},
	{"files_shared_internally", "files_shared_internally_count", 2},
	{"files_shared_externally", "files_shared_externally_count", 1},
	{"pages_visited", "pages_visited_count", 6},
}

var activityStates = [...]string{"active", "inactive", "never_active"}

type activityReport struct {
	workload, refreshDate string
	refresh               time.Time
	actions               []reportAction
	states                [len(activityStates)]float64
	sums                  [len(teamActions)]float64
}

// newActivityReport models a D7 report for teams, sharepoint or onedrive.
// Columns and gauge shapes follow graph2otel 752c2ae's m365/collaborationactivity mapper.
func newActivityReport(workload string, now time.Time) activityReport {
	// Graph refreshes daily and the pinned collector observed about two days'
	// publication lag, distinct from the six-hour collection interval.
	refresh := now.UTC().Truncate(day).Add(-2 * day)
	actions := teamActions[:]
	if workload == "sharepoint" {
		actions = fileActions[:]
	} else if workload == "onedrive" {
		actions = fileActions[:4] // no page visits in the OneDrive report
	}
	return activityReport{workload: workload, refreshDate: refresh.Format(dateOnly), refresh: refresh, actions: actions}
}

func (r *activityReport) addUser(seed uint64, id, upn string) otlp.LogRecord {
	h := fnv.New64a()
	_, _ = h.Write([]byte(r.workload))
	_, _ = h.Write([]byte(id))
	profile := h.Sum64() ^ seed
	attrs := map[string]any{
		"workload": r.workload, "report_refresh_date": r.refreshDate, "report_period": "7",
		"assigned_products": "MICROSOFT 365 E5", "is_deleted": "false",
	}
	putStrings(attrs, "user_principal_name", upn)
	if r.workload == "teams" {
		putStrings(attrs, "user_id", id)
	}
	var counts [len(teamActions)]float64
	var last time.Time
	// Most licensed users have a working-week footprint; keep a smaller
	// inactive cohort (leave or low adoption) and a few never-used seats.
	switch cohort := profile % 100; {
	case cohort < 3:
		r.states[2]++
	case cohort < 13:
		r.states[1]++
		last = r.refresh.Add(-time.Duration(8+(profile>>8)%28) * day)
	default:
		r.states[0]++
		for offset := range reportDays {
			d := r.refresh.Add(-time.Duration(offset) * day)
			if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
				continue
			}
			if last.IsZero() {
				last = d
			}
			draw := rand.New(rand.NewPCG(profile, uint64(d.Unix()/int64(day/time.Second))))
			for j, action := range r.actions {
				if action.name == "files_shared_externally" && draw.IntN(20) != 0 {
					continue
				}
				counts[j] += float64(draw.IntN(action.dailyMax + 1))
			}
		}
	}
	if !last.IsZero() {
		attrs["last_activity_date"] = last.Format(dateOnly)
	}
	for j, action := range r.actions {
		// These cells are measured by this synthetic report, including a
		// genuine zero. Unsupported columns are absent from the action list.
		attrs[action.key] = counts[j]
		r.sums[j] += counts[j]
	}
	// The report date belongs to the source row; the emitter sets observation time.
	return otlp.LogRecord{EventName: "m365.collaboration_activity_user", Severity: otlp.SeverityInfo, Body: r.workload + " collaboration activity: " + upn, Attrs: attrs}
}

func (r activityReport) metrics(now time.Time) []otlp.Metric {
	users := gauge("m365.collaboration_activity.users", "{user}", "Count of licensed users per (workload, derived activity_state) bucket: active (activity within the report window), inactive (activity outside it), never_active (no Last Activity Date on record).")
	for j, state := range activityStates {
		users.Numbers = append(users.Numbers, point(now, r.states[j], map[string]any{"workload": r.workload, "activity_state": state}))
	}
	actions := gauge("m365.collaboration_activity.actions", "{action}", "Sum, across all users, of each workload's collaboration action counts for the report period.")
	deleted := gauge("m365.collaboration_activity.users.deleted", "{user}", "Count of users marked deleted in the workload's usage report.")
	deleted.Numbers = []otlp.NumberPoint{point(now, 0, map[string]any{"workload": r.workload})}
	var sharing []otlp.NumberPoint
	for j, action := range r.actions {
		actions.Numbers = append(actions.Numbers, point(now, r.sums[j], map[string]any{"workload": r.workload, "action": action.name}))
		if action.name == "files_shared_externally" {
			sharing = []otlp.NumberPoint{point(now, r.sums[j], map[string]any{"workload": r.workload})}
		}
	}
	metrics := []otlp.Metric{users, actions, deleted}
	if len(sharing) != 0 {
		shared := gauge("m365.collaboration_activity.shared_externally", "{file}", "Sum, across all users, of files shared externally — the alertable external-sharing signal, as its own series so it needs no aggregation over the actions gauge.")
		shared.Numbers = sharing
		metrics = append(metrics, shared)
	}
	return metrics
}
