// SPDX-License-Identifier: AGPL-3.0-only

package m365teams

import (
	"reflect"
	"slices"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type pollCapture struct {
	common.Emitter
	metrics    map[string]otlp.Metric
	logs       map[string][]otlp.LogRecord
	intervals  []common.Collector
	duplicates []string
}

func (c *pollCapture) CollectorInterval(collector common.Collector) {
	c.intervals = append(c.intervals, collector)
}

func (c *pollCapture) Metric(m otlp.Metric) {
	if _, exists := c.metrics[m.Name]; exists {
		c.duplicates = append(c.duplicates, m.Name)
	}
	c.metrics[m.Name] = m
}

func (c *pollCapture) Log(transport common.Transport, r otlp.LogRecord) {
	if transport != common.TransportGraph {
		panic("unexpected transport: " + transport)
	}
	c.logs[r.EventName] = append(c.logs[r.EventName], r)
}

func TestTeamsUsagePollSchedule(t *testing.T) {
	start := time.Date(2027, 1, 8, 0, 30, 0, 0, time.UTC)
	wantIntervals := []common.Collector{
		{Name: "m365.teams", Transport: common.TransportGraph, Interval: time.Hour},
		{Name: "m365.teams_usage", Transport: common.TransportGraph, Interval: 6 * time.Hour},
	}
	for _, tc := range []struct {
		name       string
		users      []common.User
		wantCensus common.PollResult
	}{
		{"populated", []common.User{{ID: "fictional-user", UPN: "member@example.org", SiteID: "fictional-site"}}, common.PollSuccess},
		{"zero-users", nil, common.PollEmpty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			world := &common.World{TenantID: "fictional-tenant", Domain: "example.org", Users: tc.users}
			family, err := (Config{Enabled: true}).Build()
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(family.Collectors, wantIntervals) {
				t.Errorf("registrations = %+v, want %+v", family.Collectors, wantIntervals)
			}
			var previous map[string]otlp.Metric
			for _, step := range []struct {
				offset        time.Duration
				census, usage bool
			}{
				{0, true, true}, {0, false, false}, {30 * time.Minute, false, false},
				{time.Hour, true, false}, {6 * time.Hour, true, true},
				{24*time.Hour + 17*time.Minute, true, true}, {25 * time.Hour, true, false},
			} {
				now := start.Add(step.offset)
				capture := &pollCapture{metrics: map[string]otlp.Metric{}, logs: map[string][]otlp.LogRecord{}}
				batch := &common.PollBatch{}
				if err := family.Emit(t.Context(), &common.Tick{Now: now, World: world, Emitter: capture, Polls: batch}); err != nil {
					t.Fatal(err)
				}
				var want []common.CompletedPoll
				if step.census {
					want = append(want, common.CompletedPoll{Collector: "m365.teams", Finished: now, Result: tc.wantCensus})
				}
				if step.usage {
					want = append(want, common.CompletedPoll{Collector: "m365.teams_usage", Finished: now, Result: common.PollSuccess})
				}
				if got := batch.Completed(); !slices.Equal(got, want) {
					t.Errorf("at %s: completions = %+v, want %+v (no cursor)", step.offset, got, want)
				}
				if !slices.Equal(capture.intervals, wantIntervals) {
					t.Errorf("at %s: intervals = %+v, want %+v", step.offset, capture.intervals, wantIntervals)
				}
				for name, gauge := range capture.metrics {
					for _, point := range gauge.Numbers {
						if !point.Time.Equal(now) {
							t.Fatalf("at %s: %s point time = %v, want %v", step.offset, name, point.Time, now)
						}
					}
				}
				if !step.census && !step.usage && !reflect.DeepEqual(withoutObservation(capture.metrics), previous) {
					t.Errorf("at %s: cached gauges changed apart from observation time", step.offset)
				}
				previous = withoutObservation(capture.metrics)
				trend := capture.metrics["m365.teams_usage.activity.users"].Numbers
				teams := capture.metrics["m365.teams.total"].Numbers
				if len(teams) != 3 || len(trend) != 150 || len(capture.metrics) != 10 {
					t.Errorf("at %s: got %d gauges, %d census and %d D30 points, want 10/3/150", step.offset, len(capture.metrics), len(teams), len(trend))
				}
				refresh := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -2)
				freshness := map[any]float64{}
				for _, point := range capture.metrics["m365.teams_usage.report_refresh_timestamp"].Numbers {
					freshness[point.Attrs["report_period"]] = point.Value
				}
				wantFreshness := map[any]float64{"30": float64(refresh.Unix())}
				if len(tc.users) == 0 {
					if len(capture.logs) != 0 {
						t.Errorf("zero users emitted logs: %v", capture.logs)
					}
					for _, p := range slices.Concat(teams, trend, capture.metrics["teams.device_usage.users"].Numbers) {
						if p.Value != 0 {
							t.Errorf("zero users emitted nonzero count: %+v", p)
						}
					}
				} else {
					wantFreshness["7"] = float64(refresh.Unix())
					wantTeams, wantDevices := 0, 0
					if step.census {
						wantTeams = 1
					}
					if step.usage {
						wantDevices = 1
					}
					devices := capture.logs["m365.teams_device_usage"]
					if len(capture.logs["m365.team"]) != wantTeams || len(devices) != wantDevices || !step.census && !step.usage && len(capture.logs) != 0 {
						t.Errorf("at %s: logs did not follow scheduled polls: %v", step.offset, capture.logs)
					}
					if len(devices) == 1 {
						row := devices[0]
						if !row.Time.Equal(refresh) || row.Attrs["user_id"] != tc.users[0].ID || row.Attrs["user_principal_name"] != tc.users[0].UPN {
							t.Errorf("at %s: report clock or roster join changed: %+v", step.offset, row)
						}
					}
				}
				if !reflect.DeepEqual(freshness, wantFreshness) {
					t.Errorf("at %s: report freshness = %v, want %v", step.offset, freshness, wantFreshness)
				}
			}
		})
	}
}

