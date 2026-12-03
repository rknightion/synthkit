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
	metrics   map[string]otlp.Metric
	logs      map[string][]otlp.LogRecord
	intervals []common.Collector
}

func (c *pollCapture) CollectorInterval(collector common.Collector) {
	c.intervals = append(c.intervals, collector)
}

func (c *pollCapture) Metric(m otlp.Metric) { c.metrics[m.Name] = m }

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
