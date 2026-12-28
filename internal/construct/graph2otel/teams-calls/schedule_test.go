// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"fmt"
	"net/netip"
	"reflect"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
)

func TestMissedPollsReleaseOneRevisionPerActualCollection(t *testing.T) {
	start := time.Date(2026, 2, 2, 9, 0, 0, 0, time.UTC)
	media := Media{Label: "main-audio", Streams: []Stream{{ID: "stream-one", Direction: "callerToCallee", Measurements: Measurements{AverageRTTMs: ptr(501.25)}}}}
	call := &Call{ID: "call-one", Start: start, End: start.Add(time.Minute),
		Roster:   []callfacts.Participant{{ID: "row-one", Identity: Identity{ID: "user-one", Kind: "user"}}},
		Sessions: []Session{{ID: "session-one", Segments: []Segment{{ID: "segment-one", Start: start.Add(time.Second), End: start.Add(time.Minute), Media: []Media{media}}}}},
	}
	s := newScheduler(population{}, func() string { t.Fatal("revision reminted an ID"); return "" })
	s.queue = releaseQueue{{call: call, at: start.Add(25 * time.Minute), version: 1, count: 4, revise: true}}
	var first callfacts.Version
	seenRosterBody := map[string]bool{}
	for _, tc := range []struct {
		minute, available int
		version           int64
	}{
		{20, 0, 0},
		{42, 25, 1}, // missed every nominal poll from minute 25 through 40
		{42, 0, 0},  // same actual tick must not release a second revision
		{44, 0, 0},  // next poll has not happened
		{56, 45, 2}, // missed again
		{59, 0, 0},
		{60, 60, 3},
		{65, 65, 4},
		{70, 0, 0},
	} {
		now := start.Add(time.Duration(tc.minute) * time.Minute)
		batch, _ := s.advance(now, environment{})
		if tc.version == 0 {
			if len(batch.Versions) != 0 {
				t.Fatalf("minute %d: unexpected release", tc.minute)
			}
			continue
		}
		if len(batch.Versions) != 1 {
			t.Fatalf("minute %d: released %d versions of one call at the same collection tick; want 1", tc.minute, len(batch.Versions))
		}
		v := batch.Versions[0]
		if v.Number != tc.version || v.Call != call || !v.AvailableAt.Equal(start.Add(time.Duration(tc.available)*time.Minute)) {
			t.Fatalf("minute %d: wrong version, source call or eligibility: %+v", tc.minute, v)
		}
		wantHealth := "poor"
		if v.Number == 1 {
			wantHealth, first = "unclassified", v
		}
		names := []string{"teams.call", "teams.call_stream", "teams.call_participant"}
		i := 0
		for name, log := range ProjectLogs("tenant-fixture", v) {
			if i >= len(names) || name != names[i] || log.Attrs["call_id"] != "call-one" || log.Attrs["version"] != tc.version || !log.ObservedTime.IsZero() {
				t.Fatalf("unexpected revision row %s at index %d: %+v", name, i, log)
			}
			wantTime := start
			switch name {
			case "teams.call":
				if log.Attrs["call_health"] != wantHealth {
					t.Fatalf("version %d health = %v, want %s", v.Number, log.Attrs["call_health"], wantHealth)
				}
			case "teams.call_stream":
				wantTime = start.Add(time.Second)
				if log.Attrs["session_id"] != "session-one" || log.Attrs["segment_id"] != "segment-one" || log.Attrs["stream_id"] != "stream-one" || log.Attrs["average_rtt_ms"] != 501.25 || log.Attrs["stream_health"] != wantHealth {
					t.Fatalf("version %d changed stream identity or evidence: %+v", v.Number, log.Attrs)
				}
			case "teams.call_participant":
				if log.Attrs["participant_id"] != "row-one" || log.Attrs["id"] != "user-one" || seenRosterBody[log.Body] {
					t.Fatalf("version %d changed roster identity or reused its versioned body: %+v", v.Number, log)
				}
				seenRosterBody[log.Body] = true
			}
			if !log.Time.Equal(wantTime) {
				t.Fatalf("version %d replaced %s event time %v with %v", v.Number, name, wantTime, log.Time)
			}
			i++
		}
		if i != len(names) {
			t.Fatalf("version %d emitted %d rows; want %d", v.Number, i, len(names))
		}
	}
	if first.Record.Streams[0].Measurements.PacketUtilization != nil || first.Record.Rollup.Health != "unclassified" || call.Sessions[0].Segments[0].Media[0].Streams[0].Measurements.PacketUtilization != nil {
		t.Fatal("later revision mutated earlier evidence or the shared source call")
	}
}

