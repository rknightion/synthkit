// SPDX-License-Identifier: AGPL-3.0-only

package teamscallmetrics

import (
	"context"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// This is an explicit fixture at the typed source boundary, not a scheduler
// rating distribution or evidence of a rating from a real user.
func TestPreparedEndpointFeedbackRequiresExplicitRating(t *testing.T) {
	const metric = "teams.stream.feedback"
	now := time.Date(2026, 1, 6, 12, 0, 0, 0, time.UTC)
	start := now.Add(-5 * time.Minute)
	for _, tc := range []struct {
		name     string
		feedback *callfacts.Feedback
		want     bool
	}{
		{name: "explicit_rating", feedback: &callfacts.Feedback{Rating: "Fair", Text: "Good"}, want: true},
		{name: "absent"},
		{name: "zero_value", feedback: &callfacts.Feedback{}},
		{name: "wrong_field", feedback: &callfacts.Feedback{Text: "Good"}},
		{name: "not_rated", feedback: &callfacts.Feedback{Rating: "notRated"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			batch := &callfacts.Batch{Versions: []callfacts.Version{{
				Number: 1, AvailableAt: now,
				Call: &callfacts.Call{ID: "fixture-call", Start: start, End: start.Add(time.Minute)},
				Record: callfacts.Record{
					Rollup: callfacts.Rollup{Health: "poor"},
					Streams: []callfacts.StreamObservation{{
						SessionID: "fixture-session", Media: "audio", MediaLabel: "main-audio",
						Stream:  callfacts.Stream{Start: start, Direction: "callerToCallee", Measurements: callfacts.Measurements{AverageLoss: new(0.0)}},
						Verdict: callfacts.Verdict{Health: "poor", Cause: "rtt"},
						Caller:  callfacts.Side{Endpoint: callfacts.Endpoint{Feedback: tc.feedback}},
					}},
				},
			}}}
			prepared := common.NewPrepared(func(context.Context, *common.Tick) (*callfacts.Batch, error) {
				return batch, nil
			})
			emit := prepared.Project(NewProjector())
			out := make(map[string]otlp.Metric)
			tick := &common.Tick{Now: now, Emitter: capture{t: t, metrics: out}}
			if err := prepared.Prepare(t.Context(), tick); err != nil {
				t.Fatal(err)
			}
			if err := emit(t.Context(), tick); err != nil {
				t.Fatal(err)
			}
			if points := out["teams.streams"].Numbers; len(points) != 1 || points[0].Value != 1 || points[0].Attrs["stream_health"] != "poor" {
				t.Fatalf("source stream was not counted as poor: %+v", points)
			}
			if points := out["teams.stream.packet_loss"].Histograms; len(points) != 1 || points[0].Count != 1 || points[0].Sum != 0 {
				t.Fatalf("observed zero loss was not projected: %+v", points)
			}
			if !tc.want {
				if m, present := out[metric]; present {
					t.Fatalf("feedback series must be absent without an explicit rating, not even a zero point: %+v", m)
				}
				return
			}
			assertOneNumber(t, out, metric, "{rating}", otlp.MetricSum, map[string]any{"media": "audio", "rating": "fair"}, 1)
			if out[metric].Temporality != otlp.TemporalityCumulative {
				t.Fatalf("feedback sum is not cumulative: %+v", out[metric])
			}
		})
	}
}
