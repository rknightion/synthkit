// SPDX-License-Identifier: AGPL-3.0-only

package teamscallmetrics

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type capture struct {
	common.Emitter // Fail if the projection uses a port other than tenant metrics.
	t              *testing.T
	metrics        map[string]otlp.Metric
}

func (c capture) Metric(m otlp.Metric) {
	c.t.Helper()
	if _, duplicate := c.metrics[m.Name]; duplicate {
		c.t.Fatalf("duplicate instrument emission in one tick: %s", m.Name)
	}
	// The typed cases below require each of the eleven Teams instruments. The
	// pinned callrecords testdata/signals.json lists one additional exporter-wide
	// wirecheck instrument, which does not count towards this family's inventory.
	switch m.Name {
	case "teams.call.failures", "teams.call.health_transitions", "teams.call.metrics_skipped",
		"teams.calls", "teams.client_versions", "teams.stream.feedback", "teams.stream.jitter",
		"teams.stream.packet_loss", "teams.stream.rtt", "teams.stream.transport", "teams.streams":
	case "graph2otel.api.unexpected":
		if m.Kind != otlp.MetricSum || m.Unit != "1" || !m.Monotonic {
			c.t.Fatalf("wrong descriptor for shared wirecheck instrument: %+v", m)
		}
	default:
		c.t.Fatalf("instrument outside the pinned call-record inventory: %s", m.Name)
	}
	c.metrics[m.Name] = m
}

type projector = func(context.Context, *common.Tick, *callfacts.Batch) error

func projectAt(t *testing.T, project projector, now time.Time, versions ...callfacts.Version) map[string]otlp.Metric {
	t.Helper()
	out := make(map[string]otlp.Metric)
	if err := project(t.Context(), &common.Tick{Now: now, Emitter: capture{t: t, metrics: out}}, &callfacts.Batch{Versions: versions}); err != nil {
		t.Fatal(err)
	}
	delete(out, "graph2otel.api.unexpected")
	return out
}

