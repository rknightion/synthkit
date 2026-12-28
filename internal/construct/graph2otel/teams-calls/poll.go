// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

const recordCollector = "teams.call_records"

type recordPoll struct {
	examined  int
	sourceGap bool
}

func (s *scheduler) noteSourceGap(lastSkippedMinute time.Time) {
	for _, site := range s.p.sites {
		if site.employeePerMinute > 0 || site.subscriberPerMinute > 0 || site.servicePerMinute > 0 {
			// A skipped source minute could have contributed an eligible call or
			// revision until its latest possible event time ages out of the horizon.
			s.sourceGapThrough = lastSkippedMinute.Add(maxEventAge)
			return
		}
	}
}

func (p recordPoll) observe(tick *common.Tick, accepted int) {
	if tick.Polls == nil {
		return
	}
	for _, collector := range tick.Collectors {
		if collector.Name == recordCollector {
			tick.Source(recordCollector)
			tick.Rows(accepted)
			if h := tick.Polls.Offered(); h != nil {
				h.Dropped = max(0, p.examined-accepted)
			}
			tick.Source("")
			tick.RecordCompletedPoll(p.complete(tick.Now, accepted))
			return
		}
	}
}

func (p recordPoll) complete(now time.Time, accepted int) common.CompletedPoll {
	// Workload assumption, not a Graph measurement: one list operation plus
	// bounded per-version processing work, independent of the export cadence.
	duration := 100*time.Millisecond + time.Duration(min(p.examined, 100))*20*time.Millisecond
	poll := common.CompletedPoll{Collector: recordCollector, Finished: now, Duration: duration, Result: common.PollEmpty}
	if accepted > 0 {
		poll.Result = common.PollSuccess
	}
	if p.sourceGap || p.examined > accepted {
		poll.Cause = "accounting_mismatch"
		poll.Result = common.PollFailure
		if accepted > 0 {
			poll.Result = common.PollPartial
		}
	}
	// The readiness heap scans publication eligibility, not a fully drained
	// source-event-time range. It supplies no checkpoint, even on healthy polls.
	return poll
}