func TestSchedulerSharesCallAndVersionCohort(t *testing.T) {
	// Monday morning at one site and late night at the other. Both have
	// equal seat counts; population alone cannot explain the arrival gap.
	start := time.Date(2026, 2, 2, 8, 0, 0, 0, time.UTC)
	p := testPopulation(time.FixedZone("test-night", -12*60*60))
	s := newScheduler(p, testMint())
	seen := map[string]*callfacts.Call{}
	versions := map[string]int64{}
	sites := map[string]int{}
	participants := map[string]bool{}
	var routed, versionFour, dated int
	var lastStart time.Time
	for now := start; !now.After(start.Add(10 * time.Hour)); now = now.Add(time.Minute) {
		batch, _ := s.advance(now, environment{})
		for _, call := range batch.Calls {
			if call.ID == "" || seen[call.ID] != nil || call.Start.After(now) || !call.End.After(call.Start) {
				t.Fatalf("invalid or repeated call %s at %v - %v (now %v)", call.ID, call.Start, call.End, now)
			}
			seen[call.ID] = call
			if call.Start.Before(lastStart) {
				t.Fatalf("source announcement moved backward from %v to %v", lastStart, call.Start)
			}
			lastStart = call.Start
			if now.Sub(start) <= 3*time.Hour {
				sites[call.SiteID]++
			}
			for _, row := range call.Roster {
				if row.ID == "" || row.Identity.ID == row.ID || participants[row.ID] {
					t.Fatalf("roster row %s reused or conflated with identity", row.ID)
				}
				participants[row.ID] = true
			}
			if call.Phone != nil && call.Phone.VoiceApp != nil {
				p, v := call.Phone, call.Phone.VoiceApp
				if !p.Inbound || call.Organizer.Kind != "pstn" || p.To != "+441632960010" || v.Attendant.ID != "attendant-a" ||
					v.Queue.ID != "queue-a" || p.TrunkFQDN != "edge.example.test" || p.ReportID == call.ID ||
					p.RoutingCorrelationID == call.ID || v.ConferenceID == call.ID || v.DialogID == v.ConferenceID ||
					!v.Start.Equal(call.Start) || !v.End.Equal(call.End) {
					t.Fatalf("phone/voice-app legs not tied to the same call: %+v %+v", p, v)
				}
				routed++
			}
		}
		for _, v := range batch.Versions {
			c := v.Call
			if seen[c.ID] != c || v.Number != versions[c.ID]+1 || !v.AvailableAt.Equal(now) || now.Minute()%5 != 0 {
				t.Fatalf("foreign call, out-of-order or off-poll version %+v", v)
			}
			versions[c.ID] = v.Number
			if v.Number == 1 {
				age := now.Sub(c.End)
				if age < 17*time.Minute || age > 40*time.Minute {
					t.Fatalf("first version publication lag = %v", age)
				}
			}
			if v.Number == 4 {
				versionFour++
			}
			if v.Record.Counts.Total != len(c.Roster) || len(v.Record.Streams) == 0 {
				t.Fatalf("partial version %d for call %s", v.Number, c.ID)
			}
			for stream := range v.Record.DatedStreams() {
				if stream.ID == "" || stream.SessionID == "" || stream.SegmentID == "" || stream.Start.Before(c.Start) || stream.End.Before(stream.Start) || stream.End.After(c.End) {
					t.Fatalf("stream %s missing tree keys or outside call interval", stream.ID)
				}
				dated++
			}
		}
		if repeated, _ := s.advance(now, environment{}); len(repeated.Calls)+len(repeated.Versions) != 0 {
			t.Fatal("same tick regenerated calls or replayed versions")
		}
	}
	if sites["site-day"] < 150 || sites["site-night"] < 1 || sites["site-night"] > sites["site-day"]/4 || routed < 50 || versionFour < 1 || dated < 1000 {
		t.Fatalf("insufficient evidence: site cohorts %v, voice legs %d, v4 %d, streams %d", sites, routed, versionFour, dated)
	}
}

