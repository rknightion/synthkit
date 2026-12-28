// SPDX-License-Identifier: AGPL-3.0-only

package lambda_test

import (
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/causal"
	"github.com/rknightion/synthkit/internal/construct/lambda"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/loki"
)

func TestInvocationLogs(t *testing.T) {
	now := time.Date(2026, 10, 24, 9, 5, 0, 0, time.UTC)
	seen := map[string]bool{}
	report := regexp.MustCompile(`^REPORT RequestId: ([0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})\s+Duration: ([0-9]+\.[0-9]+) ms\s+Billed Duration: ([0-9]+) ms\s+Memory Size: 256 MB\s+Max Memory Used: 87 MB$`)
	for _, fn := range []lambda.Function{
		{Name: "worker", InvocationsPerMin: 5, AsyncReceivedPerMin: 4, AsyncDroppedFraction: 0.5, StreamBatchesPerMin: 1, ThrottlesPerMin: 2, DurationMS: 20.25, DurationMSMin: 10, DurationMSMax: 35},
		{Name: "worker", Resource: "fn-conc", ErrorFraction: 0.1},
	} {
		baseline := build(t, boundConfig(fn))
		fn.Logs = &lambda.InvocationLogs{MemorySizeMB: 256, MaxMemoryUsedMB: 87}
		logged := build(t, boundConfig(fn))
		if !slices.Equal(baseline.Signals(), []core.SignalClass{core.Metrics}) || !slices.Contains(logged.Signals(), core.Logs) {
			t.Fatalf("signals without/with logs: %v / %v", baseline.Signals(), logged.Signals())
		}
		for tick := range 2 {
			at := now.Add(time.Duration(tick) * time.Minute)
			run := func(c core.Construct) (map[string]float64, []loki.Stream) {
				metrics := &capture{}
				logs := loki.New("", "", "", true)
				logs.Capture = true
				engine := shape.New("UTC", []string{"dependency_unavailable@2026-10-24T09:00/30m#0.25@dep"})
				if err := c.Tick(t.Context(), at, &core.World{Metrics: metrics, Logs: logs, Shape: engine}); err != nil {
					t.Fatal(err)
				}
				return seriesByName(metrics, fn.Name), logs.Captured()
			}
			want, silent := run(baseline)
			got, streams := run(logged)
			if len(silent) != 0 || !maps.Equal(want, got) {
				t.Fatalf("logs changed baseline: silent streams %d, metrics %v / %v", len(silent), want, got)
			}
			labels := map[string]string{"__aws_log_type": "cloudwatch", "__aws_cloudwatch_log_group": "/aws/lambda/worker", "__aws_cloudwatch_owner": "111122223333"}
			if len(streams) != 1 || !maps.Equal(streams[0].Labels, labels) {
				t.Fatal("expected exactly one lambda-promtail stream with default labels")
			}
			lines := streams[0].Lines
			n := len(lines) / 3
			if n == 0 || len(lines)%3 != 0 || float64(n) != got["aws_lambda_invocations_sum"] || float64(n) != got["aws_lambda_duration_sample_count"] {
				t.Fatalf("%d lines for %v", len(lines), got)
			}
			sum, lo, hi := 0.0, math.Inf(1), 0.0
			for i := 0; i < len(lines); i += 3 {
				match := report.FindStringSubmatch(lines[i+2].Body)
				if match == nil {
					t.Fatal(lines[i+2].Body)
				}
				id := match[1]
				if seen[id] || lines[i].Body != "START RequestId: "+id+" Version: $LATEST" || lines[i+1].Body != "END RequestId: "+id {
					t.Fatalf("invalid or reused triplet %v", lines[i:i+3])
				}
				seen[id] = true
				for _, line := range lines[i : i+3] {
					if len(line.Meta) != 0 {
						t.Fatalf("unexpected metadata: %v", line.Meta)
					}
				}
				ms, err := strconv.ParseFloat(match[2], 64)
				if err != nil || match[3] != strconv.FormatFloat(math.Ceil(ms), 'f', 0, 64) {
					t.Fatal(lines[i+2].Body)
				}
				sum += ms
				lo, hi = math.Min(lo, ms), math.Max(hi, ms)
			}
			if lo == hi {
				t.Fatal("fixture must exercise a duration spread")
			}
			for suffix, v := range map[string]float64{"minimum": lo, "maximum": hi, "average": sum / float64(n), "sum": sum} {
				metric := got["aws_lambda_duration_"+suffix]
				if math.Abs(v-metric) > 1e-8 {
					t.Fatalf("REPORT %s = %v, Duration = %v", suffix, v, metric)
				}
			}
		}
	}
}