// The exporter supplies a discard emitter in muted mode, but keeps completed polls.
type mutedPollCapture struct{ *pollCapture }

func (mutedPollCapture) CollectorInterval(common.Collector)   {}
func (mutedPollCapture) Metric(otlp.Metric)                   {}
func (mutedPollCapture) Log(common.Transport, otlp.LogRecord) {}

func TestTeamsResumeKeepsWarmPollSchedule(t *testing.T) {
	start := time.Date(2027, 1, 8, 18, 30, 0, 0, time.UTC)
	world := &common.World{TenantID: "fictional-tenant", Domain: "example.org", Users: []common.User{
		{ID: "fictional-user", UPN: "member@example.org", SiteID: "fictional-site"},
	}}
	build := func() common.Family {
		family, err := (Config{Enabled: true}).Build()
		if err != nil {
			t.Fatal(err)
		}
		return family
	}
	controlled, plain := build(), build()
	emit := func(t *testing.T, family common.Family, now time.Time, mode common.AreaMode) (*pollCapture, []common.CompletedPoll) {
		t.Helper()
		capture := &pollCapture{metrics: map[string]otlp.Metric{}, logs: map[string][]otlp.LogRecord{}}
		var emitter common.Emitter = capture
		if mode == common.AreaMuted {
			emitter = mutedPollCapture{capture}
		}
		batch := &common.PollBatch{}
		if err := family.Emit(t.Context(), &common.Tick{Now: now, AreaMode: mode, World: world, Emitter: emitter, Polls: batch}); err != nil {
			t.Fatal(err)
		}
		return capture, batch.Completed()
	}

	twins := []string{"m365.team", "m365.team_channel", "m365.teams_app"}
	var censusLogs map[string][]otlp.LogRecord
	for _, step := range []struct {
		name   string
		offset time.Duration
		mode   common.AreaMode
		polls  int
		usage  bool
	}{
		{"baseline census and report", 0, common.AreaNormal, 2, true},
		{"short mute", time.Minute, common.AreaMuted, 0, false},
		{"off-grid same-date resume", 2 * time.Minute, common.AreaResumed, 0, false},
		{"next dispatch", 3 * time.Minute, common.AreaNormal, 0, false},
		{"original hourly due", time.Hour, common.AreaNormal, 1, false},
		{"mute after UTC date rolls", 5*time.Hour + 30*time.Minute, common.AreaMuted, 1, false},
		{"new report before six-hour due", 5*time.Hour + 31*time.Minute, common.AreaResumed, 0, true},
		{"next dispatch after fresh report", 5*time.Hour + 32*time.Minute, common.AreaNormal, 0, false},
		{"mute again after fresh report", 5*time.Hour + 33*time.Minute, common.AreaMuted, 0, false},
		{"second edge before six-hour due", 5*time.Hour + 34*time.Minute, common.AreaResumed, 0, false},
		{"original six-hour due", 6 * time.Hour, common.AreaNormal, 2, true},
		{"original hourly due after early edge", 7 * time.Hour, common.AreaNormal, 1, false},
		{"mute before next report", 12*time.Hour - time.Minute, common.AreaMuted, 1, false},
		{"same visible date on both due", 12 * time.Hour, common.AreaResumed, 2, false},
		{"ordinary repeat after due edge", 18 * time.Hour, common.AreaNormal, 2, true},
		{"new date polled while muted", 30 * time.Hour, common.AreaMuted, 2, false},
		{"resume with newly warm report", 30*time.Hour + time.Minute, common.AreaResumed, 0, false},
		{"original hourly due after muted report", 31 * time.Hour, common.AreaNormal, 1, false},
		{"mute before same warm date is due", 36*time.Hour - time.Minute, common.AreaMuted, 1, false},
		{"same muted date on both due", 36 * time.Hour, common.AreaResumed, 2, false},
		{"ordinary repeat after warm edge", 42 * time.Hour, common.AreaNormal, 2, true},
		{"preceding ordinary report", 48 * time.Hour, common.AreaNormal, 2, true},
		{"mute before next UTC date rolls", 54*time.Hour - 31*time.Minute, common.AreaMuted, 1, false},
		{"new date on both due", 54 * time.Hour, common.AreaResumed, 2, true},
		{"ordinary repeat after new date edge", 60 * time.Hour, common.AreaNormal, 2, true},
	} {
		t.Run(step.name, func(t *testing.T) {
			now := start.Add(step.offset)
			got, polls := emit(t, controlled, now, step.mode)
			want, plainPolls := emit(t, plain, now, common.AreaNormal)
			if len(polls) != step.polls || !slices.Equal(polls, plainPolls) {
				t.Errorf("%s: completions = %v, want %d unchanged natural completions (plain: %v)", now, polls, step.polls, plainPolls)
			}
			if step.mode == common.AreaMuted {
				if len(got.logs)+len(got.metrics)+len(got.intervals) != 0 {
					t.Fatal("muted dispatch offered output")
				}
				t.Logf("fixture %s: %d regular completions, no output", now.Format(time.RFC3339), len(polls))
				return
			}
			if step.offset == 0 {
				censusLogs = make(map[string][]otlp.LogRecord, len(twins))
				for _, name := range twins {
					censusLogs[name] = want.logs[name]
					if len(censusLogs[name]) == 0 {
						t.Fatalf("fixture has no %s twin", name)
					}
					for _, row := range censusLogs[name] {
						if !row.Time.IsZero() {
							t.Fatalf("census twin carries source event time: %v", row.Time)
						}
					}
				}
			}
			// A standalone ordinary collection at this instant provides the
			// source image without depending on the resumed family's poll clock.
			current, _ := emit(t, build(), now, common.AreaNormal)
			wantLogs := make(map[string][]otlp.LogRecord)
			if step.mode == common.AreaResumed || step.polls != 0 {
				for _, name := range twins {
					wantLogs[name] = censusLogs[name]
				}
			}
			if step.usage {
				for _, name := range []string{"m365.teams_device_usage", "m365.team_activity"} {
					wantLogs[name] = current.logs[name]
				}
			}
			if !reflect.DeepEqual(got.logs, wantLogs) {
				t.Errorf("%s: event names/counts %v, want %v with identical source payloads", now, eventCounts(got.logs), eventCounts(wantLogs))
			}
			if !reflect.DeepEqual(got.metrics, current.metrics) || len(got.duplicates) > 0 {
				t.Errorf("%s: gauges differ from current source image or were repeated: %v", now, got.duplicates)
			}
			if !slices.Equal(got.intervals, want.intervals) {
				t.Errorf("%s: intervals = %v, want %v", now, got.intervals, want.intervals)
			}
			refresh := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -2)
			freshness := got.metrics["m365.teams_usage.report_refresh_timestamp"].Numbers
			periods := map[any]bool{}
			for _, p := range freshness {
				if p.Value != float64(refresh.Unix()) || !p.Time.Equal(now) {
					t.Errorf("%s: report freshness point = %+v, want refresh %s sampled now", now, p, refresh)
				}
				periods[p.Attrs["report_period"]] = true
			}
			if len(freshness) != 2 || !periods["7"] || !periods["30"] {
				t.Errorf("%s: missing D7 or D30 freshness: %v", now, freshness)
			}
			for _, name := range []string{"m365.teams_device_usage", "m365.team_activity"} {
				rows := got.logs[name]
				wantRows := 0
				if step.usage {
					wantRows = 1
				}
				if len(rows) != wantRows {
					t.Errorf("%s: %s rows = %d, want %d", now, name, len(rows), wantRows)
				}
				for _, row := range rows {
					if !row.Time.Equal(refresh) || row.Attrs["report_refresh_date"] != refresh.Format(time.DateOnly) || row.Attrs["report_period"] != "7" {
						t.Errorf("%s: dated %s row lost source refresh %s: %+v", now, name, refresh, row)
					}
				}
			}
			t.Logf("fixture %s: events %v, %d regular completions, D7/D30 refresh %s", now.Format(time.RFC3339), eventCounts(got.logs), len(polls), refresh.Format(time.DateOnly))
		})
	}
}

