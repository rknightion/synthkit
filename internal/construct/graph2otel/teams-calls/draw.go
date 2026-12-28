// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"fmt"
	"math"
	"net/netip"
	"time"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
)

type member struct {
	id   callfacts.Identity
	site int
}

func (s *scheduler) drawEmployee(siteIndex int, start time.Time, env environment) *callfacts.Call {
	site := s.p.sites[siteIndex]
	c := s.newCall(site.ID, start)
	userIndex := s.rng.IntN(len(site.users))
	user := site.users[userIndex]
	if number, assigned := site.outboundNumbers[user.ID]; assigned && s.rng.Float64() < s.p.employeeOutboundShare {
		c.Phone = s.drawPhone(site, number, user, false, start, env)
	}
	return s.fillCall(c, member{user, siteIndex}, userIndex, env, maxCallSeconds)
}

func (s *scheduler) drawInbound(siteIndex int, start time.Time, env environment, toService bool) *callfacts.Call {
	site := s.p.sites[siteIndex]
	c := s.newCall(site.ID, start)
	var local callfacts.Identity
	if toService {
		ingress := site.services[s.rng.IntN(len(site.services))]
		local = s.connectService(c, site, ingress, -1, env)
	} else {
		pair := site.subscribers[s.rng.IntN(len(site.subscribers))]
		local = userIdentity(pair.User)
		c.Phone = s.drawPhone(site, pair.Number, local, true, start, env)
	}
	return s.fillCall(c, member{local, siteIndex}, -1, env, maxCallSeconds)
}

func (s *scheduler) connectService(c *callfacts.Call, site sitePopulation, ingress voicefacts.ServiceNumber, routeIndex int, env environment) callfacts.Identity {
	local := callfacts.Identity{ID: ingress.Account.ID, DisplayName: ingress.Account.DisplayName, UPN: ingress.Account.UPN, Kind: "app"}
	c.Phone = s.drawPhone(site, ingress.Number, local, true, c.Start, env)
	if connected(c) {
		if routeIndex < 0 {
			routeIndex = s.rng.IntN(len(ingress.Routes))
		}
		c.Phone.VoiceApp = s.drawVoiceApp(ingress.Routes[routeIndex])
	}
	return local
}

func connected(c *callfacts.Call) bool {
	return c.Phone == nil || c.Phone.RoutingResult == nil || c.Phone.RoutingResult.Successful
}

func (s *scheduler) newCall(siteID string, start time.Time) *callfacts.Call {
	return &callfacts.Call{ID: s.mint(), SiteID: siteID, Type: "groupCall", Start: start, Modalities: []string{"audio"}}
}

const maxCallSeconds = 3600

