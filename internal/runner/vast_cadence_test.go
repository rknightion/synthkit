// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func TestVASTLatencyScrapeCadence(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/vast.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, override string
		interval       time.Duration
	}{
		{"default", "", time.Minute},
		{"high_dpm", "high_dpm: {metric_interval: 10s}\n", 10 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := Catalog()
			res, err := blueprint.Load([]byte(tc.override+string(data)), reg)
			if err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				const masterTick = 5 * time.Second
				capture := &coretest.MetricCapture{}
				r := New(Sinks{Metrics: capture}, reg, Options{MasterTick: masterTick, SendShards: 1})
				if err := r.AddBlueprint(res); err != nil {
					t.Fatal(err)
				}
				healthy := control.State{VolumeMultiplier: 1}
				r.ApplyControl(healthy)
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- r.Run(ctx) }()
				defer func() {
					cancel()
					if err := <-done; !errors.Is(err, context.Canceled) {
						t.Errorf("runner shutdown = %v, want context cancellation", err)
					}
				}()

				// Let the scheduler choose the first scrape phase. Both arms
				// measure identical elapsed windows from their first sample.
				var first time.Time
				synctest.Sleep(time.Nanosecond)
				for range tc.interval / masterTick {
					synctest.Sleep(masterTick)
					if err := r.Flush(ctx); err != nil {
						t.Fatal(err)
					}
					if rows := capture.Find("vast_cluster_online"); len(rows) > 0 {
						first = rows[0].T
						break
					}
				}
				if first.IsZero() {
					t.Fatalf("no first VAST scrape within %s", tc.interval)
				}

				synctest.Sleep(time.Minute)
				r.ApplyControl(control.State{
					VolumeMultiplier: 1,
					Failures: map[string]control.FailureSetting{
						"gpu_storage_latency": {Enabled: true, Intensity: 1, Scope: "storage:storage-a"},
					},
				})
				synctest.Sleep(time.Minute)
				r.ApplyControl(healthy)
				synctest.Sleep(time.Minute)
				if err := r.Flush(ctx); err != nil {
					t.Fatal(err)
				}
				checkVASTLatencyWindows(t, capture, first, tc.interval)
			})
		})
	}
}

func checkVASTLatencyWindows(t *testing.T, capture *coretest.MetricCapture, first time.Time, interval time.Duration) {
	t.Helper()
	// Operation rates come from signals/vast.md. The expected means are in
	// synthetic raw units, with a tenfold storm per docs/ai-factory/vast.md.
	families := []struct {
		name          string
		rate, healthy float64
		protocols     []string
	}{
		{"vast_cluster_metrics_ProtoMetrics_read_latency", 800, 200, []string{"NFSCommon", "ProtoAll"}},
		{"vast_cluster_metrics_ProtoMetrics_write_latency", 200, 400, []string{"NFSCommon", "ProtoAll"}},
		{"vast_view_metrics_ViewMetrics_read_md_latency", 80, 100, []string{""}},
		{"vast_view_metrics_ViewMetrics_write_md_latency", 20, 200, []string{""}},
	}
	scrapesPerMinute := int(time.Minute / interval)
	for _, family := range families {
		minuteCount := family.rate * time.Minute.Seconds()
		for _, cluster := range []string{"storage-a", "storage-b"} {
			for _, protocol := range family.protocols {
				series := func(suffix string) []promrw.Series {
					t.Helper()
					rows := slices.DeleteFunc(capture.Find(family.name+suffix), func(row promrw.Series) bool {
						return row.Labels["cluster"] != cluster || row.Labels["proto_name"] != protocol
					})
					slices.SortFunc(rows, func(a, b promrw.Series) int { return a.T.Compare(b.T) })
					if want := 1 + 3*scrapesPerMinute; len(rows) != want {
						t.Fatalf("%s%s %s/%s: got %d samples, want %d", family.name, suffix, cluster, protocol, len(rows), want)
					}
					for i, row := range rows {
						if want := first.Add(time.Duration(i) * interval); !row.T.Equal(want) {
							t.Fatalf("%s%s %s/%s: scrape %d at %v, want %v", family.name, suffix, cluster, protocol, i, row.T, want)
						}
					}
					return rows
				}
				count, sum := series("_count"), series("_sum")
				if count[0].Value != minuteCount || sum[0].Value != minuteCount*family.healthy {
					t.Fatalf("first %s %s/%s: count=%.0f sum=%.0f, want count=%.0f sum=%.0f",
						family.name, cluster, protocol, count[0].Value, sum[0].Value, minuteCount, minuteCount*family.healthy)
				}
				for i, window := range []string{"healthy", "storm", "recovered"} {
					mean := family.healthy
					if window == "storm" && cluster == "storage-a" {
						mean *= 10
					}
					start, end := i*scrapesPerMinute, (i+1)*scrapesPerMinute
					deltaCount := count[end].Value - count[start].Value
					deltaSum := sum[end].Value - sum[start].Value
					if deltaCount != minuteCount || deltaSum != minuteCount*mean {
						t.Errorf("%s %s %s/%s: minute delta count=%.0f sum=%.0f, want count=%.0f sum=%.0f",
							window, family.name, cluster, protocol, deltaCount, deltaSum, minuteCount, minuteCount*mean)
					}
					for j := start + 1; j <= end; j++ {
						countStep := count[j].Value - count[j-1].Value
						sumStep := sum[j].Value - sum[j-1].Value
						if countStep < 0 || sumStep != countStep*mean {
							t.Errorf("%s %s %s/%s: inconsistent cumulative re-scrape at %v, count increased by %v, sum by %v",
								window, family.name, cluster, protocol, count[j].T, countStep, sumStep)
						}
					}
				}
			}
		}
	}
}
