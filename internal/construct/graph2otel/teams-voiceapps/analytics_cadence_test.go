// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"maps"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestVoiceRatesReplaceOnlyOnPublishedBatch(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	first := voiceLeg{queue: true, app: testCQ, dialog: "answered", end: at.Add(-15 * time.Minute), result: "agent_joined_conference"}
	second := voiceLeg{queue: true, app: testCQ, dialog: "abandoned", end: first.end.Add(10 * time.Minute), result: "disconnected"}
	unknown := voiceLeg{queue: true, app: testCQ, dialog: "no-result", end: second.end.Add(5 * time.Minute)}
	third := voiceLeg{queue: true, app: testCQ, dialog: "answered-later", end: unknown.end.Add(5 * time.Minute), result: "agent_joined_conference"}
	var poll voicePoll
	for _, step := range []struct {
		name       string
		offset     time.Duration
		legs       []voiceLeg
		rates      map[string]float64
		batch      map[string]any
		pollResult common.PollResult
	}{
		{"initial publication", 0, []voiceLeg{first, second}, map[string]float64{"answer": 1, "abandon": 0}, knownVoiceBatch(1, 0), common.PollSuccess},
		{"no new publication", 17 * time.Second, nil, map[string]float64{"answer": 1, "abandon": 0}, nil, ""},
		{"duplicate observation", 17 * time.Second, nil, nil, nil, ""},
		{"backwards observation", 16 * time.Second, nil, nil, nil, ""},
		{"successful empty clears", 5 * time.Minute, nil, nil, nil, common.PollEmpty},
		{"read after clear", 8 * time.Minute, nil, nil, nil, ""},
		{"next publication", 10 * time.Minute, nil, map[string]float64{"answer": 0, "abandon": 1}, knownVoiceBatch(0, 1), common.PollSuccess},
		{"unknown replaces the same queue", 15 * time.Minute, []voiceLeg{unknown}, nil, map[string]any{"queue": testCQ, "known_result_legs": int64(0), "answered_legs": int64(0), "abandoned_legs": int64(0)}, common.PollSuccess},
		{"read after unknown", 16 * time.Minute, nil, nil, nil, ""},
		{"publication after unknown", 20 * time.Minute, []voiceLeg{third}, map[string]float64{"answer": 1, "abandon": 0}, knownVoiceBatch(1, 0), common.PollSuccess},
		{"drained duplicate clears without a new accepted leg", 25 * time.Minute, []voiceLeg{third}, nil, nil, common.PollSuccess},
	} {
		now := at.Add(step.offset)
		got := map[string]float64{}
		var batches []otlp.LogRecord
		var completions []common.CompletedPoll
		poll.poll(now, common.AreaNormal, "test-tenant", voiceInput{ordinary: step.legs}, func(name string, r otlp.LogRecord) {
			if name == cqBatch {
				batches = append(batches, r)
			}
		}, func(m otlp.Metric) {
			var ratio string
			switch m.Name {
			case "teams.call_queue.answer_rate":
				ratio = "answer"
			case "teams.call_queue.abandon_rate":
				ratio = "abandon"
			default:
				return
			}
			if len(m.Numbers) != 1 {
				t.Fatalf("%s: wrong rate point count: %v", step.name, m.Numbers)
			}
			p := m.Numbers[0]
			if !p.Time.Equal(now) || !p.Start.IsZero() || !maps.Equal(p.Attrs, map[string]any{"queue": testCQ}) {
				t.Fatalf("%s: wrong rate clock or identity: %v", step.name, p)
			}
			if _, exists := got[ratio]; exists {
				t.Fatalf("%s: duplicate %s ratio", step.name, ratio)
			}
			got[ratio] = p.Value
		}, func(p common.CompletedPoll) { completions = append(completions, p) })
		if !maps.Equal(got, step.rates) {
			t.Fatalf("%s: ratios %v, want %v", step.name, got, step.rates)
		}
		if step.batch == nil && len(batches) != 0 || step.batch != nil && (len(batches) != 1 || !maps.Equal(batches[0].Attrs, step.batch) || !batches[0].Time.Equal(now)) {
			t.Fatalf("%s: batch log %v, want %v", step.name, batches, step.batch)
		}
		if step.pollResult == "" && len(completions) != 0 || step.pollResult != "" && (len(completions) != 1 || completions[0].Result != step.pollResult) {
			t.Fatalf("%s: completions %v, want %s", step.name, completions, step.pollResult)
		}
	}
}

func knownVoiceBatch(answer, abandon int64) map[string]any {
	return map[string]any{"queue": testCQ, "known_result_legs": int64(1), "answered_legs": answer, "abandoned_legs": abandon,
		"answer_share": float64(answer), "abandon_share": float64(abandon)}
}