func (s *scheduler) fillCall(c *callfacts.Call, local member, userIndex int, env environment, maxSeconds float64) *callfacts.Call {
	r := s.rng
	members := []member{local}
	if c.Phone != nil {
		p := c.Phone
		remote := member{callfacts.Identity{ID: s.mint(), Kind: "pstn"}, -1}
		if p.Inbound {
			members = append([]member{remote}, members...)
		} else {
			members = append(members, remote)
		}
		if p.RoutingResult != nil && !p.RoutingResult.Successful {
			c.Organizer, c.Modalities = members[0].id, nil
			c.End = c.Start.Add(time.Duration(2+r.IntN(7)) * time.Second)
			return c // attempted setup, not connected media or a VAAC leg
		}
		if p.VoiceApp == nil && r.Float64() < .25 {
			c.Type = "peerToPeer"
		}
	} else if r.Float64() < .3 {
		c.Type = "peerToPeer"
	}
	// Only internal collaboration samples additional employees. The phone
	// roster is the addressed endpoint and the external caller/callee, not
	// an implied answering agent or a random subscriber behind an app.
	var expandGroup bool
	if c.Phone == nil {
		users := s.p.sites[local.site].users
		target := 2
		if c.Type == "groupCall" {
			target = 3
			// Half of internal groups have four to six people. Keep the
			// original 6% on the shared stream. Additional participants
			// and their sessions must not shift later phone outcomes.
			switch u := r.Float64(); {
			case u < .06:
				target += 1 + r.IntN(3)
			case u < .50 && len(users) > target:
				expandGroup = true
			}
		}
		for next := 1; len(members) < target && next < len(users); next++ {
			members = append(members, member{users[(userIndex+next)%len(users)], local.site})
		}
	}
	if c.Phone == nil && len(members) >= 2 && r.Float64() < .04 {
		members[len(members)-1] = member{callfacts.Identity{ID: s.mint(), Kind: "guest"}, -1}
	}
	c.Organizer = members[0].id
	for _, m := range members {
		c.Roster = append(c.Roster, callfacts.Participant{ID: s.mint(), Identity: m.id})
	}
	if c.Phone == nil {
		// Source modalities: audio dominates; most video/share belongs to
		// internal collaboration, not the PSTN contact-centre cohort.
		if r.Float64() < .27 {
			c.Modalities = append(c.Modalities, "video")
		}
		if r.Float64() < .12 {
			c.Modalities = append(c.Modalities, "videoBasedScreenSharing")
		}
		if c.Type == "groupCall" && r.Float64() < .10 {
			c.JoinWebURL = "https://meet." + s.p.domain + "/join/" + c.ID
		}
	}
	// Measured p50/p90 seconds: group calls 34/182, peer calls 115/380.
	p50, p90 := 34.0, 182.0
	if c.Type == "peerToPeer" {
		p50, p90 = 115, 380
	}
	seconds := math.Round(p50 * math.Exp(r.NormFloat64()*math.Log(p90/p50)/1.282))
	c.End = c.Start.Add(time.Duration(max(5, min(seconds, maxSeconds))) * time.Second)
	if c.Phone != nil && c.Phone.VoiceApp != nil {
		c.Phone.VoiceApp.Start, c.Phone.VoiceApp.End = c.Start, c.End
	}
	for _, other := range members[1:] {
		c.Sessions = append(c.Sessions, s.drawSession(c, members[0], other, env))
	}
	if expandGroup {
		// Append after guest selection so the original sessions keep their
		// endpoint kinds and draw counts, even when a guest joins.
		p := s.p
		p.seed ^= uint64(c.Start.UnixNano()) ^ 0x524f53544552
		extra := newBoundScheduler(p, s.mint, s.assess)
		users := p.sites[local.site].users
		target := min(len(users), len(members)+1+extra.rng.IntN(3))
		for i := len(members); i < target; i++ {
			other := member{users[(userIndex+i)%len(users)], local.site}
			c.Roster = append(c.Roster, callfacts.Participant{ID: s.mint(), Identity: other.id})
			c.Sessions = append(c.Sessions, extra.drawSession(c, local, other, env))
		}
	}
	return c
}

func (s *scheduler) drawPhone(site sitePopulation, number voicefacts.Number, local callfacts.Identity, inbound bool, at time.Time, env environment) *callfacts.PhoneCall {
	p := &callfacts.PhoneCall{Route: number.Route, Inbound: inbound, ReportID: s.mint(), IsServiceNumber: local.Kind == "app"}
	if p.IsServiceNumber {
		p.ResourceAccount = local
	} else {
		p.Subscriber = local
	}
	// The fictional external pool (US 555-0100 through -0199) is separate
	// from the tenant's fictional number reservations. Keys are never phone numbers.
	remote := fmt.Sprintf("+120255501%02d", s.rng.IntN(100))
	p.From, p.To = number.E164, remote
	if inbound {
		p.From, p.To = remote, number.E164
	}
	if p.Route == callfacts.DirectRouting {
		t := site.trunks[s.rng.IntN(len(site.trunks))]
		p.TrunkID, p.TrunkFQDN = t.id, t.fqdn
		p.RoutingCorrelationID = s.mint()
		p.RoutingResult = s.routingResult(t.fqdn, at, env)
	}
	return p
}

func (s *scheduler) drawVoiceApp(route callfacts.VoiceAppRoute) *callfacts.VoiceAppCall {
	v := &callfacts.VoiceAppCall{Attendant: route.Attendant, Queue: route.Queue}
	if route.Attendant.ID != "" {
		v.ConferenceID = s.mint()
	}
	if route.Queue.ID != "" {
		v.DialogID = s.mint()
	}
	return v
}

