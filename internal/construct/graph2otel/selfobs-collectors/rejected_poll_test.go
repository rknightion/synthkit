// SPDX-License-Identifier: AGPL-3.0-only

package selfobscollectors

import (
	"reflect"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

func TestCollectorHealthRejectsPollWithoutChangingProjection(t *testing.T) {
	const collector = "teams.call_records"
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := start.Add(10 * time.Minute)
	finished := start.Add(5 * time.Minute)
	cursor := start.Add(-time.Minute)
	for _, tc := range []struct {
		name      string
		collector string
		finished  time.Time
		result    common.PollResult
	}{
		{"duplicate", collector, finished, common.PollFailure},
		{"out-of-order", collector, finished.Add(-time.Second), common.PollFailure},
		{"future", collector, now.Add(time.Second), common.PollFailure},
		{"unknown collector", "teams.network_topology", now, common.PollFailure},
		{"unknown result", collector, now, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newProjection("00000000-0000-4000-8000-000000000001", start, []collectorSpec{
				{name: collector, transport: "graph", interval: 5 * time.Minute},
			})
			if err := p.observePoll(now, common.CompletedPoll{
				Collector: collector, Finished: finished, Duration: time.Second, Result: common.PollSuccess, Watermark: &cursor,
			}, true); err != nil {
				t.Fatal(err)
			}
			before := p.metrics(now, nil)
			clearCursor := time.Time{}
			err := p.observePoll(now, common.CompletedPoll{
				Collector: tc.collector, Finished: tc.finished, Result: tc.result, Watermark: &clearCursor,
			}, true)
			if err == nil {
				t.Error("accepted a poll that should have been rejected")
			}
			if after := p.metrics(now, nil); !reflect.DeepEqual(before, after) {
				t.Error("invalid poll changed the baseline metric snapshot")
			}
		})
	}
}
