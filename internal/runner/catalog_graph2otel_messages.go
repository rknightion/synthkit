// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"math"
	"math/bits"
	"math/rand/v2"
	"time"

	defenderoffice "github.com/rknightion/synthkit/internal/construct/graph2otel/defender-office"
	exchangetrace "github.com/rknightion/synthkit/internal/construct/graph2otel/exchange-trace"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/ledger"
)

// Mint once per source window. Projections of the same delivery must share
// the resulting Episode, including its distinct Internet and network IDs.
func graphMessageSource(world *common.World, office bool) exchangetrace.EpisodeSource {
	// The 15-minute Office slices straddle the 10-minute trace boundaries.
	// Retain the overlapping trace windows, including the one partially
	// observed by Office before the next Exchange poll.
	windows := map[time.Time][]exchangetrace.EpisodeObservation{}
	return func(tenant string, from, to time.Time) []exchangetrace.EpisodeObservation {
		if tenant != world.TenantID || to.Sub(from) != 10*time.Minute {
			return nil
		}
		end := to.UTC()
		if rows, ok := windows[end]; ok {
			return rows
		}
		for key := range windows {
			if key.Before(end.Add(-30 * time.Minute)) {
				delete(windows, key)
			}
		}
		rows := graphMessageWindow(world, from, to)
		if office {
			for i, row := range rows {
				// A small minority of inbound deliveries are held for review.
				// Sample independently of the RNG sequence used to populate the inbox.
				if row.Status == "Delivered" && row.Episode.Sender().UserID == "" && int(*row.Size)%40 == 0 {
					rows[i].Status = "Quarantined"
				}
			}
		}
		windows[end] = rows
		return rows
	}
}

func officeEpisodes(source exchangetrace.EpisodeSource) defenderoffice.EpisodeSource {
	trace := common.Clock{Interval: 10 * time.Minute, PublicationLag: 15 * time.Minute}
	return func(tenant string, from, to time.Time) []defenderoffice.EpisodeObservation {
		var out []defenderoffice.EpisodeObservation
		// First trace window containing an instant strictly after from.
		first := trace.CollectionTime(from.Add(time.Nanosecond))
		for poll := first; ; poll = poll.Add(trace.Interval) {
			begin, end := trace.EventWindow(poll)
			for _, row := range source(tenant, begin, end) {
				at, err := time.Parse(time.RFC3339, row.Received)
				if err == nil && at.After(from) && !at.After(to) {
					out = append(out, defenderoffice.EpisodeObservation{Episode: row.Episode, Received: at, Status: row.Status})
				}
			}
			if !end.Before(to) {
				return out
			}
		}
	}
}

func graphMessageWindow(world *common.World, from, to time.Time) []exchangetrace.EpisodeObservation {
	// Model a weekday office inbox with roughly three short notes an hour
	// over a ten-hour shift. Sample at most 100 active desks per poll in large
	// directories. Off-shift windows and empty offices can be entirely quiet.
	local := to.In(world.Sites[0].Location)
	if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday || local.Hour() < 8 || local.Hour() >= 18 {
		return nil
	}
	// PCG only positions fictional traffic. The ledger mints all event IDs.
	window := to.Sub(from)
	if window <= 0 {
		return nil
	}
	seconds := to.Unix()
	// Preserve the sign bit for pre-epoch simulation clocks.
	seed := uint64(seconds & math.MaxInt64)
	if seconds < 0 {
		seed |= 1 << 63
	}
	rng := rand.NewPCG(world.Seed^0x6d61696c, seed)
	// Keep the original math/rand/v2 bounded sequence, including the
	// low-bit mask for powers of two and rejection of partial buckets.
	draw := func(bound uint64) uint64 {
		if bound&(bound-1) == 0 {
			return rng.Uint64() & (bound - 1)
		}
		for {
			bucket, remainder := bits.Mul64(rng.Uint64(), bound)
			if remainder >= -bound%bound {
				return bucket
			}
		}
	}
	n := len(world.Users)
	member := func(i uint64) messagefacts.Member {
		return messagefacts.Member{TenantID: world.TenantID, UserID: world.Users[i].ID}
	}
	var rows []exchangetrace.EpisodeObservation
	for range min(n, 100) {
		if draw(2) == 0 {
			continue
		}
		i := draw(uint64(n))
		row := exchangetrace.EpisodeObservation{
			Recipient: member(i), Status: "Delivered", Subject: "Office update",
			Received: to.Add(-time.Duration(draw(uint64(window)) & math.MaxInt64)).UTC().Format(time.RFC3339Nano),
			FromIP:   "192.0.2.17",
		}
		// Assume some colleagues have remote mailboxes behind an outbound
		// relay. External inbound mail has no ToIP in the pinned mapper.
		var sender *messagefacts.Member
		if n > 1 && draw(2) == 0 {
			colleague := member((i + 1) % uint64(n))
			sender = &colleague
			row.FromIP, row.ToIP = "198.51.100.21", "203.0.113.9"
		}
		episode, err := messagefacts.New(world, ledger.NewEventGUID(), sender, row.Recipient)
		if err != nil {
			continue // Never substitute an address for an invalid directory member.
		}
		row.Episode = episode
		// Illustrative office mail with headers and a short body, and an
		// occasional delivery failure (one in a hundred attempts).
		size := float64(2048 + draw(30*1024))
		row.Size = &size
		if draw(100) == 0 {
			row.Status = "Failed"
		}
		rows = append(rows, row)
	}
	return rows
}