func (s *scheduler) routingResult(fqdn string, at time.Time, env environment) *callfacts.RoutingResult {
	var degradation float64
	if env.trunkDegradation != nil {
		degradation = min(1, env.trunkDegradation(fqdn, at))
	}
	if s.rng.Float64() < degradation {
		return &callfacts.RoutingResult{SIPCode: 503, Phrase: "Service Unavailable"}
	}
	// The measured trunk was mostly 200 OK, with a small 404 tail and
	// rare failed/rejected attempts. These codes are status, not root cause.
	switch u := s.rng.Float64(); {
	case u < .022:
		return &callfacts.RoutingResult{SIPCode: 404, Phrase: "Not Found"}
	case u < .027:
		return &callfacts.RoutingResult{SIPCode: 487, Phrase: "Request Terminated"}
	case u < .030:
		return &callfacts.RoutingResult{SIPCode: 486, Phrase: "Busy Here"}
	default:
		return &callfacts.RoutingResult{Successful: true, SIPCode: 200, Phrase: "OK"}
	}
}

func (s *scheduler) drawSession(c *callfacts.Call, caller, callee member, env environment) callfacts.Session {
	r := s.rng
	session := callfacts.Session{ID: s.mint(), Caller: s.endpoint(caller), Callee: s.endpoint(callee)}
	// Most sessions have a single segment. A smaller share reflects a media
	// handoff or reconnection, which can change the network measurements.
	ends := []time.Time{c.End}
	if r.Float64() < .08 && c.End.Sub(c.Start) >= 10*time.Second {
		ends = []time.Time{c.Start.Add(c.End.Sub(c.Start) / 2), c.End}
	}
	segmentStart := c.Start
	for _, end := range ends {
		segment := callfacts.Segment{ID: s.mint(), Start: segmentStart, End: end}
		labels := []string{"main-audio"}
		for _, modality := range c.Modalities[1:] {
			switch modality {
			case "video":
				labels = append(labels, "main-video")
			case "videoBasedScreenSharing":
				label := "applicationsharing-video"
				if r.Float64() < .25 {
					label = "main-vbss"
				}
				labels = append(labels, label)
			}
		}
		if r.Float64() < .15 {
			labels = append(labels, "data")
		}
		for _, label := range labels {
			media := callfacts.Media{Label: label, CallerNetwork: s.network(caller, session.Caller.Agent.Platform), CalleeNetwork: s.network(callee, session.Callee.Agent.Platform)}
			media.CallerDevice = s.device(caller)
			media.CalleeDevice = s.device(callee)
			severity := max(s.severity(caller, segmentStart, env), s.severity(callee, segmentStart, env))
			if session.Failure == nil && r.Float64() < .008 {
				session.Failure = &callfacts.Failure{Stage: "callSetup", Reason: "Media establishment timed out"}
			}
			if segment.Failure == nil && r.Float64() < .009 {
				segment.Failure = &callfacts.Failure{Stage: "midcall", Reason: "Media transport interrupted"}
			}
			for i, direction := range [...]string{"callerToCallee", "calleeToCaller"} {
				sender, network, agent := caller, media.CallerNetwork, session.Caller.Agent
				if i == 1 {
					sender, network, agent = callee, media.CalleeNetwork, session.Callee.Agent
				}
				metrics := s.measure(mediaKind(label), sender, network, agent.Platform, severity, end.Sub(segmentStart))
				media.Streams = append(media.Streams, callfacts.Stream{ID: s.mint(), Direction: direction, Measurements: metrics})
			}
			segment.Media = append(segment.Media, media)
		}
		session.Segments = append(session.Segments, segment)
		segmentStart = end
	}
	return session
}

func (s *scheduler) severity(m member, when time.Time, env environment) float64 {
	if m.site < 0 || env.degradation == nil {
		return 0
	}
	v := env.degradation(s.p.sites[m.site].Site, when)
	if !(v > 0) {
		return 0
	}
	return min(v, 1)
}