func TestDatedSenderSeriesAndMeasurements(t *testing.T) {
	now := time.Date(2026, 1, 6, 12, 0, 0, 0, time.UTC)
	start := now.Add(-30 * time.Minute)
	call := &callfacts.Call{ID: "call-a", Type: "groupCall", Start: start, End: start.Add(time.Minute), Modalities: []string{"audio", "videoBasedScreenSharing"}}
	caller := callfacts.Side{Network: callfacts.Network{Transport: "UDP", ConnectionType: "WiFi"}, Site: callfacts.Site{Name: "North Office"}, Endpoint: callfacts.Endpoint{Agent: callfacts.Agent{Platform: "iOS"}}}
	callee := callfacts.Side{Network: callfacts.Network{Transport: "TCP", ConnectionType: "wired"}, Site: callfacts.Site{Name: "South Office"}, Endpoint: callfacts.Endpoint{Agent: callfacts.Agent{Platform: "macOS"}, Identity: callfacts.Identity{Kind: "pstn"}}}
	good := callfacts.Verdict{Health: "good"}
	poor := callfacts.Verdict{Health: "poor", Cause: "rtt"}
	record := callfacts.Record{
		Rollup: callfacts.Rollup{Health: "poor"}, Counts: callfacts.ParticipantCounts{Total: 2},
		Streams: []callfacts.StreamObservation{
			{Media: "audio", MediaLabel: "main-audio", Caller: caller, Callee: callee, Verdict: good,
				Stream: callfacts.Stream{Direction: "callerToCallee", Start: start, Measurements: callfacts.Measurements{AverageRTTMs: new(20.0), AverageJitterMs: new(0.0), AverageLoss: new(0.0)}}},
			{Media: "audio", MediaLabel: "main-audio", Caller: caller, Callee: callee, Verdict: poor,
				Stream: callfacts.Stream{Direction: "calleeToCaller", Start: start, Measurements: callfacts.Measurements{AverageRTTMs: new(6000.0)}}},
			{Media: "video", MediaLabel: "main-video", Caller: caller, Callee: callee, Verdict: good,
				Stream: callfacts.Stream{Direction: "unknownFutureValue", Start: start, Measurements: callfacts.Measurements{AverageJitterMs: new(-1.0), VideoPacketLoss: new(0.05)}}},
			{Media: "video", MediaLabel: "main-video", Caller: caller, Callee: callee, Verdict: good,
				Stream: callfacts.Stream{Direction: "unknownFutureValue", Start: start, Measurements: callfacts.Measurements{AverageRTTMs: new(math.Inf(1)), AverageJitterMs: new(math.NaN()), AverageLoss: new(1.1), VideoPacketLoss: new(0.15)}}},
			{Media: "audio", MediaLabel: "main-audio", Caller: caller, Callee: callee, Verdict: good,
				Stream: callfacts.Stream{Direction: "callerToCallee", Measurements: callfacts.Measurements{AverageRTTMs: new(1000.0), AverageLoss: new(1.0)}}},
		},
	}
	out := projectAt(t, NewProjector(), now, callfacts.Version{Call: call, Number: 3, Record: record, AvailableAt: now})
	type point struct {
		attrs map[string]any
		count float64
	}
	assertCounter := func(name, unit string, want ...point) {
		t.Helper()
		m := out[name]
		if m.Unit != unit || m.Kind != otlp.MetricSum || !m.Monotonic || m.Temporality != otlp.TemporalityCumulative || len(m.Numbers) != len(want) {
			t.Fatalf("%s descriptor/point count: %+v", name, m)
		}
		for _, p := range want {
			if !slices.ContainsFunc(m.Numbers, func(got otlp.NumberPoint) bool {
				return reflect.DeepEqual(got.Attrs, p.attrs) && got.Value == p.count && got.Time.Equal(now) && !got.Start.IsZero() && !got.Start.After(now)
			}) {
				t.Errorf("%s missing %+v in %+v", name, p, m.Numbers)
			}
		}
	}
	assertCounter("teams.calls", "{call}", point{map[string]any{"type": "group_call", "call_health": "poor", "has_video": "true", "has_sharing": "true", "has_pstn": "true"}, 1})
	assertCounter("teams.streams", "{stream}",
		point{map[string]any{"media": "audio", "direction": "caller_to_callee", "site": "North Office", "connection_type": "wifi", "transport": "udp", "platform": "ios", "stream_health": "good", "stream_health_cause": "none"}, 1},
		point{map[string]any{"media": "audio", "direction": "callee_to_caller", "site": "South Office", "connection_type": "wired", "transport": "tcp", "platform": "macos", "stream_health": "poor", "stream_health_cause": "rtt"}, 1},
		point{map[string]any{"media": "video", "direction": "unknown", "site": "unmapped", "connection_type": "unknown", "transport": "unknown", "platform": "unknown", "stream_health": "good", "stream_health_cause": "none"}, 2})
	assertCounter("teams.stream.transport", "{stream}",
		point{map[string]any{"site": "North Office", "transport": "udp"}, 1}, point{map[string]any{"site": "South Office", "transport": "tcp"}, 1})

	latency := []float64{0.001, 0.003, 0.01, 0.02, 0.03, 0.05, 0.1, 0.2, 0.5, 1, 2, 5}
	loss := []float64{0, 0.001, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1}
	north := map[string]any{"media": "audio", "direction": "caller_to_callee", "site": "North Office", "connection_type": "wifi"}
	south := map[string]any{"media": "audio", "direction": "callee_to_caller", "site": "South Office", "connection_type": "wired"}
	video := map[string]any{"media": "video", "direction": "unknown", "site": "unmapped", "connection_type": "unknown"}
	type sample struct {
		attrs  map[string]any
		value  float64
		bucket int
	}
	assertHistogram := func(name, unit string, bounds []float64, want ...sample) {
		t.Helper()
		m := out[name]
		if m.Unit != unit || m.Kind != otlp.MetricHistogram || m.Temporality != otlp.TemporalityCumulative || len(m.Histograms) != len(want) {
			t.Fatalf("%s descriptor/point count: %+v", name, m)
		}
		for _, s := range want {
			buckets := make([]uint64, len(bounds)+1)
			buckets[s.bucket] = 1
			if !slices.ContainsFunc(m.Histograms, func(p otlp.HistogramPoint) bool {
				return reflect.DeepEqual(p.Attrs, s.attrs) && slices.Equal(p.Bounds, bounds) && slices.Equal(p.BucketCounts, buckets) &&
					p.Count == 1 && p.Sum == s.value && p.HasMinMax && p.Min == s.value && p.Max == s.value && p.Time.Equal(now) && !p.Start.IsZero()
			}) {
				t.Errorf("%s missing %+v in %+v", name, s, m.Histograms)
			}
		}
	}
	assertHistogram("teams.stream.rtt", "s", latency, sample{north, 0.02, 3}, sample{south, 6, 12})
	assertHistogram("teams.stream.jitter", "s", latency, sample{north, 0, 0})
	assertHistogram("teams.stream.packet_loss", "1", loss, sample{north, 0, 0}, sample{video, 0.05, 5})
}

