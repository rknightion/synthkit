// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"math"
	"math/bits"
	"math/rand/v2"
	"time"

	exchangetrace "github.com/rknightion/synthkit/internal/construct/graph2otel/exchange-trace"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/ledger"
)

// Mint once per source window. Projections of the same delivery must share
// the resulting Episode, including its distinct Internet and network IDs.
func graphMessageSource(world *common.World) exchangetrace.EpisodeSource {
	var lastFrom, lastTo time.Time
	var rows []exchangetrace.EpisodeObservation
	return func(tenant string, from, to time.Time) []exchangetrace.EpisodeObservation {
		if tenant != world.TenantID || !from.Before(to) {
			return nil
		}
		if !from.Equal(lastFrom) || !to.Equal(lastTo) {
			rows = graphMessageWindow(world, from, to)
			lastFrom, lastTo = from, to
		}
		return rows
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
