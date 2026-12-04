// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"maps"
	"slices"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestVoiceAreaWarmQueueAndActiveLifetime(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	w := voiceWorld(t)
	site := w.Sites[0].ID
	inv := buildInventory(t, w, voicefacts.Spec{
		Numbers:    []voicefacts.NumberSpec{{E164: w.PhoneRanges[0].Numbers[0], Route: callfacts.CallingPlan, AppKey: "menu"}},
		Attendants: []voicefacts.AttendantSpec{{Key: "menu", Name: "Front Desk", SiteID: site, MenuQueueKeys: []string{"support"}}},
		Queues:     []voicefacts.QueueSpec{{Key: "support", Name: "Support", SiteID: site, Agents: []voicefacts.AgentSpec{{UserID: w.Users[0].ID, OptedIn: true}}}},
	})
	ingress := inv.ServiceNumbers()[0]
	route := ingress.Routes[0]
	_, project := NewProjection(inv, nil, nil)
	call := func(id string, start, end time.Duration) *callfacts.Call {
		return serviceCall(ingress, route, at.Add(start), at.Add(end), id)
	}
	step := func(offset time.Duration, mode common.AreaMode, calls ...*callfacts.Call) (*voiceRecording, []common.CompletedPoll) {
		t.Helper()
		out, polls := &voiceRecording{}, &common.PollBatch{}
		tick := &common.Tick{World: w, Now: at.Add(offset), AreaMode: mode, Emitter: out, Polls: polls}
		if err := project(t.Context(), tick, &callfacts.Batch{Calls: calls}); err != nil {
			t.Fatal(err)
		}
		return out, polls.Completed()
	}
	assertLifetime := func(out *voiceRecording, atOffset time.Duration, aaCount, waitCount uint64, sum, high float64, buckets []uint64) {
		t.Helper()
		aa := areaMetric(t, out, "teams.auto_attendant.calls")
		wait := areaMetric(t, out, "teams.call_queue.wait_time")
		if aa.Kind != otlp.MetricSum || !aa.Monotonic || len(aa.Numbers) != 1 || wait.Kind != otlp.MetricHistogram || len(wait.Histograms) != 1 {
			t.Fatalf("want only active AA and queue series: %+v, %+v", aa, wait)
		}
		s, h := aa.Numbers[0], wait.Histograms[0]
		now := at.Add(atOffset)
		if s.Value != float64(aaCount) || !s.Start.Equal(at) || !s.Time.Equal(now) || !maps.Equal(s.Attrs, map[string]any{"auto_attendant": route.Attendant.ID, "voice_outcome": "transferred"}) {
			t.Errorf("AA sum changed outside active collection: %+v", s)
		}
		if h.Count != waitCount || h.Sum != sum || !h.HasMinMax || h.Min != 2 || h.Max != high || !h.Start.Equal(at) || !h.Time.Equal(now) || !maps.Equal(h.Attrs, map[string]any{"queue": route.Queue.ID}) ||
			!slices.Equal(h.Bounds, []float64{1, 5, 10, 20, 30, 60, 120, 300, 600}) || !slices.Equal(h.BucketCounts, buckets) {
			t.Errorf("wrong wait distribution: %+v", h)
		}
	}
	baseline, _ := step(0, common.AreaNormal, call("visible", -15*time.Minute-20*time.Second, -15*time.Minute))
	baselineBuckets := []uint64{0, 1, 0, 0, 0, 0, 0, 0, 0, 0}
	assertLifetime(baseline, 0, 1, 1, 2, 2, baselineBuckets)
	_, polls := step(time.Minute, common.AreaMuted,
		call("hidden-busy", -14*time.Minute-30*time.Second, -10*time.Minute),
		call("hidden-disconnect", -14*time.Minute, -14*time.Minute+14*time.Second),
		call("hidden-short-disconnect", -13*time.Minute-30*time.Second, -13*time.Minute-23*time.Second),
		call("hidden-terminated", -13*time.Minute, -13*time.Minute+time.Second),
		call("pending-active", -10*time.Minute-15*time.Second, -10*time.Minute+40*time.Second))
	if len(polls) != 0 {
		t.Fatalf("off-grid mute forced a poll: %+v", polls)
	}
	muted, polls := step(5*time.Minute, common.AreaMuted)
	if len(muted.logs) != 0 || len(muted.metrics) != 0 {
		t.Errorf("muted due poll rendered output: logs=%+v metrics=%+v", muted.logs, muted.metrics)
	}
	if len(polls) != 1 || polls[0].Collector != voiceCollector || polls[0].Result != common.PollSuccess || polls[0].Watermark == nil || !polls[0].Watermark.Equal(at.Add(-10*time.Minute)) {
		t.Fatalf("muted due poll did not drain through the normal lag boundary: %+v", polls)
	}
	resumed, polls := step(6*time.Minute, common.AreaResumed)
	assertLifetime(resumed, 6*time.Minute, 1, 1, 2, 2, baselineBuckets)
	assertAreaRates(t, resumed, at.Add(6*time.Minute), route.Queue.ID, 1.0/3, 2.0/3)
	if len(resumed.logs) != 2 || resumed.logs[0].EventName != aaConfig || resumed.logs[1].EventName != cqConfig {
		t.Errorf("off-grid resume should render only the two inventory twins: %+v", resumed.logs)
	}
	if len(polls) != 0 {
		t.Errorf("off-grid resume claimed a poll: %+v", polls)
	}
	duplicate, polls := step(6*time.Minute, common.AreaResumed)
	if len(duplicate.metrics) != 0 || len(duplicate.logs) != 0 || len(polls) != 0 {
		t.Errorf("duplicate resume emitted output: %+v, %+v", duplicate, polls)
	}
	step(7*time.Minute, common.AreaMuted)
	next, polls := step(10*time.Minute, common.AreaResumed)
	// The pending leg became eligible only now. The hidden busy call held its
	// agent until 09:50, so this call waited nine seconds, not two.
	assertLifetime(next, 10*time.Minute, 1, 2, 11, 9, []uint64{0, 1, 1, 0, 0, 0, 0, 0, 0, 0})
	assertAreaRates(t, next, at.Add(10*time.Minute), route.Queue.ID, 1, 0)
	var events []otlp.LogRecord
	for _, log := range next.logs {
		if log.EventName != aaConfig && log.EventName != cqConfig {
			events = append(events, log)
		}
	}
	if len(polls) != 1 || len(events) != 2 || events[0].EventName != cqCall || events[0].Attrs["dialog_id"] != "dialog-pending-active" || !events[0].Time.Equal(at.Add(-10*time.Minute+40*time.Second)) ||
		events[1].EventName != cqBatch || events[1].Attrs["known_result_legs"] != int64(1) {
		t.Fatalf("next due poll replayed hidden rows or lost the pending leg: logs=%+v polls=%+v", events, polls)
	}
}

