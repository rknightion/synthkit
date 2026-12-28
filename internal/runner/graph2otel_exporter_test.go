// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"maps"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Compare the process report against actual captured resources. A tick between
// polls reads standing gauges and must not manufacture a second handoff.
func TestGraph2otelExporterAccounting(t *testing.T) {
	for _, fixture := range []string{"foundation", "coverage"} {
		t.Run(fixture, func(t *testing.T) {
			raw, err := os.ReadFile("../../e2e/fixtures/graph2otel-" + fixture + ".yaml")
			if err != nil {
				t.Fatal(err)
			}
			reg := Catalog()
			bp, err := blueprint.Load(raw, reg)
			if err != nil {
				t.Fatal(err)
			}
			metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
			metrics.Capture, logs.Capture = true, true
			r := New(Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				r.DrainQueues(ctx)
			})
			if err := r.AddBlueprint(bp); err != nil {
				t.Fatal(err)
			}
			start := time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)
			var exports int
			var previous map[string]float64
			var logFrames int
			for i, delta := range []time.Duration{0, time.Minute, time.Hour} {
				now := start.Add(delta)
				if err := r.RunOnce(t.Context(), now); err != nil {
					t.Fatal(err)
				}
				frames := metrics.Captured()
				if len(frames) != i+1 {
					t.Fatalf("tick %d: got %d metric resources", i, len(frames))
				}
				var rows, dated int
				var age float64
				// The pinned scheduler measures lag before the horizon
				// guard. Only admitted records reach the log sink below.
				if fixture == "coverage" {
					dated, age = withheldIntuneLag(i == 2)
				}
				for _, res := range logs.Captured() {
					for _, rec := range res.Records {
						if rec.EventName == "graph2otel.startup" {
							continue
						}
						rows++
						if !rec.Time.IsZero() {
							if rec.ObservedTime.Sub(rec.Time) > 165*time.Hour {
								t.Fatalf("expired %s reached the writer", rec.EventName)
							}
							dated++
							age += rec.ObservedTime.Sub(rec.Time).Seconds()
						}
					}
				}
				callPhases := map[string]bool{}
				source, fetched := map[string]float64{}, map[string]float64{}
				handoff := map[string]float64{}
				callbacks := map[string]float64{}
				reports, baselines, archives := map[string]bool{}, map[string]bool{}, map[string]bool{}
				var losses int
				var points, lagCount, active, total int
				var lagSum float64
				for _, m := range frames[i].Metrics {
					// The blob collector issues its own gate diagnostics through
					// the counted emitter (blobpipeline.reportGate, telemetry/volume.go).
					if strings.HasPrefix(m.Name, "graph2otel.blob.") || (!strings.HasPrefix(m.Name, "graph2otel.") && !strings.HasPrefix(m.Name, "io.m7kni.exporter.")) {
						points += len(m.Numbers) + len(m.Histograms) + len(m.ExpHistograms)
					}
					for _, h := range m.Histograms {
						if m.Name == "graph2otel.event.lag" {
							lagCount += int(h.Count)
							lagSum += h.Sum
						}
					}
					for _, p := range m.Numbers {
						name, _ := p.Attrs["io.m7kni.exporter.collector.name"].(string)
						signal, _ := p.Attrs["signal"].(string)
						switch m.Name {
						case "graph2otel.ingest.source_records":
							source[name] += p.Value
							if name == "teams.call_records" {
								callPhases[p.Attrs["traffic_class"].(string)] = true
							}
							if name == "teams.network_topology" && p.Attrs["traffic_class"] != "steady_state" {
								t.Fatalf("snapshot classified as backfill: %+v", p)
							}
						case "graph2otel.record.outcomes":
							if p.Attrs["outcome"] == "fetched" {
								fetched[name] += p.Value
							}
						case "graph2otel.ingest.emitted_points":
							if !p.Start.Equal(start) || !p.Time.Equal(now) || name == "" || p.Attrs["tenant_id"] != "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa" {
								t.Fatalf("invalid handoff: %+v", p)
							}
							handoff[signal] += p.Value
						case "graph2otel.otlp.delivery.export_attempts", "graph2otel.otlp.delivery.export_successes",
							"graph2otel.otlp.delivery.export_failures", "graph2otel.otlp.delivery.force_flush_failures", "graph2otel.otlp.delivery.shutdown_failures":
							assertExporterCounter(t, m, p, start, now, "{operation}")
							key := m.Name + "/" + signal
							if _, exists := callbacks[key]; exists || len(p.Attrs) != 1 || (signal != "metrics" && signal != "logs") {
								t.Fatalf("invalid callback: %+v", p)
							}
							callbacks[key] = p.Value
						case "graph2otel.otlp.logs.dropped_records":
							assertExporterCounter(t, m, p, start, now, "{record}")
							if p.Value != 0 || len(p.Attrs) != 0 {
								t.Fatalf("healthy process log loss: %+v", p)
							}
							losses++
						case "graph2otel.report_job.jobs", "graph2otel.report_job.throttle_exhausted":
							report, _ := p.Attrs["report_name"].(string)
							if report == "" || p.Attrs["tenant_id"] != "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa" {
								t.Fatalf("invalid report identity: %+v", p)
							}
							if m.Name == "graph2otel.report_job.jobs" {
								reports[report] = true
								continue
							}
							assertExporterCounter(t, m, p, start, now, "{job}")
							if baselines[report] || p.Value != 0 || len(p.Attrs) != 2 {
								t.Fatalf("unexpected report throttle baseline: %+v", p)
							}
							baselines[report] = true
						case "graph2otel.report_job.bytes":
							report, _ := p.Attrs["report_name"].(string)
							if p.Value <= 0 || fixture != "coverage" || report == "" || archives[report] || len(p.Attrs) != 2 || p.Attrs["tenant_id"] != "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa" {
								t.Fatalf("unexpected report ZIP measurement: %+v", p)
							}
							archives[report] = true
						case "graph2otel.otlp.retry_attempts", "graph2otel.otlp.transmitted_payload.bytes":
							t.Fatalf("unexpected transport measurement %s", m.Name)
						case "graph2otel.series.active":
							if len(p.Attrs) != 1 || strings.HasPrefix(p.Attrs["metric.name"].(string), "graph2otel.series.") {
								t.Fatalf("invalid active series: %+v", p)
							}
							active += int(p.Value)
						case "graph2otel.series.total":
							total = int(p.Value)
						}
					}
				}
				if active == 0 || active != total {
					t.Fatalf("tick %d: %d active series, total %d", i, active, total)
				}
				if len(source) == 0 || len(fetched) == 0 {
					t.Fatal("missing source counts")
				}
				for name, n := range source {
					if fetched[name] != n {
						t.Fatalf("%s: %v fetched, %v source", name, fetched[name], n)
					}
				}
				if handoff["log"] != float64(rows) || lagCount != dated || math.Abs(lagSum-age) > 0.001 {
					t.Fatalf("tick %d: handoff %v, %d business logs, lag %d/%g want %d/%g", i, handoff, rows, lagCount, lagSum, dated, age)
				}
				if i == 0 && handoff["metric"] != float64(points) {
					t.Fatalf("initial metric handoff %v, captured %d collector points", handoff, points)
				}
				if i == 1 && !maps.Equal(handoff, previous) {
					t.Fatalf("standing reader changed volumes: %v -> %v", previous, handoff)
				}
				previous = handoff
				if fixture == "foundation" {
					if !callPhases["cold_start_backfill"] || callPhases["steady_state"] != (i == 2) {
						t.Fatalf("tick %d: wrong call poll traffic classes %v", i, callPhases)
					}
					polls := 1
					if i == 2 {
						polls++
					}
					if source["teams.network_topology"] != float64(3*polls) || source["teams.sip_device_policy"] != float64(2*polls) || handoff["metric"] != float64(points*polls) || points != 4 {
						t.Fatalf("unexpected Teams snapshot: %v, %v, %d points", source, handoff, points)
					}
				}
				if len(callbacks) != 10 || losses != 1 {
					t.Fatalf("missing healthy delivery baseline: got %d callback points and %d log loss points", len(callbacks), losses)
				}
				for _, suffix := range []string{"export_attempts", "export_successes", "export_failures", "force_flush_failures", "shutdown_failures"} {
					key := "graph2otel.otlp.delivery." + suffix
					var wantMetrics, wantLogs float64
					if suffix == "export_attempts" || suffix == "export_successes" {
						wantMetrics, wantLogs = float64(i), float64(exports)
					}
					if callbacks[key+"/metrics"] != wantMetrics || callbacks[key+"/logs"] != wantLogs {
						t.Fatalf("tick %d: %s report %v, want %v metric and %v log batches", i, key, callbacks, wantMetrics, wantLogs)
					}
				}
				if fixture == "coverage" && !archives["AllDeviceCertificates"] {
					t.Fatal("missing certificate report ZIP")
				}
				for report := range archives {
					if !reports[report] {
						t.Fatalf("ZIP without completed report %q", report)
					}
				}
				if !maps.Equal(reports, baselines) || (fixture == "coverage") != (len(reports) > 0) {
					t.Fatalf("tick %d: throttle baselines %v do not match started reports %v", i, baselines, reports)
				}
				if n := len(logs.Captured()); n > logFrames {
					exports++
					logFrames = n
				}
			}
		})
	}
}