func TestTeamsResumeWithNoUsers(t *testing.T) {
	// Local midnight has already passed; the first and second refreshes
	// straddle UTC midnight, not the caller's local date boundary.
	start := time.Date(2027, 1, 9, 1, 30, 0, 0, time.FixedZone("test", 2*60*60))
	world := &common.World{TenantID: "fictional-tenant", Domain: "example.org"}
	family, err := (Config{Enabled: true}).Build()
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		offset time.Duration
		mode   common.AreaMode
		day    int
		census bool
		usage  bool
	}{
		{0, common.AreaResumed, 6, true, true},
		{30 * time.Minute, common.AreaMuted, 0, false, false},
		{31 * time.Minute, common.AreaResumed, 7, false, false},
		{time.Hour, common.AreaNormal, 7, true, false},
		{6 * time.Hour, common.AreaNormal, 7, true, true},
	} {
		now := start.Add(step.offset)
		capture := &pollCapture{metrics: map[string]otlp.Metric{}, logs: map[string][]otlp.LogRecord{}}
		batch := &common.PollBatch{}
		var emitter common.Emitter = capture
		if step.mode == common.AreaMuted {
			emitter = mutedPollCapture{capture}
		}
		if err := family.Emit(t.Context(), &common.Tick{Now: now, AreaMode: step.mode, World: world, Emitter: emitter, Polls: batch}); err != nil {
			t.Fatal(err)
		}
		var want []common.CompletedPoll
		if step.census {
			want = append(want, common.CompletedPoll{Collector: "m365.teams", Finished: now, Result: common.PollEmpty})
		}
		if step.usage {
			want = append(want, common.CompletedPoll{Collector: "m365.teams_usage", Finished: now, Result: common.PollSuccess})
		}
		if got := batch.Completed(); !slices.Equal(got, want) {
			t.Errorf("%s: completions = %+v, want %+v", now, got, want)
		}
		if len(capture.logs) != 0 {
			t.Errorf("%s: no users or teams to log, got %v", now, eventCounts(capture.logs))
		}
		if step.mode == common.AreaMuted {
			continue
		}
		refresh := time.Date(2027, 1, step.day, 0, 0, 0, 0, time.UTC)
		freshness := capture.metrics["m365.teams_usage.report_refresh_timestamp"].Numbers
		wantFreshness := []otlp.NumberPoint{{Time: now, Value: float64(refresh.Unix()), Attrs: map[string]any{"report_period": "30"}}}
		if !reflect.DeepEqual(freshness, wantFreshness) {
			t.Errorf("%s: freshness = %+v, want only D30 at %s", now, freshness, refresh)
		}
		for name, count := range map[string]int{"teams.device_usage.users": 7, "m365.teams_usage.activity.users": 150, "m365.teams.total": 3} {
			points := capture.metrics[name].Numbers
			if len(points) != count {
				t.Errorf("%s: %s got %d points, want %d", now, name, len(points), count)
			}
			for _, p := range points {
				if p.Value != 0 || !p.Time.Equal(now) {
					t.Errorf("%s: %s got %+v, want a current measured zero", now, name, p)
					break
				}
			}
		}
	}
}

func eventCounts(logs map[string][]otlp.LogRecord) map[string]int {
	counts := make(map[string]int, len(logs))
	for name, rows := range logs {
		counts[name] = len(rows)
	}
	return counts
}

func withoutObservation(metrics map[string]otlp.Metric) map[string]otlp.Metric {
	out := make(map[string]otlp.Metric, len(metrics))
	for name, m := range metrics {
		m.Numbers = slices.Clone(m.Numbers)
		for i := range m.Numbers {
			m.Numbers[i].Time = time.Time{}
		}
		out[name] = m
	}
	return out
}
