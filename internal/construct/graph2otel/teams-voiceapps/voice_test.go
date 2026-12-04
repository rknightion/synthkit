// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"maps"
	"slices"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	testAA = "a0000001-0000-4000-8000-000000000000"
	testCQ = "a0000002-0000-4000-8000-000000000000"
)

type observation struct {
	name   string
	record otlp.LogRecord
}

func TestVoiceReportUsesEachLegEndAndDoesNotReplay(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	aa := voiceLeg{app: testAA, chainIndex: 1, conference: "synthetic-conference", start: at.Add(-7 * time.Second), end: at, result: "transferred_to_cq"}
	cq := voiceLeg{app: testCQ, queue: true, conference: aa.conference, dialog: "synthetic-dialog", start: at, end: at.Add(time.Second), result: "agent_joined_conference"}
	var got []observation
	var polls []common.CompletedPoll
	p := voicePoll{}
	step := func(now time.Time, legs ...voiceLeg) {
		p.poll(now, common.AreaNormal, "test-tenant", voiceInput{ordinary: legs}, func(name string, log otlp.LogRecord) {
			got = append(got, observation{name, log})
		}, func(otlp.Metric) {}, func(poll common.CompletedPoll) { polls = append(polls, poll) })
	}
	step(at.Add(-time.Second), aa, cq)
	step(at.Add(14 * time.Minute))
	if len(got) != 0 {
		t.Fatalf("report released before safety lag: %+v", got)
	}
	step(at.Add(15*time.Minute), aa)
	if len(got) != 1 || got[0].name != "teams.auto_attendant_call" || !got[0].record.Time.Equal(aa.end) || got[0].record.Attrs["conference_id"] != aa.conference {
		t.Fatalf("first report must contain just the AA leg at its source end: %+v", got)
	}
	step(at.Add(16*time.Minute), cq)
	step(at.Add(20 * time.Minute))
	step(at.Add(25*time.Minute), aa, cq)
	if len(polls) != 5 || polls[4].Result != common.PollSuccess {
		t.Errorf("a populated but entirely deduped report is still a successful poll: %+v", polls)
	}
	if len(got) != 3 || got[1].name != "teams.call_queue_call" || !got[1].record.Time.Equal(cq.end) || got[1].record.Attrs["dialog_id"] != cq.dialog || got[2].name != "teams.call_queue_batch" || !got[2].record.Time.Equal(at.Add(20*time.Minute)) {
		t.Fatalf("CQ leg and batch must appear once at the next eligible poll: %+v", got)
	}
}

func TestVoiceBatchUsesOnlyKnownResultDenominatorAndKeepsMeasuredZero(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	zero, five := 0.0, 5.0
	row := func(queue, dialog, result, target string, wait *float64) voiceLeg {
		return voiceLeg{queue: true, app: queue, dialog: dialog, end: at, result: result, target: target, wait: wait}
	}
	const unknownQueue = "a0000003-0000-4000-8000-000000000000"
	const upperCQ = "A0000002-0000-4000-8000-000000000000"
	legs := []voiceLeg{
		row(upperCQ, "answer", "agent_joined_conference", "User", &five),
		row(upperCQ, "abandon", "disconnected", "Disconnect", nil),
		row(upperCQ, "redirect", "disconnected", "User", nil),
		row(upperCQ, "timeout", "timed_out", "Disconnect", &zero),
		row(upperCQ, "unknown", "", "", nil),
		row(upperCQ, "", "agent_joined_conference", "User", &five),
		row(unknownQueue, "unknown", "futureResult", "", nil),
		row("display-name-not-a-guid", "invalid", "agent_joined_conference", "User", &five),
	}
	metrics := make(map[string]otlp.Metric)
	batches := make(map[string]map[string]any)
	var twins int
	p := voicePoll{}
	p.poll(at.Add(15*time.Minute), common.AreaNormal, "test-tenant", voiceInput{ordinary: legs}, func(event string, log otlp.LogRecord) {
		if event == cqBatch {
			batches[log.Attrs["queue"].(string)] = log.Attrs
		} else {
			twins++
		}
	}, func(m otlp.Metric) { metrics[m.Name] = m }, func(common.CompletedPoll) {})
	if twins != len(legs) {
		t.Fatalf("report admission dropped diagnostic leg evidence: %d", twins)
	}
	wantBatch := map[string]any{"queue": testCQ, "known_result_legs": int64(4), "answered_legs": int64(1), "abandoned_legs": int64(1), "answer_share": .25, "abandon_share": .25}
	if !maps.Equal(batches[testCQ], wantBatch) || !maps.Equal(batches[unknownQueue], map[string]any{"queue": unknownQueue, "known_result_legs": int64(0), "answered_legs": int64(0), "abandoned_legs": int64(0)}) || len(batches) != 2 {
		t.Fatalf("batch denominator or source-ID admission mismatch: %v", batches)
	}
	for _, name := range []string{"teams.call_queue.answer_rate", "teams.call_queue.abandon_rate"} {
		m := metrics[name]
		if m.Kind != otlp.MetricGauge || m.Unit != "1" || len(m.Numbers) != 1 || m.Numbers[0].Value != .25 || !maps.Equal(m.Numbers[0].Attrs, map[string]any{"queue": testCQ}) {
			t.Fatalf("incorrect ratio instrument %s: %+v", name, m)
		}
	}
	m := metrics["teams.call_queue.wait_time"]
	if m.Kind != otlp.MetricHistogram || m.Unit != "s" || len(m.Histograms) != 1 {
		t.Fatalf("incorrect histogram instrument: %+v", m)
	}
	w := m.Histograms[0]
	if w.Sum != 5 || w.Count != 2 || w.Min != 0 || w.Max != 5 || !slices.Equal(w.Bounds, []float64{1, 5, 10, 20, 30, 60, 120, 300, 600}) || !slices.Equal(w.BucketCounts, []uint64{1, 1, 0, 0, 0, 0, 0, 0, 0, 0}) {
		t.Fatalf("absent wait became zero, or bucket placement is wrong: %+v", w)
	}
}
