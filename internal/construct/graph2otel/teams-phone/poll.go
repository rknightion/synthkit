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

	// As in M365 health, allow one second per modelled Graph snapshot operation.
	// This is a fixture assumption, not a measure of service or projector latency.
	snapshotOperationDuration = time.Second
)

type phonePoll struct {
	numbers, users snapshot
	devices        []twin
	completed      [3]common.CompletedPoll
}

type poller struct {
	next time.Time
}

func (p *poller) advanceIfDue(now time.Time) bool {
	if !p.next.IsZero() && now.Before(p.next) {
		return false
	}
	// After a missed regular poll there is nothing to backfill; the next
	// full interval starts at this observation.
	p.next = now.Add(pollInterval)
	return true
}

func collectInventory(now time.Time, inv inventory) phonePoll {
	// Each source walk has a logical list operation, even when empty. SIP also
	// reads health sequentially for each modelled device. No HTTP pages or retries
	// are modelled separately.
	numbers, numberPoll := runSnapshot(now, numbersCollector, snapshotOperationDuration, inv.numbers, func(rows []numberRow) snapshot {
		return projectNumbers(now, snapshotID(), rows)
	})
	users, userPoll := runSnapshot(now, usersCollector, snapshotOperationDuration, inv.users, func(rows []userRow) snapshot {
		return projectUsers(now, snapshotID(), rows)
	})
	deviceDuration := time.Duration(1+len(inv.devices)) * snapshotOperationDuration
	devices, devicePoll := runSnapshot(now, devicesCollector, deviceDuration, inv.devices, projectDevices)
	return phonePoll{numbers, users, devices, [3]common.CompletedPoll{numberPoll, userPoll, devicePoll}}
}

func runSnapshot[Row, Projection any](now time.Time, collector string, duration time.Duration, rows []Row, project func([]Row) Projection) (Projection, common.CompletedPoll) {
	output := project(rows)
	// The source facts are the modelled rows, not the emitted gauges or
	// completion markers. These snapshots do not drain a source window.
	result := common.PollEmpty
	if len(rows) != 0 {
		result = common.PollSuccess
	}
	return output, common.CompletedPoll{Collector: collector, Finished: now, Duration: duration, Result: result}
}

func snapshotID() string {
	// Pinned inventory poll IDs are 16 random bytes as bare lower-case hex.
	// This is a collector run identity, not a call or directory entity ID.
	var id [16]byte
	_, _ = rand.Read(id[:])
	return hex.EncodeToString(id[:])
}