func TestFirstCompleteAndLaterVersions(t *testing.T) {
	now := time.Date(2026, 1, 6, 12, 0, 0, 0, time.UTC)
	start := now.Add(-30 * time.Minute)
	version := func(n int64, start, end time.Time, health string, rtt float64) callfacts.Version {
		return callfacts.Version{
			Call:   &callfacts.Call{ID: "call-a", Type: "peerToPeer", Start: start, End: end, Modalities: []string{"unknownFutureValue"}},
			Number: n,
			Record: callfacts.Record{Rollup: callfacts.Rollup{Health: health}, Streams: []callfacts.StreamObservation{{
				Media: "audio", MediaLabel: "main-audio", Verdict: callfacts.Verdict{Health: health},
				Stream: callfacts.Stream{Direction: "callerToCallee", Start: start, Measurements: callfacts.Measurements{AverageRTTMs: &rtt}},
			}}},
		}
	}
	project := NewProjector()
	end := start.Add(time.Minute)
	out := projectAt(t, project, now, version(1, start, time.Time{}, "poor", 800), version(2, start, now.Add(time.Minute), "poor", 900), version(1, start, end, "poor", 700))
	if len(out) != 0 {
		t.Fatalf("incomplete, future end and stale complete version counted: %+v", out)
	}
	out = projectAt(t, project, now.Add(5*time.Minute), version(3, start, end, "good", 10))
	call := assertOneNumber(t, out, "teams.calls", "{call}", otlp.MetricSum, map[string]any{"type": "peer_to_peer", "call_health": "good", "has_video": "unknown", "has_sharing": "unknown", "has_pstn": "unknown"}, 1)
	out = projectAt(t, project, now.Add(10*time.Minute), version(4, start, end, "poor", 999), version(4, start, end, "good", 10), version(5, start, time.Time{}, "unclassified", 10))
	assertOneNumber(t, out, "teams.call.health_transitions", "{transition}", otlp.MetricSum, map[string]any{"from_health": "good", "to_health": "poor"}, 1)
	out = projectAt(t, project, now.Add(15*time.Minute), version(6, start.Add(time.Second), end, "good", 300), version(6, start, end, "poor", 990))
	assertOneNumber(t, out, "teams.call.metrics_skipped", "{call}", otlp.MetricSum, map[string]any{"reason_bucket": "source_time_changed"}, 1)
	assertOneNumber(t, out, "teams.call.health_transitions", "{transition}", otlp.MetricSum, map[string]any{"from_health": "good", "to_health": "poor"}, 1)
	out = projectAt(t, project, now.Add(20*time.Minute), version(7, start, end, "poor", 950), version(8, start, end, "good", 10))
	if m := out["teams.call.health_transitions"]; len(m.Numbers) != 2 || m.Numbers[1].Attrs["from_health"] != "poor" || m.Numbers[1].Attrs["to_health"] != "good" || m.Numbers[1].Value != 1 {
		t.Fatalf("incomplete later version changed the last known health: %+v", m)
	}
	p := assertOneNumber(t, out, "teams.calls", "{call}", otlp.MetricSum, call.Attrs, 1)
	points := out["teams.stream.rtt"].Histograms
	if !p.Start.Equal(call.Start) || !p.Time.Equal(now.Add(20*time.Minute)) || len(points) != 1 || points[0].Count != 1 || points[0].Sum != 0.01 || !points[0].Start.Equal(call.Start) || len(out["teams.streams"].Numbers) != 1 || out["teams.streams"].Numbers[0].Value != 1 {
		t.Fatalf("later versions recounted first-complete values: %+v", out)
	}
}