func (s *scheduler) endpoint(m member) callfacts.Endpoint {
	r := s.rng
	ep := callfacts.Endpoint{Identity: m.id}
	switch m.id.Kind {
	case "pstn":
		return ep
	case "app":
		ep.Agent = callfacts.Agent{Header: "Teams service", ProductFamily: "teams", Role: "voicemail", ApplicationID: m.id.ID}
	default:
		p := "windows"
		switch u := r.Float64(); {
		case u < .12:
			p = "macOS"
		case u < .23:
			p = "web"
		case u < .28:
			p = "iOS"
		case u < .32:
			p = "android"
		case u < .35:
			p = "ipPhone"
		}
		ep.Agent = callfacts.Agent{Header: "Teams client", Platform: p, ProductFamily: "teams", Version: "25110.2.4"}
		ep.DeviceName = fmt.Sprintf("Endpoint %03d", 1+r.IntN(500))
		// Microsoft Teams CQD review guide: Rate My Call prompts on 10%
		// of calls. Assume 20% respond, one in ten of those thumbs down.
		// Reuse the endpoint draw so other call facts keep their sequence.
		switch u := r.Float64(); {
		case u < .015:
			ep.Feedback = &callfacts.Feedback{Rating: "notRated"}
		case u < .017:
			ep.Feedback = &callfacts.Feedback{Rating: "bad"}
		case u < .035:
			ep.Feedback = &callfacts.Feedback{Rating: "excellent"}
		}
	}
	return ep
}

// mediaUnit uses the low 53 bits like math/rand/v2.Rand.Float64 to
// preserve the seeded media observations across both schedulers.
func (s *scheduler) mediaUnit() float64 {
	const scale = 1 << 53
	return float64(s.mediaRNG.Uint64()&(scale-1)) / scale
}

func (s *scheduler) network(m member, platform string) callfacts.Network {
	r := s.rng
	if m.site < 0 {
		return callfacts.Network{} // Graph often omits the PSTN/guest side.
	}
	site := s.p.sites[m.site]
	n := callfacts.Network{ConnectionType: "wired", Transport: "udp"}
	switch u := r.Float64(); {
	case (platform == "iOS" || platform == "android") && u < .22:
		n.ConnectionType = "mobile"
	case u < .17:
		n.ConnectionType = "wifi"
	case u < .19:
		n.ConnectionType = "tunnel"
	}
	// Preserve the original endpoint and tunnel draws. An additional
	// independent fallback brings the baseline TCP share to about 15%.
	if r.Float64() < .012 || n.ConnectionType == "tunnel" && r.Float64() < .25 || s.mediaUnit() < .14 {
		n.Transport = "tcp"
	}
	// For mapped endpoints, derive private hosts from the tenant's declared
	// subnets. Browser endpoints may have reflexive evidence only.
	if len(site.Subnets) > 0 && platform != "web" {
		p := site.Subnets[r.IntN(len(site.Subnets))].Masked()
		n.Subnet = p.String()
		n.IP = subnetHost(p, r.IntN(254)+1).String()
	}
	if r.Float64() < .68 {
		n.ReflexiveIP = site.reflexiveIP
	}
	if r.Float64() < .025 {
		n.RelayIP = "198.51.100.10"
		n.TraceRoute = []callfacts.Hop{
			{Count: observed(int64(1)), IP: "192.0.2.254", RTT: "PT0.001S"},
			{Count: observed(int64(2)), IP: n.RelayIP, RTT: "PT0.018S"},
		}
	}
	if n.ConnectionType == "wifi" {
		n.WiFiBand = "frequency50GHz"
		n.WiFiRadio = "unknown"
		n.WiFiChannel = observed(int64(36 + 4*r.IntN(4)))
		n.WiFiSignal = observed(int64(-46 - r.IntN(30)))
		n.WiFiBattery = observed(int64(35 + r.IntN(66)))
	}
	return n
}

func subnetHost(p netip.Prefix, offset int) netip.Addr {
	base := p.Addr()
	host := base
	for range offset {
		next := host.Next()
		if !p.Contains(next) {
			break
		}
		host = next
	}
	if p.Addr().Is4() && p.Bits() < 31 && !p.Contains(host.Next()) {
		// The final address of an IPv4 LAN is a broadcast address.
		return host.Prev()
	}
	return host
}

func (s *scheduler) device(m member) callfacts.Device {
	if m.id.Kind != "user" || s.rng.Float64() > .25 {
		return callfacts.Device{}
	}
	return callfacts.Device{CaptureName: "Headset microphone", RenderName: "Headset audio",
		CPUInsufficient: observed(0.0), Glitch: observed(0.0), LowSpeech: observed(0.0)}
}

