// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/shape"
)

func TestClockAndSiteBusinessHours(t *testing.T) {
	clock := Clock{Interval: 5 * time.Minute, PublicationLag: 2 * time.Minute}
	event := time.Date(2026, time.December, 7, 12, 1, 10, 0, time.UTC)
	poll := clock.CollectionTime(event)
	wantPoll := time.Date(2026, time.December, 7, 12, 5, 0, 0, time.UTC)
	if !poll.Equal(wantPoll) {
		t.Fatalf("poll = %v, want %v after publication", poll, wantPoll)
	}
	from, to := clock.EventWindow(poll.Add(time.Second))
	if !event.After(from) || event.After(to) || !to.Equal(poll.Add(-clock.PublicationLag)) || !from.Equal(to.Add(-clock.Interval)) {
		t.Fatalf("event %v outside correct window (%v, %v] at poll %v", event, from, to, poll)
	}
	_, previousEnd := clock.EventWindow(poll.Add(-clock.Interval))
	if !from.Equal(previousEnd) || !clock.CollectionTime(to).Equal(poll) {
		t.Fatal("poll windows overlap, leave a gap or miss exact publication boundaries")
	}
	west, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	eng := shape.New("UTC", nil)
	at := time.Date(2026, time.December, 7, 12, 0, 0, 0, time.UTC) // Monday noon UTC, 04:00 Pacific.
	local := Site{Location: time.UTC}
	remote := Site{Location: west}
	if business, night := ArrivalFactor(eng, local, at), ArrivalFactor(eng, remote, at); business <= night || night <= 0 {
		t.Fatalf("local noon = %v and remote night = %v, want local business-hours uplift", business, night)
	}
	if weekday, weekend := ArrivalFactor(eng, local, at), ArrivalFactor(eng, local, at.AddDate(0, 0, -1)); weekday <= weekend {
		t.Fatalf("weekday = %v and weekend = %v, want weekday uplift", weekday, weekend)
	}
	eng.SetVolumeMultiplier(0)
	if got := ArrivalFactor(eng, local, at); got != 0 {
		t.Fatalf("paused arrival factor = %v, want 0", got)
	}
}
