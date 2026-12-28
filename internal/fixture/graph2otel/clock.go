// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"time"

	"github.com/rknightion/synthkit/internal/shape"
)

// OverEventHorizon follows graph2otel a9f64b76 internal/telemetry/horizon.go.
// The three-hour margin inside seven days covers queuing and clock skew.
// Undated inventory has no event clock to check.
func OverEventHorizon(event, collection time.Time) bool {
	return !event.IsZero() && collection.Sub(event) > 165*time.Hour
}

// Clock describes a periodic collector's poll grid and its source publication lag.
// Supply a positive interval and non-negative lag for a periodic source.
type Clock struct {
	Interval       time.Duration
	PublicationLag time.Duration
}

// CollectionTime returns the first poll on or after the event becomes visible.
// With no positive interval the source is treated as immediate after publication.
func (c Clock) CollectionTime(event time.Time) time.Time {
	ready := event.Add(c.PublicationLag)
	floor := c.pollFloor(ready)
	if floor.Before(ready) {
		return floor.Add(c.Interval)
	}
	return floor
}

// EventWindow returns the source events in (from,to] first visible at the
// latest poll at or before collection. Adjacent polls do not double count.
func (c Clock) EventWindow(collection time.Time) (from, to time.Time) {
	to = c.pollFloor(collection).Add(-c.PublicationLag)
	if c.Interval <= 0 {
		return to, to
	}
	return to.Add(-c.Interval), to
}

func (c Clock) pollFloor(at time.Time) time.Time {
	if c.Interval <= 0 {
		return at
	}
	sinceEpoch := at.Sub(time.Unix(0, 0))
	rem := sinceEpoch % c.Interval
	if rem < 0 {
		rem += c.Interval
	}
	return at.Add(-rem)
}

// ArrivalFactor applies the standard business-hours curve in the source site's
// local time. It honours the live volume knob without drawing from the shape RNG.
func ArrivalFactor(eng *shape.Engine, site Site, event time.Time) float64 {
	local := event.In(site.Location)
	curve := shape.DefaultCurve()
	return curve.Diurnal(local) * curve.BusinessWeekly(local) * eng.VolumeMultiplier()
}
