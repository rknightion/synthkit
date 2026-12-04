// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"math"
	"math/rand/v2"
	"time"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
)

const maxEdgeCalls = 5

type edgeKind uint8

const (
	edgeAbsent edgeKind = iota
	edgeSubscriber
	edgeService
	edgeOutbound
	edgeCollaboration
)

type edgeCandidate struct {
	kind               edgeKind
	site, index, route int
	rate               float64
}

type edgePlan struct {
	demand                           EdgeDemand
	both, attendant, queue           edgeCandidate
	usage, direct, employee, ingress edgeCandidate
}

func planEdge(p population, demand EdgeDemand) edgePlan {
	plan := edgePlan{demand: demand}
	// Prefer subscriber ingress for report-only coverage, then service
	// ingress, then outbound. Keep the first equal-ranked assignment in
	// validated inventory order. No route search is done during sampling.
	phone := func(c edgeCandidate, route callfacts.PhoneRoute) {
		if !demand.PSTN {
			return
		}
		var dst *edgeCandidate
		switch route {
		case callfacts.CallingPlan, callfacts.OperatorConnect:
			dst = &plan.usage
		case callfacts.DirectRouting:
			dst = &plan.direct
		default:
			return
		}
		if dst.kind == edgeAbsent || c.kind < dst.kind {
			*dst = c
		}
	}
	var employeeDemand bool
	for i, site := range p.sites {
		employeeDemand = employeeDemand || site.employeePerMinute > 0
		for j, pair := range site.subscribers {
			if site.subscriberPerMinute > 0 && acceptsNumber(&site, pair.Number) {
				c := edgeCandidate{kind: edgeSubscriber, site: i, index: j, rate: site.subscriberPerMinute}
				phone(c, pair.Number.Route)
				if demand.Records && plan.ingress.kind == edgeAbsent {
					plan.ingress = c
				}
			}
		}
		for j, ingress := range site.services {
			if site.servicePerMinute <= 0 || !acceptsNumber(&site, ingress.Number) {
				continue
			}
			for k, route := range ingress.Routes {
				c := edgeCandidate{kind: edgeService, site: i, index: j, route: k, rate: site.servicePerMinute}
				phone(c, ingress.Number.Route)
				if demand.Records && plan.ingress.kind == edgeAbsent {
					plan.ingress = c
				}
				if !demand.VoiceApps {
					continue
				}
				dst := &plan.queue
				if route.Attendant.ID != "" {
					dst = &plan.attendant
					if route.Queue.ID != "" {
						dst = &plan.both
					}
				}
				if dst.kind == edgeAbsent {
					*dst = c
				}
			}
		}
		for j, u := range site.users {
			if site.employeePerMinute <= 0 {
				break
			}
			number, assigned := site.outboundNumbers[u.ID]
			if assigned && p.employeeOutboundShare > 0 && acceptsNumber(&site, number) {
				phone(edgeCandidate{kind: edgeOutbound, site: i, index: j, rate: site.employeePerMinute * p.employeeOutboundShare}, number.Route)
			}
			if demand.Records && plan.employee.kind == edgeAbsent && len(site.users) >= 2 {
				rate := site.employeePerMinute
				if assigned {
					rate *= 1 - p.employeeOutboundShare
				}
				if rate > 0 {
					plan.employee = edgeCandidate{kind: edgeCollaboration, site: i, index: j, rate: rate}
				}
			}
		}
	}
	// The ingress fallback is for an inbound-only workload, not a way to
	// fill a missing collaboration record in a staffed workload.
	if employeeDemand {
		plan.ingress = edgeCandidate{}
	}
	return plan
}

func (plan edgePlan) sample(source *scheduler, now time.Time, env environment) *callfacts.Cohort {
	// Share the immutable population and builders, not the scheduler's random
	// streams, minute frontier, release heap or poll and revision cursors.
	draw := scheduler{p: source.p, mint: source.mint, assess: source.assess,
		rng: rand.New(rand.NewPCG(source.p.seed, 0x5445414d53454447^uint64(now.UnixNano())))}
	grid := now.UTC().Truncate(pollInterval)
	// Order the starts near G-41m, with distinct source times for separate
	// calls and eligible dispatches in the same grid. The last slot still starts before
	// G-41m, so even a five-minute call and maximum release lag fit by G.
	withinSecond := now.Sub(grid) / time.Duration(pollInterval/time.Second)
	first := grid.Add(-41*time.Minute - maxEdgeCalls*time.Second + withinSecond)
	out := &callfacts.Cohort{}
	var usage, direct, ingress bool
	add := func(candidate edgeCandidate) {
		if candidate.kind == edgeAbsent {
			return
		}
		start := first.Add(time.Duration(len(out.Calls)) * time.Second)
		c := draw.drawEdge(candidate, start, env)
		if c == nil {
			return
		}
		out.Calls = append(out.Calls, c)
		if phone := c.Phone; phone != nil {
			ingress = ingress || phone.Inbound
			switch phone.Route {
			case callfacts.CallingPlan, callfacts.OperatorConnect:
				usage = true
			case callfacts.DirectRouting:
				direct = true // the report includes failed attempts
			}
		}
		if connected(c) {
			out.Versions = append(out.Versions, callfacts.Version{Call: c, Number: 1,
				AvailableAt: firstRelease(c.End, draw.rng.IntN(18*60+1)), Record: draw.assess.Assess(c)})
		}
	}
	if plan.both.kind != edgeAbsent {
		add(plan.both)
	} else {
		add(plan.attendant)
		add(plan.queue)
	}
	if !usage {
		add(plan.usage)
	}
	if !direct {
		add(plan.direct)
	}
	if plan.demand.Records && len(out.Versions) == 0 {
		if plan.employee.kind != edgeAbsent {
			add(plan.employee)
		} else if !ingress {
			add(plan.ingress)
		}
	}
	if len(out.Calls) == 0 {
		return nil
	}
	return out
}

func (s *scheduler) drawEdge(candidate edgeCandidate, start time.Time, env environment) *callfacts.Call {
	site := s.p.sites[candidate.site]
	if rate := candidate.rate * env.factor(site.Site, start); !(rate > 0) || math.IsInf(rate, 0) {
		return nil
	}
	c := s.newCall(site.ID, start)
	var local callfacts.Identity
	userIndex := -1
	switch candidate.kind {
	case edgeService:
		local = s.connectService(c, site, site.services[candidate.index], candidate.route, env)
	case edgeSubscriber:
		pair := site.subscribers[candidate.index]
		local = userIdentity(pair.User)
		c.Phone = s.drawPhone(site, pair.Number, local, true, start, env)
	case edgeOutbound, edgeCollaboration:
		userIndex = candidate.index
		local = site.users[userIndex]
		if candidate.kind == edgeOutbound {
			c.Phone = s.drawPhone(site, site.outboundNumbers[local.ID], local, false, start, env)
		}
	}
	return s.fillCall(c, member{local, candidate.site}, userIndex, env, 5*60)
}
