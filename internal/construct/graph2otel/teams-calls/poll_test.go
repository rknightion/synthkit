// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"context"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
)

func TestPreparationReportsOnlyActualRegisteredRecordPolls(t *testing.T) {
	family, _ := NewProjection()
	world, err := common.NewWorld("actual-record-polls", common.TenantConfig{})
	if err != nil {
		t.Fatal(err)
	}
	// Zero demand makes the owning scan genuinely empty. Start off-grid to
	// distinguish actual completion times from the eligibility boundaries.
	start := time.Date(2026, 2, 3, 10, 2, 15, 0, time.UTC)
	for _, tc := range []struct {
		name       string
		collectors []common.Collector
		registered bool
	}{
		{"records", family.Collectors, true},
		{"report-only", []common.Collector{{Name: "teams.pstn_calls", Transport: common.TransportGraph, Interval: 5 * time.Minute}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prep := NewPreparation(nil, &WorkloadProfile{})
			for _, step := range []struct {
				minutes int
				due     bool
			}{
				{0, true}, {1, false}, {3, true}, {3, false}, {4, false},
				// Miss several boundaries, then do just one scan at resumption.
				{20, true}, {21, false}, {23, true},
			} {
				now := start.Add(time.Duration(step.minutes) * time.Minute)
				tick := &common.Tick{World: world, Now: now, Collectors: tc.collectors, Polls: &common.PollBatch{}}
				if _, err := prep(context.Background(), tick); err != nil {
					t.Fatal(err)
				}
				polls := tick.Polls.Completed()
				if !step.due || !tc.registered {
					if len(polls) != 0 {
						t.Fatalf("%v: unexpected poll %+v", now, polls)
					}
					continue
				}
				if len(polls) != 1 {
					t.Fatalf("%v: completed polls = %d, want exactly one", now, len(polls))
				}
				p := polls[0]
				if p.Collector != "teams.call_records" || !p.Finished.Equal(now) || p.Result != common.PollEmpty ||
					p.Duration <= 0 || p.Duration >= time.Minute || p.Watermark != nil || p.Err != nil || p.Cause != "" {
					t.Fatalf("%v: unexpected owning record poll %+v", now, p)
				}
			}
		})
	}
}

func TestRecordPollReconcilesIncompleteInput(t *testing.T) {
	start := time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)
	t.Run("expired-version", func(t *testing.T) {
		for _, valid := range []bool{false, true} {
			s := newScheduler(population{}, testMint())
			s.queue = releaseQueue{{call: &Call{Start: start.Add(-7 * 24 * time.Hour)}, at: start, count: 1, version: 1}}
			if valid {
				s.queue = append(s.queue, &pendingCall{call: &Call{Start: start.Add(-30 * time.Minute)}, at: start, order: 1, count: 1, version: 1})
			}
			batch, scan := s.advance(start, environment{})
			poll := scan.complete(start, len(batch.Versions))
			want, accepted := common.PollFailure, 0
			if valid {
				want, accepted = common.PollPartial, 1
			}
			if len(batch.Versions) != accepted || poll.Result != want || poll.Cause != "accounting_mismatch" || poll.Watermark != nil {
				t.Fatalf("valid version=%t: accepted %d and reported %+v", valid, len(batch.Versions), poll)
			}
		}
	})
	t.Run("source-minutes-skipped", func(t *testing.T) {
		s := newScheduler(population{sites: []sitePopulation{{employeePerMinute: 10}}}, testMint())
		// Only a skipped source minute would have had arrivals.
		env := environment{arrivalFactor: func(_ callfacts.Site, at time.Time) float64 {
			if !at.Before(start) && at.Before(start.Add(time.Minute)) {
				return 1
			}
			return 0
		}}
		s.advance(start.Add(-5*time.Minute), env)
		// Resume at the first due tick after jumping past the catch-up cap.
		// That scan and following scans cannot certify the lost cohort.
		for _, offset := range []time.Duration{61 * time.Minute, 65 * time.Minute, 70 * time.Minute} {
			now := start.Add(offset)
			batch, scan := s.advance(now, env)
			poll := scan.complete(now, len(batch.Versions))
			if len(batch.Versions) != 0 || poll.Result != common.PollFailure || poll.Cause != "accounting_mismatch" || poll.Watermark != nil {
				t.Fatalf("at %v: incomplete source reported as %+v", now, poll)
			}
		}
	})
}
