// SPDX-License-Identifier: AGPL-3.0-only

package teamscallmetrics

import (
	"maps"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type clientWindow struct {
	byEndMinute map[time.Time]map[labels]uint64
	lastPoll    time.Time
	snapshot    []otlp.NumberPoint
}

func clientFloor(now time.Time) time.Time { return now.Truncate(time.Minute).Add(-59 * time.Minute) }

func (w *clientWindow) add(end, now time.Time, clients []callfacts.Agent) {
	minute := end.Truncate(time.Minute).UTC()
	if minute.Before(clientFloor(now)) || len(clients) == 0 {
		return
	}
	if w.byEndMinute == nil {
		w.byEndMinute = make(map[time.Time]map[labels]uint64)
	}
	counts := w.byEndMinute[minute]
	if counts == nil {
		counts = make(map[labels]uint64)
		w.byEndMinute[minute] = counts
	}
	seen := make(map[labels]bool)
	for _, a := range clients {
		family := enum(a.ProductFamily, "teams", "skypeforbusiness", "lync", "azurecommunicationservices")
		key := labels{platform(a.Platform), family, versionBucket(a.Version)}
		if !seen[key] {
			seen[key] = true
			counts[key]++
		}
	}
}

func (w *clientWindow) emit(tick *common.Tick, collected bool) {
	// The upstream collector replaces its snapshot on a poll, even an empty
	// one. Exports between polls observe the same snapshot at the new time.
	poll := tick.Now.Truncate(pollInterval)
	if poll.After(w.lastPoll) || collected {
		tick.FreshSource(recordCollector)
		w.lastPoll = poll
		floor := clientFloor(tick.Now)
		maps.DeleteFunc(w.byEndMinute, func(minute time.Time, _ map[labels]uint64) bool {
			return minute.Before(floor) || minute.After(tick.Now)
		})
		totals := make(map[labels]uint64)
		for _, counts := range w.byEndMinute {
			for k, count := range counts {
				totals[k] += count
			}
		}
		w.snapshot = make([]otlp.NumberPoint, 0, len(totals))
		for _, k := range sortedKeys(totals) {
			w.snapshot = append(w.snapshot, otlp.NumberPoint{Attrs: attrs(clientVersions, k), Value: float64(totals[k])})
		}
	} else {
		tick.Source("")
	}
	if tick.AreaMode == common.AreaMuted || len(w.snapshot) == 0 {
		return
	}
	points := make([]otlp.NumberPoint, len(w.snapshot))
	for i, point := range w.snapshot {
		points[i] = point
		points[i].Time = tick.Now
	}
	d := instruments[clientVersions]
	tick.Emitter.Metric(otlp.Metric{Name: d.name, Unit: d.unit, Description: d.description, Kind: otlp.MetricGauge, Numbers: points})
}

func versionBucket(version string) string {
	if version == "" {
		return unknown
	}
	if len(version) > 64 {
		return "other"
	}
	for part := range strings.SplitSeq(version, ".") {
		if part == "" || strings.Trim(part, "0123456789") != "" {
			return "other"
		}
	}
	major, _, _ := strings.Cut(version, ".")
	switch {
	case len(major) == 1:
		return major
	case len(major) == 5 && major[0] == '2':
		return major[:2] + "xxx"
	default:
		return "other"
	}
}