func TestInvocationLogsAdmission(t *testing.T) {
	logs := &lambda.InvocationLogs{MemorySizeMB: 128, MaxMemoryUsedMB: 64}
	for _, mem := range []lambda.InvocationLogs{{MemorySizeMB: 128}, {MaxMemoryUsedMB: 1}, {MemorySizeMB: 127, MaxMemoryUsedMB: 64}, {MemorySizeMB: 10241, MaxMemoryUsedMB: 64}, {MemorySizeMB: 128, MaxMemoryUsedMB: 129}} {
		if _, err := lambda.Build(&lambda.Config{Functions: []lambda.Function{{Name: "a", Logs: &mem}}}, fx()); err == nil {
			t.Fatalf("accepted memory %+v", mem)
		}
	}
	for _, functions := range [][]lambda.Function{
		{{Name: "a", InvocationsPerMin: 15001, Logs: logs}},
		{{Name: "a", InvocationsPerMin: 151, Load: "business", Logs: logs}},
		{{Name: "a", InvocationsPerMin: 15000, StreamBatchesPerMin: 0.5, Logs: logs}},
		{{Name: "a", InvocationsPerMin: 8000, Logs: logs}, {Name: "b", InvocationsPerMin: 8000, Logs: logs}},
		{{Name: "a", Resource: "fn-conc", Logs: logs}, {Name: "b", InvocationsPerMin: 2000, Logs: logs}},
	} {
		if _, err := lambda.Build(boundConfig(functions...), fx()); err == nil || !strings.Contains(err.Error(), "line budget") {
			t.Fatalf("expected budget refusal for %+v, got %v", functions, err)
		}
	}
	loadFunction(t, "    invocations_per_min: 15000\n    logs: {memory_size_mb: 128, max_memory_used_mb: 64}\n")
}

// The 120 ms dependency takes at least 12 ms to fail, even when the holder
// does no work before the call. The completed path always takes 900 ms.
func TestInvocationLogsFailedHold(t *testing.T) {
	config := func(slots int, preCall float64) *lambda.Config {
		set := causalSet()
		r := &set.Envs[0].Resources[1]
		r.Size = slots
		r.FailedHoldMS = &preCall
		cfg := &lambda.Config{Functions: []lambda.Function{{Name: "worker", Resource: "fn-conc", Logs: &lambda.InvocationLogs{MemorySizeMB: 256, MaxMemoryUsedMB: 87}}}}
		cfg.UseResources(set)
		return cfg
	}
	// At 100x live volume the offered 1,000 rps can fill every slot.
	// For 20 slots, anything under 80 ms exceeds 15,000 invocations/min.
	for _, ms := range []float64{0, 67} {
		if _, err := lambda.Build(config(20, ms), fx()); err == nil || !strings.Contains(err.Error(), "line budget") {
			t.Errorf("unsafe failed_hold_ms=%g accepted at load, want line budget error, got %v", ms, err)
		}
	}
	build(t, config(20, 68))
	build(t, config(3, 0))
	// If failures take 912 ms, the 900 ms healthy path determines the peak.
	if _, err := lambda.Build(config(226, 900), fx()); err == nil || !strings.Contains(err.Error(), "line budget") {
		t.Errorf("healthy path exceeds line budget, got %v", err)
	}
	c := build(t, config(20, 900))
	logs := loki.New("", "", "", true)
	logs.Capture = true
	metrics := &capture{}
	engine := shape.New("UTC", []string{"dependency_unavailable@2026-10-24T09:00/30m#0.25@dep"})
	if err := c.Tick(t.Context(), time.Date(2026, 10, 24, 9, 5, 0, 0, time.UTC), &core.World{Metrics: metrics, Logs: logs, Shape: engine}); err != nil {
		t.Fatal(err)
	}
	// 10 rps for one minute. A quarter fail after the longer hold.
	counts := map[string]int{}
	for _, stream := range logs.Captured() {
		for _, line := range stream.Lines {
			if strings.HasPrefix(line.Body, "REPORT ") {
				fields := strings.Fields(line.Body)
				if len(fields) < 5 {
					t.Fatal(line.Body)
				}
				counts[fields[4]]++
			}
		}
	}
	if !maps.Equal(counts, map[string]int{"900.00": 450, "912.00": 150}) || value(metrics.batch, "aws_lambda_duration_sum") != 450*900+150*912 {
		t.Fatalf("wrong completed and failed holds: reports %v, metrics %v", counts, seriesByName(metrics, "worker"))
	}
}