// The coverage fixture starts on 7 December at 12:05 UTC. Its uncensored
// source replay has two weekday maintenance events at 09:17 and 10:02
// from 9 to 30 November outside the horizon, plus three 30 November
// boots. Only the boot report repeats on the hourly refresh.
func withheldIntuneLag(hourly bool) (int, float64) {
	at := time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)
	var count int
	var age time.Duration
	for day := 9; day <= 30; day++ {
		first := time.Date(2026, 11, day, 9, 17, 0, 0, time.UTC)
		if first.Weekday() != time.Saturday && first.Weekday() != time.Sunday {
			count += 2
			age += at.Sub(first) + at.Sub(first.Add(45*time.Minute))
		}
	}
	for _, boot := range []time.Time{
		time.Date(2026, 11, 30, 9, 52, 37, 0, time.UTC),
		time.Date(2026, 11, 30, 8, 32, 33, 0, time.UTC),
		time.Date(2026, 11, 30, 9, 21, 41, 0, time.UTC),
	} {
		count++
		age += at.Sub(boot)
		if hourly {
			count++
			age += at.Add(time.Hour).Sub(boot)
		}
	}
	return count, age.Seconds()
}

func assertExporterCounter(t *testing.T, m otlp.Metric, p otlp.NumberPoint, start, now time.Time, unit string) {
	t.Helper()
	if m.Kind != otlp.MetricSum || !m.Monotonic || m.Temporality != otlp.TemporalityCumulative || m.Unit != unit || !p.Start.Equal(start) || !p.Time.Equal(now) {
		t.Fatalf("invalid cumulative %s counter at %s: %+v", m.Name, now, p)
	}
}
