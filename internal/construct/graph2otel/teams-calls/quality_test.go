// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"reflect"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
)

type (
	Identity     = callfacts.Identity
	Endpoint     = callfacts.Endpoint
	Segment      = callfacts.Segment
	Media        = callfacts.Media
	Stream       = callfacts.Stream
	Session      = callfacts.Session
	Call         = callfacts.Call
	Measurements = callfacts.Measurements
	Rollup       = callfacts.Rollup
	Verdict      = callfacts.Verdict
	Evidence     = callfacts.Evidence
)

func ptr[T any](v T) *T { return &v }

func TestCallRollupAndDatedStreams(t *testing.T) {
	start := time.Date(2026, 2, 1, 8, 0, 0, 0, time.UTC)
	caller := Endpoint{Identity: Identity{ID: "caller-test", Kind: "user"}}
	callee := Endpoint{Identity: Identity{ID: "callee-test", Kind: "user"}}
	segment := Segment{ID: "g1", Start: start, End: start.Add(time.Minute), Media: []Media{
		{Label: "main-audio", CallerNetwork: Network{Transport: "UDP", ReflexiveIP: "192.0.2.10"}, CalleeNetwork: Network{Transport: "udp", ReflexiveIP: "::ffff:192.0.2.10"}, Streams: []Stream{
			{ID: "a1", Direction: "callerToCallee", Measurements: Measurements{PacketUtilization: ptr(int64(501)), AverageJitterMs: ptr(35.0), AverageAudioJitterMs: ptr(80.0), MaxRTTMs: ptr(100.0)}},
			{ID: "a2", Direction: "calleeToCaller", Measurements: Measurements{PacketUtilization: ptr(int64(501)), AverageLoss: ptr(0.0), AverageRTTMs: ptr(200.0)}},
		}},
		{Label: "main-video", CallerNetwork: Network{Transport: "tcp"}, CalleeNetwork: Network{Transport: "TCP"}, Streams: []Stream{
			{ID: "v1", Measurements: Measurements{PacketUtilization: ptr(int64(501)), VideoFrameRate: ptr(1.0), VideoPacketLoss: ptr(.8)}}, {ID: "v2"},
		}},
	}}
	undated := Segment{ID: "undated", Media: []Media{{Label: "data", Streams: []Stream{
		{ID: "d1", Measurements: Measurements{MaxJitterMs: ptr(70.0)}},
	}}}}
	call := &Call{Sessions: []Session{{ID: "s1", Caller: caller, Callee: callee, Segments: []Segment{segment, undated}}}}
	got := (Assessor{}).Assess(call)
	want := Rollup{Health: "poor", DominantTransport: "mixed", PoorStreams: 2,
		WorstRTTMs: ptr(200.0), WorstJitterMs: ptr(80.0), WorstLoss: ptr(.8), SharedReflexiveIP: true}
	if !reflect.DeepEqual(got.Rollup, want) {
		t.Fatalf("roll-up got %+v, want %+v", got.Rollup, want)
	}
	var ids []string
	for s := range got.DatedStreams() {
		ids = append(ids, s.ID)
		if s.Start != start || s.End != start.Add(time.Minute) {
			t.Errorf("stream %s did not inherit segment time: %v - %v", s.ID, s.Start, s.End)
		}
	}
	if !reflect.DeepEqual(ids, []string{"a1", "a2", "v1", "v2"}) {
		t.Fatalf("dated streams = %v", ids)
	}
	if sender, ok := got.Streams[1].Sender(); !ok || sender.Identity.ID != callee.Identity.ID {
		t.Errorf("reverse direction sender = %+v, %t", sender, ok)
	}
	if _, ok := got.Streams[2].Sender(); ok {
		t.Error("unknown direction borrowed a sender")
	}
	if empty := (Assessor{}).Assess(&Call{}).Rollup; empty != (Rollup{Health: "unclassified"}) {
		t.Errorf("absent measurements and transport = %+v", empty)
	}
	session := call.Sessions[0]
	call.Sessions = []Session{{Segments: []Segment{{Media: []Media{{Label: "audio", Streams: []Stream{session.Segments[0].Media[0].Streams[1]}}}}}}}
	if onlyGood := (Assessor{}).Assess(call).Rollup; onlyGood.Health != "good" || onlyGood.WorstLoss == nil || *onlyGood.WorstLoss != 0 || onlyGood.SharedReflexiveIP {
		t.Errorf("one good stream with measured zero loss = %+v", onlyGood)
	}
}

