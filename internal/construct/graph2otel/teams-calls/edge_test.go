// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/failuremode"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/shape"
)

func TestReadyEdgeSharesFreshCallsWithoutMovingOrdinarySource(t *testing.T) {
	world, inventory := workloadFixture(t, "ready-edge-source", true)
	profile := &WorkloadProfile{EmployeeStartsPerSeatBusyHour: .40, OfferedInboundPerBusyHour: 48, ServiceInboundShare: .90}
	const area common.Area = "teams_calls_voice"
	prepare, err := NewPreparationForWorldWithEdge(world, inventory, profile, area, EdgeDemand{Records: true, PSTN: true, VoiceApps: true})
	if err != nil {
		t.Fatal(err)
	}
	bridge := common.NewPrepared(prepare)
	var batch *callfacts.Batch
	inspect := bridge.Project(func(_ context.Context, _ *common.Tick, b *callfacts.Batch) error { batch = b; return nil })
	family, projector := NewProjection()
	project := bridge.Project(projector)
	ordinary := NewPreparation(inventory, profile)
	grid := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	keys := map[string]bool{}
	newID := func(id string) {
		t.Helper()
		if id == "" || common.CanonicalTenantID(id) != id || keys[id] {
			t.Fatalf("source key missing, invalid or reused: %q", id)
		}
		keys[id] = true
	}
	announced := map[string]bool{}
	var ordinaryRevisions int
	tickAt := func(now time.Time, edge common.Area, mode common.AreaMode, wantEdge bool) {
		t.Helper()
		receiver := &captureLogs{t: t}
		tick := &common.Tick{World: world, Now: now, AreaMode: mode, Emitter: receiver, FreshArea: func(a common.Area) bool { return a == edge },
			Collectors: family.Collectors, Polls: &common.PollBatch{}}
		if err := bridge.Prepare(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if err := inspect(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if err := project(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		controlTick := &common.Tick{World: world, Now: now, Collectors: family.Collectors, Polls: &common.PollBatch{}}
		control, err := ordinary(t.Context(), controlTick)
		if err != nil {
			t.Fatal(err)
		}
		if batch.Source != control.Source || !reflect.DeepEqual(ordinaryCallFingerprint(batch), ordinaryCallFingerprint(control)) ||
			!reflect.DeepEqual(tick.Polls.Completed(), controlTick.Polls.Completed()) {
			t.Fatalf("edge changed the ordinary source, version release or completed poll at %v", now)
		}
		ordinaryIDs := map[string]bool{}
		for _, call := range batch.Calls {
			newID(call.ID)
			announced[call.ID] = true
		}
		for _, version := range batch.Versions {
			if version.Number > 1 {
				ordinaryRevisions++
			}
			if !announced[version.Call.ID] {
				t.Fatal("ordinary version did not come from the ordinary source")
			}
			ordinaryIDs[version.Call.ID] = true
		}
		logs := map[string]int{}
		for _, log := range receiver.records {
			if id, _ := log.Attrs["call_id"].(string); !ordinaryIDs[id] && log.EventName == "teams.call" {
				logs[id]++
			}
		}
		if !wantEdge {
			if batch.Edge != nil || len(logs) != 0 {
				t.Fatalf("unselected or non-increasing tick %v produced edge evidence", now)
			}
			return
		}
		if polls := tick.Polls.Completed(); len(polls) != 0 {
			t.Fatalf("off-grid edge claimed a source poll: %+v", polls)
		}
		if batch.Edge == nil || len(batch.Edge.Calls) != 2 || len(batch.Edge.Versions) != 2 || len(logs) != 2 {
			t.Fatalf("expected one connected AA-to-queue DR and one PSTN call to be shared, with two matching call logs; got %+v, %v", batch.Edge, logs)
		}
		ingress, subscriber := inventory.ServiceNumbers()[0], inventory.Subscribers()[0]
		dr, usage := batch.Edge.Calls[0], batch.Edge.Calls[1]
		p := dr.Phone
		if p == nil || p.VoiceApp == nil || usage.Phone == nil || p.Route != callfacts.DirectRouting || p.To != ingress.Number.E164 || p.ResourceAccount.ID != ingress.Account.ID ||
			p.TrunkID != world.Trunks[0].ID || p.VoiceApp.Attendant.ID != ingress.Routes[0].Attendant.ID || p.VoiceApp.Queue.ID != ingress.Routes[0].Queue.ID ||
			p.VoiceApp.Start != dr.Start || p.VoiceApp.End != dr.End || usage.Phone.Route != callfacts.OperatorConnect || usage.Phone.Subscriber.ID != subscriber.User.ID {
			t.Fatal("edge did not retain the configured assignments, voice route, or matching leg times")
		}
		for _, id := range []string{p.RoutingCorrelationID, p.VoiceApp.ConferenceID, p.VoiceApp.DialogID, p.ReportID, usage.Phone.ReportID} {
			newID(id)
		}
		// Fixed seed and dispatches: the first usage draw hits the tighter
		// source budget (238s, previously 300s); the shorter draws are unchanged.
		wantSeconds := [2]int{86, 238}
		if now.Sub(grid) == 3*time.Minute {
			wantSeconds = [2]int{66, 192}
		}
		for i, call := range batch.Edge.Calls {
			newID(call.ID)
			wantStart := now.Add(-4*time.Minute + time.Duration(i)*time.Second)
			wantEnd := wantStart.Add(time.Duration(wantSeconds[i]) * time.Second)
			version := batch.Edge.Versions[i]
			if !call.Start.Equal(wantStart) || !call.End.Equal(wantEnd) || !version.AvailableAt.Equal(now) {
				t.Errorf("edge call clocks = %v to %v, ready %v; want %v to %v, ready %v",
					call.Start, call.End, version.AvailableAt, wantStart, wantEnd, now)
			}
			if version.Call != call || version.Number != 1 || logs[call.ID] != 1 ||
				call.Start.Before(now.Add(-5*time.Minute)) || !call.End.After(call.Start) || !call.End.Before(now) {
				t.Errorf("edge did not publish a joined v1 for a completed recent interval: %v to %v", call.Start, call.End)
			}
			for _, participant := range call.Roster {
				newID(participant.ID)
			}
			segments := map[string]callfacts.Segment{}
			for _, session := range call.Sessions {
				newID(session.ID)
				next := call.Start
				for _, segment := range session.Segments {
					newID(segment.ID)
					if !segment.Start.Equal(next) || !segment.End.After(segment.Start) || segment.End.After(call.End) {
						t.Fatalf("segment interval %v to %v does not follow its call interval %v to %v", segment.Start, segment.End, call.Start, call.End)
					}
					next = segment.End
					for _, m := range segment.Media {
						for _, stream := range m.Streams {
							newID(stream.ID)
							segments[stream.ID] = segment
						}
					}
				}
				if !next.Equal(call.End) {
					t.Fatal("session did not complete with the call")
				}
			}
			streamCount := 0
			for stream := range version.Record.DatedStreams() {
				segment := segments[stream.ID]
				if !stream.Start.Equal(segment.Start) || !stream.End.Equal(segment.End) {
					t.Fatal("assessed stream lost its source segment interval")
				}
				streamCount++
			}
			if streamCount == 0 || streamCount != len(segments) {
				t.Fatal("version did not assess the generated media")
			}
			var rosterLogs, streamLogs int
			for _, log := range receiver.records {
				if log.Attrs["call_id"] != call.ID {
					continue
				}
				wantTime := call.Start
				switch log.EventName {
				case "teams.call":
					if log.Attrs["duration_seconds"] != call.End.Sub(call.Start).Seconds() {
						t.Fatal("call log lost the source duration")
					}
				case "teams.call_participant":
					rosterLogs++
				case "teams.call_stream":
					streamLogs++
					id, _ := log.Attrs["stream_id"].(string)
					wantTime = segments[id].Start
				}
				if !log.Time.Equal(wantTime) {
					t.Fatalf("edge %s log time = %v, want source time %v", log.EventName, log.Time, wantTime)
				}
			}
			if rosterLogs == 0 || rosterLogs != len(call.Roster) || streamLogs != streamCount {
				t.Fatal("edge logs did not project the source roster and streams")
			}
		}
	}
	tickAt(grid, "", common.AreaMuted, false)
	tickAt(grid.Add(time.Minute), area, common.AreaResumed, true)
	tickAt(grid.Add(time.Minute), area, common.AreaResumed, false)
	tickAt(grid.Add(30*time.Second), area, common.AreaResumed, false)
	tickAt(grid.Add(2*time.Minute), "sibling", common.AreaNormal, false)
	tickAt(grid.Add(2*time.Minute), area, common.AreaResumed, false)
	tickAt(grid.Add(3*time.Minute), area, common.AreaResumed, true)
	for now := grid.Add(5 * time.Minute); now.Before(grid.Add(2 * time.Hour)); now = now.Add(5 * time.Minute) {
		tickAt(now, "", common.AreaNormal, false)
	}
	if ordinaryRevisions == 0 {
		t.Fatal("ordinary parity never exercised a revision")
	}
}

func TestReadyEdgeFailedServiceOnlyReportsAttempt(t *testing.T) {
	world, inventory := workloadFixture(t, "ready-edge-failed-setup", true)
	profile := &WorkloadProfile{OfferedInboundPerBusyHour: 48, ServiceInboundShare: 1}
	const area common.Area = "teams_calls_voice"
	prepare, err := NewPreparationForWorldWithEdge(world, inventory, profile, area, EdgeDemand{Records: true, PSTN: true, VoiceApps: true})
	if err != nil {
		t.Fatal(err)
	}
	// Only the generated start, not the old release-aligned start or the
	// dispatch itself, lies inside the chosen trunk's failure window.
	eng := shape.New("UTC", []string{failuremode.ModeTrunkSIPFailure + "@2026-12-08T09:57/1m@" + failuremode.TrunkScope(world.Trunks[0].FQDN)})
	now := time.Date(2026, 12, 8, 10, 1, 23, 450000000, time.UTC)
	tick := &common.Tick{World: world, Now: now, Shape: eng, FreshArea: func(a common.Area) bool { return a == area }}
	batch, err := prepare(t.Context(), tick)
	if err != nil {
		t.Fatal(err)
	}
	if batch.Edge == nil || len(batch.Edge.Calls) != 1 || len(batch.Edge.Versions) != 0 {
		t.Fatal("failed app ingress must yield just one attempt, no retries or versions")
	}
	c := batch.Edge.Calls[0]
	p := c.Phone
	if p == nil || p.TrunkID != world.Trunks[0].ID || p.RoutingResult == nil || p.RoutingResult.SIPCode != 503 ||
		p.RoutingResult.Successful || p.VoiceApp != nil || len(c.Roster)+len(c.Sessions) != 0 ||
		!c.Start.Equal(now.Add(-4*time.Minute)) || !c.End.Before(now) || c.End.Sub(c.Start) < 2*time.Second || c.End.Sub(c.Start) > 8*time.Second {
		t.Fatalf("incident at source time did not yield only the assigned short failed setup: %+v, %+v", c, p)
	}
	eng.SetVolumeMultiplier(0)
	tick.Now = now.Add(time.Minute)
	batch, err = prepare(t.Context(), tick)
	if err != nil || batch.Edge != nil {
		t.Fatalf("zero effective volume offered edge evidence: %+v, %v", batch, err)
	}
}

func TestReadyEdgeMediaUsesScopedSourceTime(t *testing.T) {
	world, inventory := workloadFixture(t, "ready-edge-source", true)
	profile := &WorkloadProfile{OfferedInboundPerBusyHour: 48, ServiceInboundShare: 1}
	const area common.Area = "teams_calls_voice"
	now := time.Date(2026, 12, 8, 10, 1, 0, 0, time.UTC)
	streams := func(eng *shape.Engine) []callfacts.StreamObservation {
		t.Helper()
		prepare, err := NewPreparationForWorldWithEdge(world, inventory, profile, area, EdgeDemand{Records: true, VoiceApps: true})
		if err != nil {
			t.Fatal(err)
		}
		batch, err := prepare(t.Context(), &common.Tick{World: world, Now: now, Shape: eng, FreshArea: func(a common.Area) bool { return a == area }})
		if err != nil || batch.Edge == nil || len(batch.Edge.Versions) != 1 {
			t.Fatalf("expected one assessed service call: %+v, %v", batch, err)
		}
		return batch.Edge.Versions[0].Record.Streams
	}
	site := failuremode.SiteScope(world.Sites[0].Name)
	mode := failuremode.ModeSiteNetworkDegraded
	control := streams(shape.New("UTC", []string{mode + "@2026-12-08T10:01/1m@" + site,
		mode + "@2026-12-08T09:57/1m@" + failuremode.SiteScope("other-office")}))
	degraded := streams(shape.New("UTC", []string{mode + "@2026-12-08T09:57/1m@" + site}))
	if len(degraded) != len(control) || len(control) == 0 {
		t.Fatal("network incident changed the generated segment structure")
	}
	var firstAudio bool
	for i, s := range degraded {
		if s.Media != "audio" || !s.Start.Equal(degraded[0].Start) {
			continue
		}
		firstAudio = true
		before, after := control[i].Measurements.AverageRTTMs, s.Measurements.AverageRTTMs
		if before == nil || after == nil || math.Abs(*after-*before-190) > 1e-9 {
			t.Fatal("first audio stream did not use the participant site's incident at its source start")
		}
	}
	if !firstAudio {
		t.Fatal("no audio stream in the first segment")
	}
}

func ordinaryCallFingerprint(b *callfacts.Batch) []string {
	var out []string
	for _, c := range b.Calls {
		route := ""
		if p := c.Phone; p != nil {
			route = fmt.Sprintf("%v %v %v", p.Route, p.Inbound, p.RoutingResult)
		}
		out = append(out, fmt.Sprint(c.Start, c.End, c.Type, c.Modalities, route))
	}
	for _, v := range b.Versions {
		out = append(out, fmt.Sprint(v.Call.Start, v.Number, v.AvailableAt, len(v.Record.Roster)))
		for s := range v.Record.DatedStreams() {
			var rtt float64
			if s.Measurements.AverageRTTMs != nil {
				rtt = *s.Measurements.AverageRTTMs
			}
			out = append(out, fmt.Sprint(s.Start, s.End, s.Media, s.Direction, s.Measurements.AverageRTTMs != nil, rtt))
		}
	}
	return out
}