func TestSchedulerDegradesMeasurementsOnlyAtIncidentSite(t *testing.T) {
	start := time.Date(2026, 2, 2, 9, 0, 0, 0, time.UTC)
	onset, end := start.Add(20*time.Minute), start.Add(time.Hour)
	p := testPopulation(time.UTC)
	control, incident := newScheduler(p, testMint()), newScheduler(p, testMint())
	fault := environment{degradation: func(site callfacts.Site, event time.Time) float64 {
		if site.Name == "Day" && !event.Before(onset) && event.Before(end) {
			return 1
		}
		return 0
	}}
	var affected, unchanged int
	for now := start; !now.After(start.Add(2 * time.Hour)); now = now.Add(time.Minute) {
		base, _ := control.advance(now, environment{})
		degraded, _ := incident.advance(now, fault)
		if len(base.Calls) != len(degraded.Calls) || len(base.Versions) != len(degraded.Versions) {
			t.Fatalf("incident resampled the call cohort at %v", now)
		}
		for i, v := range degraded.Versions {
			b, c := base.Versions[i], v.Call
			if c.ID != b.Call.ID || c.Start != b.Call.Start || c.End != b.Call.End || v.Number != b.Number || len(v.Record.Streams) != len(b.Record.Streams) {
				t.Fatalf("incident changed identity, timeline or tree for %s", c.ID)
			}
			for j, s := range v.Record.Streams {
				old := b.Record.Streams[j]
				inside := c.SiteID == "site-day" && !s.Start.Before(onset) && s.Start.Before(end)
				if !inside {
					unchanged++
					if !reflect.DeepEqual(s.Measurements, old.Measurements) || !reflect.DeepEqual(s.Verdict, old.Verdict) {
						t.Fatalf("incident escaped its site/time into %s/%s at %v", c.SiteID, s.ID, s.Start)
					}
					continue
				}
				if s.Media == "audio" && old.Verdict.Health == "good" {
					// Long paths can now cross both thresholds. The pinned
					// callrecords/quality.go checks RTT before packet loss.
					wantCause := "packet_loss"
					if *s.Measurements.AverageRTTMs > 500 {
						wantCause = "rtt"
					}
					if s.Verdict.Health != "poor" || *s.Measurements.AverageRTTMs <= *old.Measurements.AverageRTTMs ||
						*s.Measurements.AverageLoss <= .1 || s.Verdict.Cause != wantCause {
						t.Fatalf("affected audio %s has %s/%s without measured deterioration", s.ID, s.Verdict.Health, s.Verdict.Cause)
					}
					affected++
				}
			}
		}
	}
	if affected < 50 || unchanged < 100 {
		t.Fatalf("weak incident contrast: %d affected, %d unaffected", affected, unchanged)
	}
}

func TestVBSSFrameRateReflectsStreamConditions(t *testing.T) {
	start := time.Date(2026, 2, 2, 9, 0, 0, 0, time.UTC)
	const duration = time.Minute
	readStream := func(t *testing.T, connection, transport, platform string, site int, severity float64) (float64, any) {
		t.Helper()
		// Reset the seed for each stream to isolate the effect of its conditions.
		s := newScheduler(population{seed: 42}, testMint())
		network := Network{ConnectionType: connection, Transport: transport}
		const label = "main-vbss"
		measurement := s.measure(mediaKind(label), member{site: site}, network, platform, severity, duration)
		media := Media{Label: label, CallerNetwork: network, Streams: []Stream{
			{Direction: "callerToCallee", Measurements: measurement},
		}}
		segment := Segment{Start: start, End: start.Add(duration), Media: []Media{media}}
		call := &Call{Start: start, End: segment.End, Sessions: []Session{{Segments: []Segment{segment}}}}
		version := callfacts.Version{Call: call, Number: 1, Record: s.assess.Assess(call)}
		for name, log := range ProjectLogs("tenant-fixture", version) {
			if name == "teams.call_stream" {
				fps, ok := log.Attrs["video_frame_rate"].(float64)
				if !ok {
					t.Fatalf("missing numeric VBSS frame rate: %v", log.Attrs["video_frame_rate"])
				}
				return fps, log.Attrs["stream_health"]
			}
		}
		t.Fatal("missing VBSS stream log")
		return 0, nil
	}

	// The pinned Graph2otel CQD classifier uses a 1 fps minimum for H264S VBSS.
	baseline, health := readStream(t, "wired", "udp", "windows", 0, 0)
	if !(baseline > 1) || health != "good" {
		t.Fatalf("healthy wired UDP VBSS frame rate = %v fps, health = %v; want >1 fps and good", baseline, health)
	}
	for _, tc := range []struct {
		name, connection, transport, platform string
		site                                  int
	}{
		{"tcp", "wired", "tcp", "windows", 0},
		{"wifi", "wifi", "udp", "windows", 0},
		{"web", "wired", "udp", "web", 0},
		{"worse_site", "wired", "udp", "windows", 6},
		{"combined", "tunnel", "tcp", "web", 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fps, health := readStream(t, tc.connection, tc.transport, tc.platform, tc.site, 0)
			if !(fps < baseline) {
				t.Errorf("VBSS frame rate did not decrease: got %v fps, wired UDP got %v fps", fps, baseline)
			}
			if !(fps > 1) || health != "good" {
				t.Errorf("healthy VBSS frame rate = %v fps, health = %v; want >1 fps and good", fps, health)
			}
		})
	}
}

