// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"maps"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestVoiceCallMetricAccounting(t *testing.T) {
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	end := start.Add(3 * time.Hour)
	metrics, logs := runVoiceInputFixture(t, start)
	want := voiceCallTotals(t, logs, end)
	got := map[string]float64{}
	for _, frame := range metrics {
		for _, metric := range frame.Metrics {
			if metric.Name == "teams.call.metrics_skipped" {
				t.Fatal("healthy fixture emitted a skipped call")
			}
			if _, ok := want[metric.Name]; !ok {
				continue
			}
			// Cumulative series and the rolling client snapshot are read once.
			for _, p := range metric.Numbers {
				if p.Time.Equal(end) {
					got[metric.Name] += p.Value
				}
			}
			for _, p := range metric.Histograms {
				if p.Time.Equal(end) {
					got[metric.Name] += float64(p.Count)
				}
			}
		}
	}
	for name, count := range want {
		if count <= 0 {
			t.Errorf("no positive %s evidence", name)
		}
	}
	if len(want) != 10 || !maps.Equal(got, want) {
		t.Fatalf("final voice sample = %v, want ten positive instruments from logs %v", got, want)
	}
	t.Logf("voice totals from native samples and logs agree: %v", got)
	cat, reqs := pinnedCatalogue(t), pinnedRequirements(t)
	actual, err := observed(cat, voiceTenant, metrics, nil)
	if err != nil {
		t.Fatal(err)
	}
	picker := captureTeamsSiteInputs(t, cat, start)
	present := actual.withBindings(cat, picker, voiceTenant, actual.witness)
	for _, name := range []string{"teams.stream.feedback", "teams.call.health_transitions"} {
		without, err := observed(cat, voiceTenant, withoutMetric(metrics, name), nil)
		if err != nil {
			t.Fatal(err)
		}
		removed := without.withBindings(cat, picker, voiceTenant, without.witness)
		matched := 0
		for _, req := range reqs {
			if req.signal.name == name {
				matched++
				if yes, err := present(req); err != nil || !yes {
					t.Fatalf("missing %s: %v", req.id, err)
				}
				if yes, err := removed(req); err != nil || yes {
					t.Fatalf("removed %s: covered=%v, err=%v", name, yes, err)
				}
			}
		}
		if matched != 3 {
			t.Fatalf("%s: checked %d requirements", name, matched)
		}
	}
}

func voiceCallTotals(t *testing.T, logs []otlp.LogResource, end time.Time) map[string]float64 {
	t.Helper()
	totals := map[string]float64{}
	health := map[string]string{}
	inWindow := map[string]bool{}
	ratings := map[[4]string]bool{}
	failures := map[[2]string]bool{}
	clients := map[[4]string]bool{}
	for _, frame := range logs {
		for _, row := range frame.Records {
			if row.EventName != "teams.call" {
				continue
			}
			id, h := voiceText(row, "call_id"), voiceText(row, "call_health")
			if row.Attrs["version"] == int64(1) {
				totals["teams.calls"]++
				at, err := time.Parse(time.RFC3339Nano, voiceText(row, "end_time"))
				if err != nil {
					t.Fatal(err)
				}
				inWindow[id] = !at.Before(end.Add(-59 * time.Minute))
			} else if health[id] != "" && health[id] != h {
				totals["teams.call.health_transitions"]++
			}
			health[id] = h
		}
	}
	for _, frame := range logs {
		for _, row := range frame.Records {
			if row.EventName != "teams.call_stream" || row.Attrs["version"] != int64(1) {
				continue
			}
			id, media := voiceText(row, "call_id"), voiceText(row, "media")
			totals["teams.streams"]++
			for field, name := range map[string]string{"average_rtt_ms": "teams.stream.rtt", "average_jitter_ms": "teams.stream.jitter", "average_packet_loss_rate": "teams.stream.packet_loss"} {
				if _, ok := row.Attrs[field]; ok {
					totals[name]++
				}
			}
			sender := "caller_"
			if voiceText(row, "direction") == "calleeToCaller" {
				sender = "callee_"
			}
			if p := voiceText(row, sender+"transport_protocol"); media == "audio" && (p == "udp" || p == "tcp") {
				totals["teams.stream.transport"]++
			}
			for _, side := range []string{"caller_", "callee_"} {
				switch rating := voiceText(row, side+"feedback_rating"); rating {
				case "", "notRated":
				case "excellent", "bad":
					ratings[[4]string{id, voiceText(row, "session_id"), side, media}] = true
				default:
					t.Fatalf("unexpected scheduled rating %q", rating)
				}
				// This fixture has one client train and unversioned service endpoints.
				if family := voiceText(row, side+"product_family"); family != "" && inWindow[id] {
					clients[[4]string{id, voiceText(row, side+"platform"), family, voiceText(row, side+"client_version")}] = true
				}
			}
			for _, key := range []string{"session_failure_stage", "segment_failure_stage"} {
				if stage := voiceText(row, key); stage != "" {
					failures[[2]string{id, stage}] = true
				}
			}
		}
	}
	totals["teams.client_versions"] = float64(len(clients))
	totals["teams.call.failures"] = float64(len(failures))
	totals["teams.stream.feedback"] = float64(len(ratings))
	return totals
}