func TestFeedbackFailuresAndRollingClients(t *testing.T) {
	now := time.Date(2026, 1, 6, 12, 0, 0, 0, time.UTC)
	end := now.Add(-30 * time.Minute)
	start := end.Add(-time.Minute)
	v := callfacts.Version{Number: 1, Call: &callfacts.Call{ID: "call-a", Start: start, End: end}, Record: callfacts.Record{
		Rollup: callfacts.Rollup{Health: "good"},
		Clients: []callfacts.Agent{
			{Platform: "iOS", ProductFamily: "Teams", Version: "25001.5"},
			{Platform: "iOS", ProductFamily: "Teams", Version: "25099.2"},
			{Platform: "web", ProductFamily: "unknownFutureValue", Version: "0.2"},
			{Platform: "not-a-platform", ProductFamily: "Lync", Version: "1.not-a-version"},
			{Platform: "Android"},
		},
		Failures: []callfacts.Failure{{Stage: "callSetup"}, {Stage: "midCall", Reason: "example reason"}, {Stage: "MIDCALL", Reason: "different reason"}, {}, {Reason: "unknown stage"}},
	}}
	stream := func(session, media, caller, callee string, start time.Time) callfacts.StreamObservation {
		return callfacts.StreamObservation{SessionID: session, Media: media, Stream: callfacts.Stream{Start: start}, Verdict: callfacts.Verdict{Health: "good"},
			Caller: callfacts.Side{Endpoint: callfacts.Endpoint{Feedback: &callfacts.Feedback{Rating: caller}}},
			Callee: callfacts.Side{Endpoint: callfacts.Endpoint{Feedback: &callfacts.Feedback{Rating: callee}}}}
	}
	v.Record.Streams = []callfacts.StreamObservation{
		stream("session-a", "audio", "notRated", "Good", start),
		stream("session-a", "audio", "Excellent", "Poor", start),
		stream("session-a", "video", "notRated", "unmapped-rating", start),
		stream("session-a", "data", "Good", "Good", time.Time{}),
		stream("", "video", "Good", "Good", start),
	}
	pointValues := func(name string, m otlp.Metric, kind otlp.MetricKind, unit string, keys ...string) map[string]float64 {
		t.Helper()
		if m.Kind != kind || m.Unit != unit || m.Monotonic != (kind == otlp.MetricSum) {
			t.Fatalf("%s shape: %+v", name, m)
		}
		values := make(map[string]float64)
		for _, p := range m.Numbers {
			if len(p.Attrs) != len(keys) || (kind == otlp.MetricGauge && !p.Start.IsZero()) {
				t.Fatalf("%s extras in point: %+v", name, p)
			}
			var fields []string
			for _, k := range keys {
				fields = append(fields, p.Attrs[k].(string))
			}
			values[fmt.Sprint(fields)] = p.Value
		}
		if len(values) != len(m.Numbers) {
			t.Fatalf("%s duplicate points: %+v", name, m)
		}
		return values
	}
	project := NewProjector()
	out := projectAt(t, project, now, v)
	gotFeedback := pointValues("feedback", out["teams.stream.feedback"], otlp.MetricSum, "{rating}", "media", "rating")
	if want := (map[string]float64{"[audio good]": 1, "[audio excellent]": 1, "[video unknown]": 1}); !reflect.DeepEqual(gotFeedback, want) {
		t.Errorf("feedback = %v, want %v", gotFeedback, want)
	}
	gotFailures := pointValues("failures", out["teams.call.failures"], otlp.MetricSum, "{call}", "failure_stage", "reason_bucket")
	if want := (map[string]float64{"[callsetup unspecified]": 1, "[midcall other]": 1, "[unknown other]": 1}); !reflect.DeepEqual(gotFailures, want) {
		t.Errorf("failures = %v, want %v", gotFailures, want)
	}
	clients := func(out map[string]otlp.Metric) map[string]float64 {
		return pointValues("clients", out["teams.client_versions"], otlp.MetricGauge, "{call}", "platform", "product_family", "version_bucket")
	}
	want := map[string]float64{"[ios teams 25xxx]": 1, "[web unknown 0]": 1, "[unknown lync other]": 1, "[android unknown unknown]": 1}
	if got := clients(out); !reflect.DeepEqual(got, want) {
		t.Errorf("clients = %v, want %v", got, want)
	}
	v.Number = 2
	v.Record.Clients = []callfacts.Agent{{Platform: "Windows", Version: "1.0"}}
	out = projectAt(t, project, now.Add(5*time.Minute), v)
	if got := clients(out); !reflect.DeepEqual(got, want) {
		t.Errorf("a later version changed clients: %v", got)
	}
	out = projectAt(t, project, end.Add(59*time.Minute))
	if got := clients(out); !reflect.DeepEqual(got, want) {
		t.Errorf("the 59th call-end minute disappeared: %v", got)
	}
	out = projectAt(t, project, end.Add(time.Hour))
	if _, present := out["teams.client_versions"]; present {
		t.Errorf("expired client gauge should be omitted, not retained or zero: %+v", out["teams.client_versions"])
	}
}