func TestTrunkIncidentKeepsFailedAttemptOutOfCallRecords(t *testing.T) {
	start := time.Date(2026, 2, 2, 10, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	p := testPopulation(time.UTC)
	user := p.sites[0].users[0]
	p.sites[0].subscribers = []voicefacts.Subscriber{{
		User:   common.User{ID: user.ID, UPN: user.UPN, SiteID: p.sites[0].ID},
		Number: voicefacts.Number{SiteID: p.sites[0].ID, E164: "+441632960030", Route: callfacts.DirectRouting},
	}}
	p.sites[0].subscriberPerMinute = .2
	s := newScheduler(p, testMint())
	evaluations := map[time.Time]int{}
	fault := environment{trunkDegradation: func(fqdn string, at time.Time) float64 {
		evaluations[at]++
		if fqdn == "edge.example.test" && !at.Before(start) && at.Before(end) {
			return 1
		}
		return 0
	}}
	failed := map[string]bool{}
	var connected, serviceFailed int
	attempts := map[time.Time]int{}
	for now := start; !now.After(end.Add(time.Hour)); now = now.Add(time.Minute) {
		batch, _ := s.advance(now, fault)
		for _, c := range batch.Calls {
			p := c.Phone
			if p == nil || p.Route != callfacts.DirectRouting {
				continue
			}
			attempts[c.Start]++
			if p.RoutingResult == nil {
				t.Fatalf("Direct Routing attempt %s has no source result", c.ID)
			}
			if p.RoutingResult.Successful {
				connected++
				if p.IsServiceNumber != (p.VoiceApp != nil) || p.Inbound && (p.To == "+441632960010") != p.IsServiceNumber {
					t.Fatal("connected call detached from its declared ingress number")
				}
				continue
			}
			failed[c.ID] = true
			if p.VoiceApp != nil || len(c.Sessions) != 0 || !c.End.After(c.Start) {
				t.Fatalf("unconnected attempt %s has media or voice-app legs", c.ID)
			}
			if p.IsServiceNumber && p.RoutingResult.SIPCode == 503 && !c.Start.Before(start) && c.Start.Before(end) {
				serviceFailed++
			}
		}
		for _, v := range batch.Versions {
			if failed[v.Call.ID] {
				t.Fatalf("unconnected attempt %s published a call-record version", v.Call.ID)
			}
		}
	}
	if !reflect.DeepEqual(attempts, evaluations) {
		t.Fatal("the trunk result was not evaluated exactly once per attempt at source start")
	}
	if serviceFailed < 10 || connected < 10 {
		t.Fatalf("lack of routing result contrast: %d incident service failures, %d connected", serviceFailed, connected)
	}
}

func testPopulation(other *time.Location) population {
	p := population{seed: 3476, domain: "example.test", explicitWorkload: true, sites: []sitePopulation{
		{Site: Site{ID: "site-day", Name: "Day", Location: time.UTC, Subnets: []netip.Prefix{netip.MustParsePrefix("10.2.0.0/24")}},
			servicePerMinute: 1, trunks: []trunk{{id: "trunk-a", fqdn: "edge.example.test"}},
			services: []voicefacts.ServiceNumber{{
				Number:  voicefacts.Number{SiteID: "site-day", E164: "+441632960010", Route: callfacts.DirectRouting},
				Account: voicefacts.ResourceAccount{ID: "account-a"},
				Routes:  []callfacts.VoiceAppRoute{{SiteID: "site-day", Number: "+441632960010", Attendant: Identity{ID: "attendant-a", Kind: "app"}, Queue: Identity{ID: "queue-a", Kind: "app"}}},
			}}},
		{Site: Site{ID: "site-night", Name: "Night", Location: other, Subnets: []netip.Prefix{netip.MustParsePrefix("10.2.1.0/24")}}},
	}}
	for j := range p.sites {
		p.sites[j].employeePerMinute = defaultEmployeeStartsPerSeatBusyHour / 60 * 3000
		for i := range 3000 {
			id := fmt.Sprintf("user-%d-%d", j, i)
			p.sites[j].users = append(p.sites[j].users, Identity{ID: id, UPN: id + "@example.test", Kind: "user"})
		}
	}
	return p
}

func testMint() func() string {
	var sequence int
	return func() string {
		sequence++
		return fmt.Sprintf("request-%d", sequence)
	}
}
