// SPDX-License-Identifier: AGPL-3.0-only

package teamscallmetrics

import (
	"context"
	"maps"
	"math"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
)

// NewProjector creates an independent metric projection for one tenant. Bind
// it to the same prepared batch as the Teams call-record log projector.
func NewProjector() func(context.Context, *common.Tick, *callfacts.Batch) error {
	p := projection{sites: make(map[string]bool), calls: make(map[string]accepted)}
	return p.project
}

const (
	pollInterval   = 5 * time.Minute
	callRetention  = 30 * 24 * time.Hour
	maxMetricCalls = 250_000
)

// An empty health marks a call whose first complete version has not been consumed.
type accepted struct {
	start  time.Time
	number int64
	health string
}

type projection struct {
	start, floor, oldest time.Time
	calls                map[string]accepted
	sites                map[string]bool
	totals               cumulative
	clients              clientWindow
}

func (p *projection) project(ctx context.Context, tick *common.Tick, batch *callfacts.Batch) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.start.IsZero() {
		p.start = tick.Now
	}
	p.expire(tick.Now.Add(-callRetention).Truncate(time.Second))
	countMetrics := tick.AreaMode != common.AreaMuted
	for _, v := range batch.Versions {
		p.accept(v, tick.Now, countMetrics)
	}
	collected := len(batch.Versions) > 0
	if tick.AreaMode == common.AreaResumed && batch.Edge != nil {
		// Ordinary versions take priority in the shared acceptance state.
		for _, v := range batch.Edge.Versions {
			if v.AvailableAt.After(tick.Now) {
				continue
			}
			p.accept(v, tick.Now, true)
			collected = true
		}
	}
	if countMetrics {
		p.totals.emit(tick, p.start)
	}
	p.clients.emit(tick, collected)
	return nil
}

func (p *projection) expire(floor time.Time) {
	if !floor.After(p.floor) {
		return
	}
	p.floor = floor
	if p.oldest.IsZero() || !p.oldest.Before(floor) {
		return
	}
	p.oldest = time.Time{}
	maps.DeleteFunc(p.calls, func(_ string, call accepted) bool {
		if call.start.Before(floor) {
			return true
		}
		p.trackOldest(call.start)
		return false
	})
}

func (p *projection) trackOldest(start time.Time) {
	if p.oldest.IsZero() || start.Before(p.oldest) {
		p.oldest = start
	}
}

func (p *projection) accept(v callfacts.Version, now time.Time, countMetrics bool) {
	call := v.Call
	if call == nil || call.Start.IsZero() || call.Start.Before(p.floor) || call.Start.After(now) {
		return
	}
	prev, seen := p.calls[call.ID]
	switch {
	case seen && v.Number <= prev.number:
		return
	case seen && !call.Start.Equal(prev.start):
		if countMetrics {
			p.totals.inc(skipped, labels{"source_time_changed"})
		}
		return
	case !seen && len(p.calls) == maxMetricCalls:
		if countMetrics {
			p.totals.inc(skipped, labels{"capacity"})
		}
		return
	}
	next := accepted{start: call.Start, number: v.Number, health: prev.health}
	p.trackOldest(call.Start)
	if call.End.IsZero() || call.End.Before(call.Start) || call.End.After(now) {
		// Remember the highest version without treating its missing end as a
		// complete observation or a change in health.
		p.calls[call.ID] = next
		return
	}
	next.health = v.Record.Rollup.Health
	p.calls[call.ID] = next
	switch prev.health {
	case "":
		p.first(call, v.Record, countMetrics)
		p.clients.add(call.End, now, v.Record.Clients)
	case "good", "poor", "unclassified":
		if countMetrics && next.health != prev.health {
			p.totals.inc(transitions, labels{prev.health, next.health})
		}
	}
}

