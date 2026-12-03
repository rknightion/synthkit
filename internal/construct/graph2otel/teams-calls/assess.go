// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"net/netip"
	"strings"
	"unicode"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
)

// Assessor resolves graph observations against one tenant's inventory.
type Assessor struct {
	Sites  []callfacts.Site
	Domain string
}

// Assess hydrates and classifies a version without mutating the source tree.
func (a Assessor) Assess(c *callfacts.Call) callfacts.Record {
	r := callfacts.Record{Rollup: callfacts.Rollup{Health: unclassified}}
	byID := make(map[string]callfacts.Identity, len(c.Roster))
	seenRows := make(map[string]bool, len(c.Roster))
	for _, row := range c.Roster {
		id := row.Identity
		if id.ID != "" {
			byID[id.ID] = id
		}
		if row.ID != "" {
			fallback := id
			fallback.ID = firstText(id.ID, row.ID)
			byID[row.ID] = fallback
			if seenRows[row.ID] {
				continue
			}
			seenRows[row.ID] = true
		}
		r.Roster = append(r.Roster, row)
		countParticipant(&r.Counts, id.Kind)
	}
	r.Organizer = fillIdentity(c.Organizer, byID)
	var tcp, udp int
	seenIP := make(map[netip.Addr]string)
	for _, session := range c.Sessions {
		observeEndpoints(&r, session.Failure, session.Caller, session.Callee)
		for _, segment := range session.Segments {
			if segment.Failure != nil {
				r.Failures = append(r.Failures, *segment.Failure)
			}
			for _, endpoint := range [...]*callfacts.Endpoint{segment.Caller, segment.Callee} {
				if endpoint != nil {
					observeEndpoints(&r, nil, *endpoint)
				}
			}
			for _, media := range segment.Media {
				caller := a.side(session.Caller, segment.Caller, media.CallerNetwork, media.CallerDevice, byID)
				callee := a.side(session.Callee, segment.Callee, media.CalleeNetwork, media.CalleeDevice, byID)
				for _, stream := range media.Streams {
					if stream.Start.IsZero() {
						stream.Start = segment.Start
					}
					if stream.End.IsZero() {
						stream.End = segment.End
					}
					s := callfacts.StreamObservation{SessionID: session.ID, SegmentID: segment.ID, Stream: stream,
						Media: mediaKind(media.Label), MediaLabel: media.Label, Caller: caller, Callee: callee,
						SessionFailure: session.Failure, SegmentFailure: segment.Failure, Verdict: ClassifyStream(media.Label, stream.Measurements)}
					r.Streams = append(r.Streams, s)
					observeQuality(&r.Rollup, s)
					if strings.EqualFold(caller.Transport, "tcp") || strings.EqualFold(callee.Transport, "tcp") {
						tcp++
					}
					if strings.EqualFold(caller.Transport, "udp") || strings.EqualFold(callee.Transport, "udp") {
						udp++
					}
					if !r.Rollup.SharedReflexiveIP {
						r.Rollup.SharedReflexiveIP = repeatedAddress(seenIP, caller) || repeatedAddress(seenIP, callee)
					}
				}
			}
		}
	}
	switch {
	case tcp > udp:
		r.Rollup.DominantTransport = "tcp"
	case udp > tcp:
		r.Rollup.DominantTransport = "udp"
	case tcp > 0:
		r.Rollup.DominantTransport = "mixed"
	}
	return r
}

func observeEndpoints(r *callfacts.Record, f *callfacts.Failure, endpoints ...callfacts.Endpoint) {
	if f != nil {
		r.Failures = append(r.Failures, *f)
	}
	for _, ep := range endpoints {
		a := ep.Agent
		if a.Platform != "" || a.ProductFamily != "" || a.Version != "" {
			r.Clients = append(r.Clients, a)
		}
	}
}

func countParticipant(p *callfacts.ParticipantCounts, kind string) {
	p.Total++
	switch kind {
	case "user":
		p.Users++
	case "guest":
		p.Guests++
	case "pstn":
		p.PSTN++
	case "app":
		p.Apps++
	case "device":
		p.Devices++
	default:
		p.Unknown++
	}
}

