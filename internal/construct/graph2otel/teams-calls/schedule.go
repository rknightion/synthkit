// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"container/heap"
	"math"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/shape"
)

const (
	pollInterval = 5 * time.Minute
	maxCatchUp   = time.Hour
	maxEventAge  = 165 * time.Hour // graph2otel telemetry.EventHorizon at 752c2ae
)

type population struct {
	seed                  uint64
	domain                string
	sites                 []sitePopulation
	explicitWorkload      bool
	employeeOutboundShare float64
}

type sitePopulation struct {
	callfacts.Site
	users                                                    []callfacts.Identity
	subscribers                                              []voicefacts.Subscriber
	services                                                 []voicefacts.ServiceNumber
	outboundNumbers                                          map[string]voicefacts.Number
	trunks                                                   []trunk
	reflexiveIP                                              string
	employeePerMinute, subscriberPerMinute, servicePerMinute float64
}

type trunk struct{ id, fqdn string }

type environment struct {
	arrivalFactor    func(callfacts.Site, time.Time) float64
	degradation      func(callfacts.Site, time.Time) float64
	trunkDegradation func(string, time.Time) float64
}

type scheduler struct {
	p                       population
	rng                     *rand.Rand
	mediaRNG                *rand.PCG
	employeeRNG, inboundRNG *rand.Rand
	revisionRNG             *rand.PCG
	mint                    func() string
	assess                  Assessor
	origin, lastMinute      time.Time
	nextRecordPoll          time.Time
	sourceGapThrough        time.Time
	queue                   releaseQueue
	nextOrder               uint64
}

type pendingCall struct {
	call           *callfacts.Call
	at             time.Time
	order          uint64
	version, count int64
	revise         bool
	latePackets    bool
	record         callfacts.Record
}

type releaseQueue []*pendingCall

func (q releaseQueue) Len() int { return len(q) }
func (q releaseQueue) Less(i, j int) bool {
	return q[i].at.Before(q[j].at) || (q[i].at.Equal(q[j].at) && q[i].order < q[j].order)
}
func (q releaseQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *releaseQueue) Push(x any)   { *q = append(*q, x.(*pendingCall)) }
func (q *releaseQueue) Pop() any {
	last := len(*q) - 1
	x := (*q)[last]
	(*q)[last] = nil
	*q = (*q)[:last]
	return x
}

func newScheduler(p population, mint func() string) *scheduler {
	p.sites = slices.Clone(p.sites)
	a := Assessor{Domain: p.domain}
	for _, site := range p.sites {
		a.Sites = append(a.Sites, site.Site)
	}
	for i, site := range p.sites {
		p.sites[i].reflexiveIP = ownedReflexiveIP(site.Site, a.Sites)
	}
	return newBoundScheduler(p, mint, a)
}

// newBoundScheduler shares a resolved site population without repeating site lookup.
func newBoundScheduler(p population, mint func() string, a Assessor) *scheduler {
	s := &scheduler{p: p, mint: mint, assess: a, rng: rand.New(rand.NewPCG(p.seed, 0x5445414d53))}
	// Calibrated media choices must not consume the shared draws that
	// determine later call clocks and routing outcomes.
	s.mediaRNG = rand.NewPCG(p.seed, 0x4d45444941)
	// Retain the original draw stream for the unconfigured UC-only case.
	// Opt-in clocks are separate so extra inbound calls or menu choices do
	// not move employee starts through the shared detail/model draws.
	s.employeeRNG = s.rng
	if p.explicitWorkload {
		s.employeeRNG = rand.New(rand.NewPCG(p.seed, 0x454d504c4f59))
	}
	s.inboundRNG = rand.New(rand.NewPCG(p.seed, 0x494e424f554e44))
	s.revisionRNG = rand.NewPCG(p.seed, 0x524556495345)
	return s
}

func (s *scheduler) advance(now time.Time, env environment) (*callfacts.Batch, *recordPoll) {
	minute := now.Truncate(time.Minute)
	if s.lastMinute.IsZero() {
		s.origin = minute.Add(-time.Minute)
		s.lastMinute = s.origin
	}
	// A cold tick starts one source minute; do not invent a long backfill on
	// startup or spend unbounded work extrapolating across a clock jump.
	first := s.lastMinute.Add(time.Minute)
	if capped := minute.Add(-maxCatchUp + time.Minute); first.Before(capped) {
		s.noteSourceGap(capped.Add(-time.Minute))
		first = capped
	}
	batch := &callfacts.Batch{Source: callfacts.SourceBatch{
		Origin: s.origin, From: first.Add(-time.Minute), Through: laterTime(s.lastMinute, minute),
	}}
	for at := first; !at.After(minute); at = at.Add(time.Minute) {
		for i, site := range s.p.sites {
			factor := env.factor(site.Site, at.Add(-30*time.Second))
			if !(factor > 0) || math.IsInf(factor, 0) {
				continue
			}
			for range poisson(s.employeeRNG, site.employeePerMinute*factor) {
				s.announce(batch, s.drawEmployee(i, sourceStart(at, s.employeeRNG), env))
			}
			for range poisson(s.inboundRNG, site.subscriberPerMinute*factor) {
				s.announce(batch, s.drawInbound(i, sourceStart(at, s.inboundRNG), env, false))
			}
			for range poisson(s.inboundRNG, site.servicePerMinute*factor) {
				s.announce(batch, s.drawInbound(i, sourceStart(at, s.inboundRNG), env, true))
			}
		}
	}
	s.lastMinute = batch.Source.Through
	slices.SortStableFunc(batch.Calls, func(a, b *callfacts.Call) int { return a.Start.Compare(b.Start) })
	return batch, s.pollRecords(now, batch)
}

