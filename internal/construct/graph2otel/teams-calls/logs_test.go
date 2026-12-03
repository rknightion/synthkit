// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestProjectLogsMatchRawGraphAndReissueRoster(t *testing.T) {
	start := time.Date(2026, 2, 2, 9, 0, 1, 200, time.FixedZone("test-offset", 3600))
	end, segmentStart := start.Add(time.Minute), start.Add(time.Second)
	alice := Identity{ID: "user-a", UPN: "a@example.test", DisplayName: strings.Repeat("é", 260), Kind: "user"}
	bob := Identity{ID: "user-b", UPN: "b@example.test", Kind: "user"}
	caller := Endpoint{Identity: Identity{ID: alice.ID}, Agent: callfacts.Agent{Platform: "macOS", Version: "25100.1"}}
	callee := Endpoint{Identity: bob}
	var hops []callfacts.Hop
	for i := range 33 {
		hops = append(hops, callfacts.Hop{Count: ptr(int64(i + 1)), IP: "192.0.2.20", RTT: "PT0.001S"})
	}
	media := Media{Label: "main-audio", CallerNetwork: Network{Subnet: "10.20.0.0/24", IP: "10.20.0.33", ConnectionType: "wifi", Transport: "tcp", TraceRoute: hops},
		CallerDevice: callfacts.Device{CPUInsufficient: ptr(0.0), Glitch: ptr(.1)}, Streams: []Stream{
			{ID: "stream-a", Direction: "callerToCallee", Measurements: Measurements{PacketUtilization: ptr(int64(900)), AverageLoss: ptr(0.0), AverageJitterMs: ptr(32.0), AudioFECUsed: ptr(false)}},
			{ID: "stream-b", Direction: "calleeToCaller", Measurements: Measurements{PacketUtilization: ptr(int64(900)), AverageJitterMs: ptr(2.0)}},
		}}
	call := &Call{ID: "call-a", Type: "groupCall", Start: start, End: end, Modalities: []string{"audio", "videoBasedScreenSharing"}, Organizer: alice,
		Roster: []callfacts.Participant{{ID: "roster-a", Identity: alice}, {ID: "roster-b", Identity: bob}, {ID: "roster-b", Identity: bob}},
		Sessions: []Session{{ID: "session-a", Caller: caller, Callee: callee, Segments: []Segment{{ID: "segment-a", Start: segmentStart, End: end, Media: []Media{media}},
			{ID: "undated", Media: []Media{{Label: "data", Streams: []Stream{{ID: "no-clock"}}}}},
		}}}}
	a := Assessor{Domain: "example.test", Sites: []Site{{Name: "Campus", Country: "US", Longitude: 1,
		Subnets: []netip.Prefix{netip.MustParsePrefix("10.20.0.0/24")}}}}
	v := callfacts.Version{Call: call, Number: 1, Record: a.Assess(call), AvailableAt: end.Add(20 * time.Minute)}
	var names []string
	var logs []otlp.LogRecord
	for name, record := range ProjectLogs("tenant-fixture", v) {
		names, logs = append(names, name), append(logs, record)
	}
	if !reflect.DeepEqual(names, []string{"teams.call", "teams.call_stream", "teams.call_stream", "teams.call_participant", "teams.call_participant"}) {
		t.Fatalf("event order and multiplicity: %v", names)
	}
	for i, record := range logs {
		if record.Severity != otlp.SeverityInfo || record.SeverityText != "INFO" || record.Attrs["version"] != int64(1) || record.Attrs["call_id"] != "call-a" {
			t.Errorf("record %d missing envelope facts: %+v", i, record)
		}
	}
	if logs[0].Body != "Teams call" || logs[1].Body != "Teams call media stream" || !logs[0].Time.Equal(start) || !logs[1].Time.Equal(segmentStart) || !logs[3].Time.Equal(start) {
		t.Error("body or source event times disagree with pinned exporter")
	}
	attrs := logs[0].Attrs
	for key, want := range map[string]any{
		"call_type": "groupCall", "modalities": `["audio","videoBasedScreenSharing"]`, "start_time": "2026-02-02T08:00:01.0000002Z",
		"duration_seconds": 60.0, "participant_count": 2, "participant_users": 2, "call_health": "poor", "poor_stream_count": 1,
		"worst_packet_loss_rate": 0.0, "worst_jitter_ms": 32.0, "dominant_transport": "tcp", "text_fields_truncated": 1,
	} {
		if attrs[key] != want {
			t.Errorf("call %s = %v (%T), want %v (%T)", key, attrs[key], attrs[key], want, want)
		}
	}
	name, _ := attrs["organizer_display_name"].(string)
	if len(name) != 512 || !utf8.ValidString(name) || attrs["worst_rtt_ms"] != nil {
		t.Errorf("UTF-8 text cap or missing RTT not preserved")
	}
	s := logs[1].Attrs
	for key, want := range map[string]any{
		"session_id": "session-a", "segment_id": "segment-a", "media": "audio", "media_label": "main-audio",
		"direction": "callerToCallee", "caller_platform": "macOS", "caller_site": "Campus", "caller_site_match": "subnet", "caller_site_latitude": 0.0,
		"caller_is_internal": true, "caller_identity_scope": "internal", "caller_ip_class": "private", "caller_relay_address_present": false,
		"callee_site": "unmapped", "caller_transport_evidence": "expected_udp", "caller_wifi_with_issue": true,
		"caller_cpu_insufficient": false, "caller_device_glitch": true, "caller_device": `{"cpuInsufficentEventRatio":0,"deviceGlitchEventRatio":0.1}`,
		"caller_trace_route_hops_omitted": 3, "average_packet_loss_rate": 0.0, "audio_fec_used": "false", "stream_health": "poor",
		"stream_health_cause": "jitter", "stream_health_metric": "average_jitter_ms", "stream_health_value": 32.0, "stream_health_threshold": 30.0,
		"caller_impact": "impacting", "callee_impact": "impacted",
	} {
		if s[key] != want {
			t.Errorf("stream %s = %v (%T), want %v (%T)", key, s[key], s[key], want, want)
		}
	}
	for _, missing := range []string{"video_frame_rate", "average_rtt_ms", "callee_wifi_with_issue", "callee_site_country", "caller_low_speech_signal"} {
		if _, ok := s[missing]; ok {
			t.Errorf("absent field %q was emitted", missing)
		}
	}
	if logs[2].Attrs["stream_health_cause"] != nil || logs[2].Attrs["stream_health"] != "good" || logs[2].Attrs["direction"] != "calleeToCaller" {
		t.Errorf("good reverse stream: %+v", logs[2].Attrs)
	}
	if logs[3].Body == logs[4].Body || logs[3].Attrs["participant_id"] != "roster-a" || logs[3].Attrs["id"] != "user-a" {
		t.Error("roster log conflated source row and participant identity or body")
	}
	v.Number++
	var later []otlp.LogRecord
	for _, record := range ProjectLogs("tenant-fixture", v) {
		later = append(later, record)
	}
	if len(later) != len(logs) || later[3].Body == logs[3].Body || !later[3].Time.Equal(logs[3].Time) || later[3].Attrs["version"] != int64(2) {
		t.Error("version did not reissue all source rows at the original event time")
	}
}