func observeQuality(q *callfacts.Rollup, s callfacts.StreamObservation) {
	switch s.Verdict.Health {
	case poor:
		q.Health = poor
		q.PoorStreams++
	case good:
		if q.Health == unclassified {
			q.Health = good
		}
	}
	m := s.Measurements
	q.WorstRTTMs = highest(q.WorstRTTMs, m.AverageRTTMs, m.MaxRTTMs)
	q.WorstJitterMs = highest(q.WorstJitterMs, m.AverageJitterMs, m.MaxJitterMs, m.AverageAudioJitterMs, m.MaxAudioJitterMs)
	q.WorstLoss = highest(q.WorstLoss, m.AverageLoss, m.MaxLoss, m.VideoPacketLoss)
}

func highest(best *float64, values ...*float64) *float64 {
	for _, next := range values {
		if next != nil && (best == nil || *next > *best) {
			best = next
		}
	}
	return best
}

func repeatedAddress(seen map[netip.Addr]string, side callfacts.Side) bool {
	ip, err := netip.ParseAddr(side.ReflexiveIP)
	id := side.Identity.ID
	if id == "" || err != nil || ip.Zone() != "" || !ip.IsGlobalUnicast() {
		return false
	}
	ip = ip.Unmap()
	if other, ok := seen[ip]; ok {
		return other != id
	}
	seen[ip] = id
	return false
}

func (a Assessor) side(parent callfacts.Endpoint, segment *callfacts.Endpoint, net callfacts.Network, device callfacts.Device, byID map[string]callfacts.Identity) callfacts.Side {
	ep := parent
	if segment != nil {
		ep = *segment
		id := &ep.Identity
		if *id == (callfacts.Identity{}) {
			*id = parent.Identity
		} else if id.ID != "" && id.ID == parent.Identity.ID {
			id.UPN = firstText(id.UPN, parent.Identity.UPN)
			id.DisplayName = firstText(id.DisplayName, parent.Identity.DisplayName)
		}
	}
	ep.Identity = fillIdentity(ep.Identity, byID)
	id := ep.Identity
	if segment == nil || segment.Identity == (callfacts.Identity{}) ||
		id.ID != "" && id.ID == parent.Identity.ID || id.UPN != "" && strings.EqualFold(id.UPN, parent.Identity.UPN) {
		if ep.Agent == (callfacts.Agent{}) {
			ep.Agent = parent.Agent
		}
		if ep.Feedback == nil {
			ep.Feedback = parent.Feedback
		}
		ep.DeviceName = firstText(ep.DeviceName, parent.DeviceName)
	}
	site, match := LookupSite(a.Sites, net)
	return callfacts.Side{Endpoint: ep, Network: net, Device: device, Site: site, SiteMatch: match,
		IdentityScope: identityScope(a.Domain, ep.Identity.UPN), IPClass: ipClass(parseIP(net.IP)),
		RelayAddressPresent: parseIP(net.RelayIP).IsGlobalUnicast()}
}

func fillIdentity(id callfacts.Identity, byID map[string]callfacts.Identity) callfacts.Identity {
	fallback := byID[id.ID]
	id.DisplayName = firstText(id.DisplayName, fallback.DisplayName)
	id.UPN = firstText(id.UPN, fallback.UPN)
	id.Kind = firstText(id.Kind, fallback.Kind)
	return id
}

func identityScope(domain, upn string) string {
	local, suffix, ok := strings.Cut(strings.TrimSpace(upn), "@")
	suffix = strings.TrimSuffix(suffix, ".")
	if domain == "" || !ok || local == "" || !dnsName(suffix) || strings.ContainsFunc(local, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) {
		return "unknown"
	}
	if strings.EqualFold(strings.TrimSuffix(domain, "."), suffix) {
		return "internal"
	}
	return "external"
}

func dnsName(name string) bool {
	if len(name) == 0 || len(name) > 253 {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func firstText(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
