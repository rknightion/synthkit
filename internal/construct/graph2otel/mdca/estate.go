// SPDX-License-Identifier: AGPL-3.0-only

package mdca

import (
	"crypto/sha256"
	"fmt"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

const (
	hour = time.Hour
	day  = 24 * hour
)

// A small catalogue represents the main services visible to this one batch
// feed, not every web destination. Uptake runs from everyday collaboration to
// occasional specialist tools; transactions include background sync/API calls.
type app struct {
	key, name, category  string
	risk, divisor, burst int
	domains              int
	tag                  string
}

var catalogue = [...]app{
	{key: "shared-desk", name: "Shared Desk", category: "collaboration", risk: 3, divisor: 1, burst: 6, domains: 3},
	{key: "file-shelf", name: "File Shelf", category: "cloudStorage", risk: 4, divisor: 4, burst: 5, domains: 3},
	{key: "meeting-floor", name: "Meeting Floor", category: "onlineMeetings", risk: 6, divisor: 5, burst: 3, domains: 4},
	{key: "source-workbench", name: "Source Workbench", category: "codeHosting", risk: 7, divisor: 12, burst: 3, domains: 2},
	{key: "draft-assistant", name: "Draft Assistant", category: "generativeAi", risk: 9, divisor: 16, burst: 2, domains: 1},
	{key: "access-gateway", name: "Access Gateway", category: "security", risk: 10, divisor: 2, burst: 4, domains: 2, tag: "Protected"},
	{key: "content-relay", name: "Content Relay", category: "contentSharing", risk: 5, divisor: 7, burst: 5, domains: 54},
	{key: "status-board", name: "Status Board", category: "websiteMonitoring", divisor: 20, burst: 1},
}

const (
	streamName       = "Office traffic batch feed"
	repairCycleHours = 173 // about a week, without fixing the same weekday/hour
)

type estate struct {
	streamID string
	created  time.Time
	staff    map[*time.Location]int
	users    int
	phase    uint64
}

func newEstate(world *common.World, now time.Time) *estate {
	digest := sha256.Sum256([]byte("mdca-stream:" + world.TenantID))
	locations := make(map[string]*time.Location, len(world.Sites))
	for _, site := range world.Sites {
		locations[site.ID] = site.Location
	}
	staff := make(map[*time.Location]int, len(locations))
	for _, user := range world.Users {
		loc := locations[user.SiteID]
		if loc == nil {
			loc = time.UTC
		}
		staff[loc]++
	}
	return &estate{
		streamID: fmt.Sprintf("discovery-%x", digest[:12]),
		// This is a configured, established source with a full 30-day window
		// when the synthetic exporter begins observing it.
		created: now.UTC().Truncate(day).Add(-35 * day),
		staff:   staff,
		users:   len(world.Users),
		phase:   world.Seed % repairCycleHours,
	}
}

func (e *estate) staffed(at time.Time) int {
	active := 0
	for loc, users := range e.staff {
		local := at.In(loc)
		if local.Weekday() != time.Saturday && local.Weekday() != time.Sunday && local.Hour() >= 8 && local.Hour() < 18 {
			active += users
		} else {
			active += users / 12 // off-hours automation and occasional staff
		}
	}
	return active
}

func (a app) transactions(active int) int {
	return active / a.divisor * a.burst
}

type batch struct {
	uploaded, verdict time.Time
	failed            bool
}

// One hourly aggregate file is plausible for a managed gateway feed. A rare
// format mismatch (about one per week) leaves no aggregate usage for that file.
func (e *estate) batch(slot time.Time) batch {
	index := uint64(slot.Unix() / int64(hour.Seconds()))
	uploaded := slot.Add(3 * time.Minute)
	return batch{
		uploaded: uploaded,
		verdict:  uploaded.Add(time.Duration(4+(index+e.phase)%13) * time.Minute),
		failed:   (index+e.phase)%repairCycleHours == 0,
	}
}

func usage(active int) (transactions, apps int) {
	for _, a := range catalogue {
		if count := a.transactions(active); count > 0 {
			transactions += count
			apps++
		}
	}
	return transactions, apps
}