func TestClassifyStreamGraphBoundaries(t *testing.T) {
	// CQD defaults and first-observation precedence from pinned graph2otel
	// internal/collectors/teams/callrecords/quality.go and internal/teams/quality/thresholds.go.
	pk := ptr(int64(501))
	good := Verdict{Health: "good"}
	no := Verdict{Health: "unclassified", Cause: "no_metrics"}
	evidence := func(health, cause, metric string, value, threshold float64) Verdict {
		return Verdict{Health: health, Cause: cause, Evidence: &Evidence{Metric: metric, Value: value, Threshold: threshold}}
	}
	poor := func(cause, metric string, value, threshold float64) Verdict {
		return evidence("poor", cause, metric, value, threshold)
	}
	for _, c := range []struct {
		name, label string
		m           Measurements
		want        Verdict
	}{
		{"audio missing packets", "audio", Measurements{AverageRTTMs: ptr(501.0)}, no},
		{"video packet equality", "video", Measurements{PacketUtilization: ptr(int64(500)), VideoFrameRate: ptr(1.0)}, evidence("unclassified", "low_packet_utilisation", "packet_utilization", 500, 500)},
		{"audio packet zero", "audio", Measurements{PacketUtilization: ptr(int64(0))}, evidence("unclassified", "low_packet_utilisation", "packet_utilization", 0, 500)},
		{"audio precedence", "MAIN-AUDIO", Measurements{PacketUtilization: pk, AverageRTTMs: ptr(501.0), AverageLoss: ptr(.2), AverageJitterMs: ptr(31.0)}, poor("rtt", "average_rtt_ms", 501, 500)},
		{"audio loss precedence", "audio", Measurements{PacketUtilization: pk, AverageRTTMs: ptr(500.0), AverageLoss: ptr(.101), AverageJitterMs: ptr(31.0)}, poor("packet_loss", "average_packet_loss_rate", .101, .1)},
		{"audio jitter", "audio", Measurements{PacketUtilization: pk, AverageLoss: ptr(.1), AverageJitterMs: ptr(30.1)}, poor("jitter", "average_jitter_ms", 30.1, 30)},
		{"audio equality", "main-audio", Measurements{PacketUtilization: pk, AverageRTTMs: ptr(500.0), AverageLoss: ptr(.1), AverageJitterMs: ptr(30.0)}, good},
		{"audio no observations", "audio", Measurements{PacketUtilization: pk}, no},
		{"video first measured zero wins", "video", Measurements{PacketUtilization: pk, VideoFrameLossPercent: ptr(0.0), VideoFrameRate: ptr(1.0)}, good},
		{"video loss equality", "video", Measurements{PacketUtilization: pk, VideoFrameLossPercent: ptr(50.0), VideoFrameRate: ptr(1.0)}, good},
		{"video frame loss", "main-video", Measurements{PacketUtilization: pk, VideoFrameLossPercent: ptr(50.1), VideoFrameRate: ptr(30.0)}, poor("frame_loss", "video_frame_loss_percent", 50.1, 50)},
		{"video frame rate equality", "video", Measurements{PacketUtilization: pk, VideoFrameRate: ptr(7.0), PostFECLoss: ptr(.8)}, good},
		{"video frame rate", "video", Measurements{PacketUtilization: pk, VideoFrameRate: ptr(6.9)}, poor("frame_rate", "video_frame_rate", 6.9, 7)},
		{"video FEC", "video", Measurements{PacketUtilization: pk, PostFECLoss: ptr(.151)}, poor("post_fec_loss", "post_fec_packet_loss_rate", .151, .15)},
		{"video FEC equality", "video", Measurements{PacketUtilization: pk, PostFECLoss: ptr(.15)}, good},
		{"video no observations", "video", Measurements{PacketUtilization: pk}, no},
		{"VBSS ignores packet minimum", "main-vbss", Measurements{VideoCodec: "H264S", VideoFrameRate: ptr(.9)}, poor("frame_rate", "video_frame_rate", .9, 1)},
		{"VBSS equality", "videoBasedScreenSharing", Measurements{VideoCodec: "h264s", VideoFrameRate: ptr(1.0)}, good},
		{"VBSS no fps", "vbss", Measurements{VideoCodec: "h264s", ReceivedFrameRate: ptr(2.0)}, no},
		{"RDP never uses VBSS", "main-appsharing", Measurements{VideoCodec: "h264s", VideoFrameRate: ptr(1.0)}, Verdict{Health: "unclassified", Cause: "unsupported_sharing_stats"}},
		{"VBSS unsupported codec", "main-vbss", Measurements{VideoCodec: "h264", VideoFrameRate: ptr(1.0)}, Verdict{Health: "unclassified", Cause: "unsupported_sharing_stats"}},
		{"unknown label", "applicationsharing-video", Measurements{PacketUtilization: pk}, Verdict{Health: "unclassified", Cause: "unsupported_media"}},
		{"known data", "data", Measurements{PacketUtilization: pk}, Verdict{Health: "unclassified", Cause: "unsupported_media"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := ClassifyStream(c.label, c.m)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %s/%s %v, want %s/%s %v", got.Health, got.Cause, got.Evidence, c.want.Health, c.want.Cause, c.want.Evidence)
			}
		})
	}
}