func TestVoiceAreaResumesLatestBatchIncludingClears(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	visible := voiceLeg{queue: true, app: testCQ, dialog: "visible", end: at.Add(-15 * time.Minute), result: "agent_joined_conference"}
	hidden := voiceLeg{queue: true, app: testCQ, dialog: "hidden", end: at.Add(-10 * time.Minute), result: "disconnected"}
	unknown := voiceLeg{queue: true, app: testCQ, dialog: "unknown", end: hidden.end}
	for _, c := range []struct {
		name   string
		legs   []voiceLeg
		result common.PollResult
		known  bool
	}{
		{"known zero answer", []voiceLeg{hidden}, common.PollSuccess, true},
		{"empty", nil, common.PollEmpty, false},
		{"unknown", []voiceLeg{unknown}, common.PollSuccess, false},
		{"deduped", []voiceLeg{visible}, common.PollSuccess, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var p voicePoll
			step := func(offset time.Duration, mode common.AreaMode, legs []voiceLeg) (*voiceRecording, []common.CompletedPoll) {
				t.Helper()
				out := &voiceRecording{}
				var polls []common.CompletedPoll
				p.poll(at.Add(offset), mode, "test-tenant", voiceInput{ordinary: legs}, func(event string, log otlp.LogRecord) {
					log.EventName = event
					out.Log(common.TransportVAAC, log)
				}, out.Metric, func(p common.CompletedPoll) { polls = append(polls, p) })
				return out, polls
			}
			initial, _ := step(0, common.AreaNormal, []voiceLeg{visible})
			assertAreaRates(t, initial, at, testCQ, 1, 0)
			muted, polls := step(5*time.Minute, common.AreaMuted, c.legs)
			if len(polls) != 1 || polls[0].Result != c.result || len(muted.metrics) != 0 || len(muted.logs) != 0 {
				t.Fatalf("muted poll outcome or rendering: %+v, %+v", polls, muted)
			}
			resumed, polls := step(6*time.Minute, common.AreaResumed, nil)
			if c.known {
				assertAreaRates(t, resumed, at.Add(6*time.Minute), testCQ, 0, 1)
			} else if len(resumed.metrics) != 0 {
				t.Errorf("retained old gauge across a batch without known results: %+v", resumed.metrics)
			}
			if len(resumed.logs) != 0 || len(polls) != 0 {
				t.Errorf("resume emitted a batch or completion: %+v, %+v", resumed.logs, polls)
			}
			duplicate, polls := step(6*time.Minute, common.AreaResumed, nil)
			if len(duplicate.metrics) != 0 || len(duplicate.logs) != 0 || len(polls) != 0 {
				t.Errorf("duplicate resume emitted output: %+v, %+v", duplicate, polls)
			}
			if c.known {
				// A previously muted leg seen again in the overlap is still a
				// duplicate, not a first visible event or quality denominator.
				repeated, polls := step(10*time.Minute, common.AreaNormal, []voiceLeg{hidden})
				if len(repeated.logs) != 0 || len(repeated.metrics) != 0 || len(polls) != 1 || polls[0].Result != common.PollSuccess {
					t.Errorf("muted leg was not remembered by dedupe: %+v, %+v", repeated, polls)
				}
			}
		})
	}
}

func areaMetric(t *testing.T, out *voiceRecording, name string) otlp.Metric {
	t.Helper()
	var got []otlp.Metric
	for _, m := range out.metrics {
		if m.Name == name {
			got = append(got, m)
		}
	}
	if len(got) != 1 {
		t.Fatalf("metric %s: got %d observations, want one", name, len(got))
	}
	return got[0]
}

func assertAreaRates(t *testing.T, out *voiceRecording, now time.Time, queue string, answer, abandon float64) {
	t.Helper()
	for name, want := range map[string]float64{"teams.call_queue.answer_rate": answer, "teams.call_queue.abandon_rate": abandon} {
		m := areaMetric(t, out, name)
		if m.Kind != otlp.MetricGauge || len(m.Numbers) != 1 || !m.Numbers[0].Time.Equal(now) || m.Numbers[0].Value != want || !maps.Equal(m.Numbers[0].Attrs, map[string]any{"queue": queue}) {
			t.Errorf("current %s: %+v, want %g for %s at %s", name, m, want, queue, now)
		}
	}
}
