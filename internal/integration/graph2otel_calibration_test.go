// SPDX-License-Identifier: AGPL-3.0-only

package integration

import (
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// TestGraph2otelSmallTenantCalibration checks native logs from the unmodified
// stock blueprint. See signals/graph2otel-teams-calls.md for the sampling plan.
func TestGraph2otelSmallTenantCalibration(t *testing.T) {
	data, err := os.ReadFile("../../blueprints/graph2otel-small-tenant.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := runner.Catalog()
	res, err := blueprint.Load(data, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
		t.Fatal(err)
	}
	logs := &duOTLPLogCapture{}
	r := runner.New(runner.Sinks{OTLPLogs: logs}, reg, runner.Options{})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	defer r.DrainQueues(t.Context())

	// Tuesday morning through Wednesday afternoon in London (GMT).
	start := time.Date(2026, 1, 13, 8, 0, 0, 0, time.UTC)
	end := start.Add(31 * time.Hour)
	var sample teamsSample
	versions := make(map[string]int64)
	for now := start.Add(-time.Hour); !now.After(end.Add(2 * time.Hour)); now = now.Add(5 * time.Minute) {
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		// RunOnce synchronously flushes delivery. Match streams to their
		// parent in this poll, even when a later segment starts past end.
		calls := make(map[string]otlp.LogRecord)
		var audio []otlp.LogRecord
		for _, resource := range logs.resources {
			for _, row := range resource.Records {
				switch row.EventName {
				case "teams.call":
					if row.Time.Before(start) || !row.Time.Before(end) {
						continue
					}
					id := row.Attrs["call_id"].(string)
					v := row.Attrs["version"].(int64)
					if id == "" || v != versions[id]+1 || calls[id].Attrs != nil {
						t.Fatal("missing or duplicate call version")
					}
					lag := now.Sub(row.Time) - time.Duration(row.Attrs["duration_seconds"].(float64)*float64(time.Second))
					if v == 1 && (lag < 17*time.Minute || lag >= 40*time.Minute) {
						t.Fatalf("first release lag %v outside poll window", lag)
					}
					versions[id], calls[id] = v, row
					sample.call(t, row.Attrs)
				case "teams.call_stream":
					if row.Attrs["media"] == "audio" {
						audio = append(audio, row)
					}
				}
			}
		}
		logs.resources = nil
		for _, row := range audio {
			if call, ok := calls[row.Attrs["call_id"].(string)]; ok {
				if call.Attrs["version"] != row.Attrs["version"] {
					t.Fatal("stream and call versions differ")
				}
				sample.stream(t, row.Attrs)
			}
		}
	}
	sample.check(t, len(versions))
}

type teamsSample struct {
	groups, peers, rtt, jitter             []float64
	pstn, small, udp, zeroLoss, lowPackets int
	satin, pcmu, opus                      int
}

func (s *teamsSample) call(t *testing.T, a map[string]any) {
	duration := a["duration_seconds"].(float64)
	switch a["call_type"] {
	case "groupCall":
		s.groups = append(s.groups, duration)
	case "peerToPeer":
		s.peers = append(s.peers, duration)
	default:
		t.Fatal("unknown call type")
	}
	if a["organizer_identity_kind"].(string) == "pstn" {
		s.pstn++
	}
	if n := a["participant_count"].(int); n == 2 || n == 3 {
		s.small++
	}
	if a["dominant_transport"].(string) == "udp" {
		s.udp++
	}
}

func (s *teamsSample) stream(t *testing.T, a map[string]any) {
	s.rtt = append(s.rtt, a["average_rtt_ms"].(float64))
	s.jitter = append(s.jitter, a["average_jitter_ms"].(float64))
	if a["average_packet_loss_rate"].(float64) == 0 {
		s.zeroLoss++
	}
	if a["stream_health_cause"] == "low_packet_utilisation" {
		if a["stream_health"] != "unclassified" || a["packet_utilization"].(int64) > 500 {
			t.Fatal("inconsistent low packet evidence")
		}
		s.lowPackets++
	}
	switch a["audio_codec"].(string) {
	case "satin":
		s.satin++
	case "pcmu":
		s.pcmu++
	case "opus":
		s.opus++
	}
}

func (s *teamsSample) check(t *testing.T, unique int) {
	calls, audio := len(s.groups)+len(s.peers), len(s.rtt)
	t.Logf("%d distinct starts, %d group and %d peer logs, %d audio streams", unique, len(s.groups), len(s.peers), audio)
	if unique < 800 || len(s.groups) < 800 || len(s.peers) < 100 || audio < 3000 {
		t.Fatal("insufficient calibration cohort")
	}
	percent := func(n, total int) float64 { return 100 * float64(n) / float64(total) }
	quantile := func(values []float64, p int) float64 {
		slices.Sort(values)
		return values[(len(values)*p-1)/100]
	}
	// Issue #894, 24 December decision. Six fixed bands and nine
	// restatements from the reported aggregates, independent of the draw.
	for _, b := range []struct {
		name           string
		got, low, high float64
	}{
		{"group calls %", percent(len(s.groups), calls), 79, 91},
		{"PSTN organiser %", percent(s.pstn, calls), 55, 69},
		{"2 to 3 participants %", percent(s.small, calls), 75, 90},
		{"group duration p50 s", quantile(s.groups, 50), 26, 42},
		{"peer duration p50 s", quantile(s.peers, 50), 85, 145},
		{"audio RTT p50 ms", quantile(s.rtt, 50), 12, 21},
		{"audio RTT p99 ms", quantile(s.rtt, 99), 260, 450},
		{"audio jitter p50 ms", quantile(s.jitter, 50), .7, 1.4},
		{"audio zero loss %", percent(s.zeroLoss, audio), 85, 100},
		{"audio low packet unclassified %", percent(s.lowPackets, audio), 41, 55},
		{"audio SATIN %", percent(s.satin, audio), 32, 48},
		{"audio PCMU %", percent(s.pcmu, audio), 15, 50},
		{"audio Opus %", percent(s.opus, audio), 11, 23},
		{"audio three leading codecs %", percent(s.satin+s.pcmu+s.opus, audio), 90, 100},
		{"UDP dominant %", percent(s.udp, calls), 79, 93},
	} {
		t.Logf("%s %.3f [%g, %g]", b.name, b.got, b.low, b.high)
		if math.IsNaN(b.got) || b.got < b.low || b.got > b.high {
			t.Errorf("%s outside calibration band", b.name)
		}
	}
}