func (s *scheduler) pollRecords(now time.Time, batch *callfacts.Batch) *recordPoll {
	if now.Before(s.nextRecordPoll) {
		return nil
	}
	// Poll on startup, then at the first actual tick on/after each due
	// boundary. A jump coalesces overdue work into one scan, not past runs.
	s.nextRecordPoll = now.Truncate(pollInterval).Add(pollInterval)
	work := &recordPoll{sourceGap: !now.After(s.sourceGapThrough)}
	for len(s.queue) != 0 && !s.queue[0].at.After(now) {
		p := heap.Pop(&s.queue).(*pendingCall)
		work.examined++
		if now.Sub(p.call.Start) > maxEventAge {
			continue
		}
		switch {
		case p.version == 1:
			p.record = s.assess.Assess(p.call)
			if p.latePackets {
				withholdAudioPackets(&p.record)
			}
		case p.version == 2 && p.latePackets:
			p.record = s.assess.Assess(p.call)
		case p.version == 2 && p.revise:
			if revised := refineMeasurements(p.call); revised != nil {
				p.record = s.assess.Assess(revised)
			}
		}
		batch.Versions = append(batch.Versions, callfacts.Version{Call: p.call, Number: p.version, AvailableAt: p.at, Record: p.record})
		if p.version < p.count {
			p.version++
			// A missed poll does not create an observation. Defer the next
			// revision until a poll boundary strictly after this actual tick.
			p.at = s.nextRecordPoll
			heap.Push(&s.queue, p)
		}
	}
	return work
}

func sourceStart(minuteEnd time.Time, r *rand.Rand) time.Time {
	return minuteEnd.Add(-time.Minute + time.Duration(1+r.IntN(60000))*time.Millisecond)
}

func (s *scheduler) announce(batch *callfacts.Batch, c *callfacts.Call) {
	batch.Calls = append(batch.Calls, c)
	if connected(c) {
		s.enqueue(c)
	}
}

func (s *scheduler) enqueue(c *callfacts.Call) {
	// About a third of observed calls gained another version, and four was
	// rare. Each revision republishes every record, including unchanged rows.
	count := int64(1)
	if u := s.rng.Float64(); u < .004 {
		count = 4
	} else if u < .05 {
		count = 3
	} else if u < .32 {
		count = 2
	}
	poll := firstRelease(c.End, s.rng.IntN(18*60+1))
	s.nextOrder++
	// Assume one in ten revised calls receives its audio packet counts
	// together in the second response. Keep this draw off the call clock.
	// Match rand/v2.Rand.Float64 by scaling the low 53 bits of each PCG draw.
	const scale = 1 << 53
	late := count > 1 && float64(s.revisionRNG.Uint64()%scale)/scale < .10
	heap.Push(&s.queue, &pendingCall{call: c, at: poll, order: s.nextOrder, count: count, version: 1, revise: count > 1, latePackets: late})
}

// Only the fresh assessment belongs to this version. The shared source
// keeps the original packet draws for the next poll. Video and sharing
// may still classify a call even while all audio evidence is pending.
func withholdAudioPackets(r *callfacts.Record) {
	r.Rollup.Health, r.Rollup.PoorStreams = unclassified, 0
	for i := range r.Streams {
		s := &r.Streams[i]
		if s.Media == "audio" {
			s.Measurements.PacketUtilization = nil
			s.Verdict = ClassifyStream(s.MediaLabel, s.Measurements)
		}
		observeQuality(&r.Rollup, *s)
	}
}

func firstRelease(end time.Time, extraSeconds int) time.Time {
	ready := end.Add(17*time.Minute + time.Duration(extraSeconds)*time.Second)
	poll := ready.Truncate(pollInterval)
	if poll.Before(ready) {
		poll = poll.Add(pollInterval)
	}
	return poll
}

func refineMeasurements(c *callfacts.Call) *callfacts.Call {
	// An accepted update can add packet evidence that was missing from the
	// first hydrated response. Never change what previous consumers saw.
	for i, session := range c.Sessions {
		for j, segment := range session.Segments {
			for k, media := range segment.Media {
				if mediaKind(media.Label) != "audio" {
					continue
				}
				for l, stream := range media.Streams {
					if stream.Measurements.PacketUtilization != nil || stream.Measurements.AverageRTTMs == nil {
						continue
					}
					revised := *c
					revised.Sessions = append([]callfacts.Session(nil), c.Sessions...)
					revised.Sessions[i].Segments = append([]callfacts.Segment(nil), session.Segments...)
					revised.Sessions[i].Segments[j].Media = append([]callfacts.Media(nil), segment.Media...)
					revised.Sessions[i].Segments[j].Media[k].Streams = append([]callfacts.Stream(nil), media.Streams...)
					packets := int64(segment.End.Sub(segment.Start).Seconds() * audioActiveShare * 25)
					revised.Sessions[i].Segments[j].Media[k].Streams[l].Measurements.PacketUtilization = &packets
					return &revised
				}
			}
		}
	}
	return nil
}

func laterTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (env environment) factor(site callfacts.Site, when time.Time) float64 {
	if env.arrivalFactor != nil {
		return env.arrivalFactor(site, when)
	}
	return businessHours(site, when)
}

func businessHours(site callfacts.Site, when time.Time) float64 {
	if site.Location != nil {
		when = when.In(site.Location)
	}
	curve := shape.DefaultCurve()
	return curve.Diurnal(when) * curve.BusinessWeekly(when)
}

func poisson(rng *rand.Rand, rate float64) int {
	// Chunk large means so the product test does not underflow on a large estate.
	count := 0
	for rate > 0 {
		chunk := min(rate, 32)
		limit, product := math.Exp(-chunk), rng.Float64()
		for product > limit {
			count++
			product *= rng.Float64()
		}
		rate -= chunk
	}
	return count
}
