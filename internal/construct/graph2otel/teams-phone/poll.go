// SPDX-License-Identifier: AGPL-3.0-only

package teamsphone

import (
	"crypto/rand"
	"encoding/hex"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

const (
	pollInterval     = time.Hour
	devicesCollector = "teams.sip_devices"
)

type phonePoll struct {
	numbers, users snapshot
	devices        []twin
	completed      [3]common.CompletedPoll
}

type poller struct {
	next time.Time
}

func (p *poller) collect(now time.Time, inv inventory) (phonePoll, bool) {
	if !p.next.IsZero() && now.Before(p.next) {
		return phonePoll{}, false
	}
	// A snapshot observes current inventory. After a missed poll there is
	// nothing to backfill; the next full interval starts at this observation.
	p.next = now.Add(pollInterval)
	numbers, numberPoll := runSnapshot(now, numbersCollector, inv.numbers, func(rows []numberRow) snapshot {
		return projectNumbers(now, snapshotID(), rows)
	})
	users, userPoll := runSnapshot(now, usersCollector, inv.users, func(rows []userRow) snapshot {
		return projectUsers(now, snapshotID(), rows)
	})
	devices, devicePoll := runSnapshot(now, devicesCollector, inv.devices, projectDevices)
	return phonePoll{numbers, users, devices, [3]common.CompletedPoll{numberPoll, userPoll, devicePoll}}, true
}

func runSnapshot[Row, Projection any](now time.Time, collector string, rows []Row, project func([]Row) Projection) (Projection, common.CompletedPoll) {
	started := time.Now()
	output := project(rows)
	elapsed := time.Since(started)
	// The source facts are the modelled rows, not the emitted gauges or
	// completion markers. These snapshots do not drain a source window.
	result := common.PollEmpty
	if len(rows) != 0 {
		result = common.PollSuccess
	}
	return output, common.CompletedPoll{Collector: collector, Finished: now, Duration: elapsed, Result: result}
}

func snapshotID() string {
	// Pinned inventory poll IDs are 16 random bytes as bare lower-case hex.
	// This is a collector run identity, not a call or directory entity ID.
	var id [16]byte
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}