func (p *projection) first(call *callfacts.Call, r callfacts.Record, countMetrics bool) {
	if countMetrics {
		p.totals.inc(calls, callLabels(call, r))
	}
	seenFeedback := make(map[feedbackKey]bool)
	for s := range r.DatedStreams() {
		sender, _ := s.Sender()
		// Site slots belong to the warm model, even if no series is observed.
		site := p.metricSite(sender.Site.Name)
		if !countMetrics {
			continue
		}
		dir := direction(s.Direction)
		conn := enum(sender.Network.ConnectionType, "wired", "wifi", "mobile", "tunnel")
		protocol := enum(sender.Network.Transport, "tcp", "udp")
		media := s.Media
		p.totals.inc(streams, labels{media, dir, site, conn, s.Verdict.Health, streamCause(s.Verdict.Cause), protocol, platform(sender.Agent.Platform)})

		key := labels{media, dir, site, conn}
		m := s.Measurements
		loss := m.AverageLoss
		if loss == nil && media == "video" {
			loss = m.VideoPacketLoss
		}
		p.totals.observe(rtt, key, m.AverageRTTMs, 0.001, math.MaxFloat64)
		p.totals.observe(jitter, key, m.AverageJitterMs, 0.001, math.MaxFloat64)
		p.totals.observe(packetLoss, key, loss, 1, 1)
		if media == "audio" && (protocol == "tcp" || protocol == "udp") {
			p.totals.inc(transport, labels{site, protocol})
		}
		p.addFeedback(seenFeedback, feedbackKey{s.SessionID, media, true}, s.Caller.Feedback)
		p.addFeedback(seenFeedback, feedbackKey{s.SessionID, media, false}, s.Callee.Feedback)
	}

	if !countMetrics {
		return
	}
	seenFailures := make(map[labels]bool)
	for _, f := range r.Failures {
		if f.Stage == "" && f.Reason == "" {
			continue
		}
		reason := "unspecified"
		if f.Reason != "" {
			reason = "other"
		}
		key := labels{enum(f.Stage, "callsetup", "midcall"), reason}
		if !seenFailures[key] {
			seenFailures[key] = true
			p.totals.inc(failures, key)
		}
	}
}

func callLabels(call *callfacts.Call, r callfacts.Record) labels {
	known := len(call.Modalities) > 0
	var video, sharing bool
	pstn := r.Counts.PSTN > 0
	for _, modality := range call.Modalities {
		switch strings.ToLower(modality) {
		case "audio", "data":
		case "video":
			video = true
		case "videobasedscreensharing", "screensharing":
			sharing = true
		default:
			known = false
		}
	}
	for _, s := range r.Streams {
		video = video || s.Media == "video"
		sharing = sharing || s.Media == "sharing"
		pstn = pstn || s.Caller.Identity.Kind == "pstn" || s.Callee.Identity.Kind == "pstn"
	}
	return labels{callType(call.Type), r.Rollup.Health, presence(video, known), presence(sharing, known),
		presence(pstn, r.Counts.Total > 0 && r.Counts.Unknown == 0)}
}

type feedbackKey struct {
	session, media string
	caller         bool
}

func (p *projection) addFeedback(seen map[feedbackKey]bool, key feedbackKey, f *callfacts.Feedback) {
	if f == nil || f.Rating == "" || key.session == "" || seen[key] {
		return
	}
	rating := enum(f.Rating, "poor", "good", "bad", "fair", "excellent", "notrated")
	if rating != "notrated" {
		seen[key] = true
		p.totals.inc(feedback, labels{key.media, rating})
	}
}

const maxSites = 16

func (p *projection) metricSite(name string) string {
	if name == "" || name == "unmapped" {
		return "unmapped"
	}
	if name == "overflow" || name == "other" || !validSite(name) {
		return "overflow"
	}
	if p.sites[name] {
		return name
	}
	if len(p.sites) == maxSites {
		return "overflow"
	}
	p.sites[name] = true
	return name
}

func validSite(name string) bool {
	if len(name) == 0 || len(name) > 48 {
		return false
	}
	for i, c := range name {
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' {
			continue
		}
		if i == 0 || !(c >= '0' && c <= '9' || c == ' ' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