// Assume audio carries packets for 60% of each segment (silence or muted
// time), including when packet evidence first arrives with a revision.
const audioActiveShare = .60

func (s *scheduler) measure(media string, sender member, n callfacts.Network, platform string, severity float64, duration time.Duration) callfacts.Measurements {
	r := s.rng
	m := callfacts.Measurements{}
	if media != "audio" && media != "video" && media != "sharing" {
		return m
	}
	// Transport, access, platform and site shape the shared stream observation.
	penalty := .9 + float64(max(sender.site, 0)%7)*.05
	switch n.ConnectionType {
	case "wifi":
		penalty *= 1.4
	case "mobile", "tunnel":
		penalty *= 2
	}
	if n.Transport == "tcp" {
		penalty *= 2.2
	}
	if platform == "web" {
		penalty *= 1.15
	}
	if media == "sharing" {
		// Scale the headroom above the CQD minimum so healthy streams remain
		// above it, then subtract the incident loss.
		baseFPS := 2 + r.Float64()*5
		fps := vbssFrameRate + (baseFPS-vbssFrameRate)/penalty - 6*severity
		m.VideoCodec = "h264s"
		m.VideoFrameRate = observed(max(.1, fps))
		return m
	}
	// Live medians around 16 ms RTT/1 ms jitter for audio and 31 ms RTT for video.
	if media == "video" {
		penalty *= 1.8
	}
	rtt := 16 * math.Exp(.65*r.NormFloat64()) * penalty
	// Model a small tail of long audio paths. The split and extra delay
	// are assumptions fitted to a 355 ms p99, not measured route data.
	if media == "audio" && s.mediaUnit() < .02 {
		rtt += 250 + 160*s.mediaUnit()
	}
	rtt += 190 * severity
	jitter := math.Exp(.50*r.NormFloat64())*penalty + 36*severity
	loss := .15 * severity
	if r.Float64() < .09 {
		loss += r.Float64() * .008
	}
	if r.Float64() < .0018 {
		jitter += 30 + 10*r.Float64()
	}
	activeSeconds := duration.Seconds()
	if media == "audio" {
		activeSeconds *= audioActiveShare
	}
	packets := int64(activeSeconds * (12 + 27*r.Float64()))
	if media == "video" {
		packets *= 3
	}
	if r.Float64() >= .018 {
		m.PacketUtilization = observed(packets)
	}
	m.AverageRTTMs, m.MaxRTTMs = observed(rtt), observed(rtt*(1.08+.50*r.Float64()))
	m.AverageJitterMs, m.MaxJitterMs = observed(jitter), observed(jitter*(1.10+.75*r.Float64()))
	m.AverageLoss, m.MaxLoss = observed(loss), observed(min(1, loss*(2+r.Float64())))
	if media == "video" {
		m.VideoCodec = "h264"
		fps := max(0, 15+1.2*r.NormFloat64()-11*severity)
		m.VideoFrameRate, m.ReceivedFrameRate = observed(fps), observed(.94*fps)
		m.PostFECLoss, m.VideoPacketLoss = observed(loss*.4), observed(loss)
		m.LowFrameRateRatio = observed(max(0, (8-fps)/8))
		return m
	}
	m.AudioCodec = "satin"
	// Assume phone and service legs favour PCMU and browsers use Opus.
	// Other clients can negotiate either as well as SATIN. Only the
	// aggregate codec mix is observed, not this endpoint split.
	switch {
	case sender.id.Kind == "pstn" || sender.id.Kind == "app":
		m.AudioCodec = "pcmu"
	case platform == "web":
		m.AudioCodec = "opus"
	default:
		switch u := s.mediaUnit(); {
		case u < .18:
			m.AudioCodec = "opus"
		case u < .28:
			m.AudioCodec = "pcmu"
		}
	}
	m.AverageAudioJitterMs, m.MaxAudioJitterMs = observed(jitter*.9), observed(jitter*1.6)
	m.AverageConcealed = observed(min(1, loss+.002*r.Float64()))
	m.MaxConcealed = observed(min(1, *m.AverageConcealed*3))
	m.AverageBandwidthBPS = observed(int64(350_000 + r.IntN(2_000_000)))
	m.AudioFECUsed = observed(loss > .005)
	return m
}

func observed[T any](v T) *T { return &v }