func TestCapacityKeepsActiveCallsAndExpiresWithoutRecount(t *testing.T) {
	now := time.Date(2026, 1, 6, 12, 0, 0, 0, time.UTC)
	start := now.Add(-30 * 24 * time.Hour)
	version := func(id string, start, end time.Time, n int64, health string) callfacts.Version {
		return callfacts.Version{Call: &callfacts.Call{ID: id, Start: start, End: end}, Number: n, Record: callfacts.Record{Rollup: callfacts.Rollup{Health: health}}}
	}
	project := NewProjector()
	projectAt(t, project, now, version("admitted", start, start, 1, "good"))
	batch := make([]callfacts.Version, 1000)
	for count := 1; count < 250_000; {
		for i := range batch[:min(len(batch), 250_000-count)] {
			batch[i] = version(fmt.Sprintf("call-%d", count+i), start, time.Time{}, 1, "unclassified")
		}
		n := min(len(batch), 250_000-count)
		projectAt(t, project, now, batch[:n]...)
		count += n
	}
	recent := now.Add(-time.Minute)
	newCall := version("new", recent, recent, 1, "good")
	out := projectAt(t, project, now, newCall, version("admitted", start, start, 2, "poor"))
	assertOneNumber(t, out, "teams.call.metrics_skipped", "{call}", otlp.MetricSum, map[string]any{"reason_bucket": "capacity"}, 1)
	assertOneNumber(t, out, "teams.call.health_transitions", "{transition}", otlp.MetricSum, map[string]any{"from_health": "good", "to_health": "poor"}, 1)
	callAttrs := map[string]any{"type": "unknown", "call_health": "good", "has_video": "unknown", "has_sharing": "unknown", "has_pstn": "unknown"}
	assertOneNumber(t, out, "teams.calls", "{call}", otlp.MetricSum, callAttrs, 1)
	newCall.Number = 2
	out = projectAt(t, project, now.Add(time.Second), newCall)
	assertOneNumber(t, out, "teams.calls", "{call}", otlp.MetricSum, callAttrs, 2)
	out = projectAt(t, project, now, version("admitted", start, start, 3, "good"))
	assertOneNumber(t, out, "teams.calls", "{call}", otlp.MetricSum, callAttrs, 2)
}

func TestSiteAdmissionIsStableAndOnlyCountsValidNames(t *testing.T) {
	now := time.Date(2026, 1, 6, 12, 0, 0, 0, time.UTC)
	start := now.Add(-time.Minute)
	version := func(id string, sites ...string) callfacts.Version {
		r := callfacts.Record{Rollup: callfacts.Rollup{Health: "good"}}
		for _, site := range sites {
			r.Streams = append(r.Streams, callfacts.StreamObservation{Media: "audio", Verdict: callfacts.Verdict{Health: "good"},
				Stream: callfacts.Stream{Start: start, Direction: "callerToCallee"}, Caller: callfacts.Side{Site: callfacts.Site{Name: site}}})
		}
		return callfacts.Version{Call: &callfacts.Call{ID: id, Start: start, End: start}, Number: 1, Record: r}
	}
	project := NewProjector()
	sites := []string{"", "unmapped", "other", "overflow", "2Bad", "Bad.Site", strings.Repeat("X", 49), "Nörth"}
	want := map[string]float64{"unmapped": 2, "overflow": 8}
	for i := range 16 {
		name := fmt.Sprintf("Site_%02d-North", i)
		sites = append(sites, name)
		want[name] = 1
	}
	want["Site_00-North"] = 2
	projectAt(t, project, now, version("first", sites...))
	out := projectAt(t, project, now.Add(5*time.Minute), version("second", "Site_00-North", "Spare Site", "Another Site"))
	got := make(map[string]float64)
	for _, p := range out["teams.streams"].Numbers {
		got[p.Attrs["site"].(string)] += p.Value
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("site admissions: got %v, want %v", got, want)
	}
}

func assertOneNumber(t *testing.T, out map[string]otlp.Metric, name, unit string, kind otlp.MetricKind, attrs map[string]any, value float64) otlp.NumberPoint {
	t.Helper()
	m := out[name]
	if m.Unit != unit || m.Kind != kind || m.Monotonic != (kind == otlp.MetricSum) || len(m.Numbers) != 1 || m.Numbers[0].Value != value || !reflect.DeepEqual(m.Numbers[0].Attrs, attrs) {
		t.Fatalf("%s: got %+v; want %s kind=%v %v=%v", name, m, unit, kind, attrs, value)
	}
	return m.Numbers[0]
}
