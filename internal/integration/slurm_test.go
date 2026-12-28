// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"context"
	"maps"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func slurmFixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../e2e/fixtures/slurm.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSlurmLoaderSelection(t *testing.T) {
	raw := slurmFixture(t)
	reg := runner.Catalog()
	for _, tc := range []struct{ from, to, want string }{
		{"kind: slurm", "kind: runai", "must have kind slurm"},
		{"gpu_schedulers: [scheduler-a]", "gpu_pools: [pool-a]", "exactly one gpu_schedulers"},
		{"gpu_schedulers: [scheduler-a]", "gpu_schedulers: [scheduler-a]\n    gpu_pools: [pool-a]", "no other selectors"},
		{"partition: batch", "partition: ' '", "empty partition"},
	} {
		if _, err := blueprint.Load([]byte(strings.Replace(raw, tc.from, tc.to, 1)), reg); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want %q, got %v", tc.to, tc.want, err)
		}
	}
	absent, _, _ := strings.Cut(raw, "integrations:")
	res, err := blueprint.Load([]byte(absent), reg)
	if err != nil {
		t.Fatal(err)
	}
	for _, ci := range res.Constructs {
		if ci.Kind == "slurm" {
			t.Fatal("scheduler declaration enabled telemetry without integration")
		}
	}
}

func TestSlurmRunnerRecoveryAndJobIDBoundary(t *testing.T) {
	reg := runner.Catalog()
	res, err := blueprint.Load([]byte(slurmFixture(t)), reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
		t.Fatal(err)
	}
	metrics, logs := &coretest.MetricCapture{}, &coretest.LogCapture{}
	r := runner.New(runner.Sinks{Metrics: metrics, Logs: logs}, reg, runner.Options{SendShards: 1})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	// Anchor on the shared plan's pending minute. The next eight minutes hold one node.
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for range 10 {
		if fixture.GPUAllocationPlan(res.GPU, at, nil).Workloads[0].Phase == "pending" {
			break
		}
		at = at.Add(time.Minute)
	}
	target := map[string]string{"job": "slurmctld", "instance": "scheduler-a"}
	for _, step := range []struct {
		minute                                                int
		mode, scope                                           string
		running, pending, failed, preempted, completed, drain float64
	}{
		{0, "", "", 0, 1, 0, 0, 0, 0},
		{1, "", "", 1, 0, 0, 0, 0, 0},
		{2, "gpu_node_drain", "node:compute-0000", 0, 0, 1, 0, 0, 1},
		{3, "", "", 1, 0, 0, 0, 0, 0},
		{4, "gpu_quota_exhaustion", "project:scheduler-a/research", 0, 1, 0, 0, 0, 0},
		{5, "gpu_preemption_storm", "scheduler:scheduler-a", 0, 0, 0, 1, 0, 0},
		{6, "", "", 1, 0, 0, 0, 0, 0},
		{9, "", "", 0, 0, 0, 0, 1, 0},
		{19, "", "", 0, 0, 0, 0, 1, 0},
	} {
		state := control.State{VolumeMultiplier: 1}
		if step.mode != "" {
			state.Failures = map[string]control.FailureSetting{step.mode: {Enabled: true, Scope: step.scope, Intensity: 1}}
		}
		r.ApplyControl(state)
		now := at.Add(time.Duration(step.minute) * time.Minute)
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		want := map[string]float64{
			"slurm_nodes":                        2,
			"slurm_nodes_idle":                   2 - step.running - step.drain,
			"slurm_nodes_alloc":                  step.running,
			"slurm_nodes_mixed":                  0,
			"slurm_nodes_drain":                  step.drain,
			"slurm_jobs":                         1,
			"slurm_jobs_running":                 step.running,
			"slurm_jobs_pending":                 step.pending,
			"slurm_jobs_failed":                  step.failed,
			"slurm_jobs_completed":               step.completed,
			"slurm_jobs_preempted":               step.preempted,
			"slurm_sdiag_jobs_running":           step.running,
			"slurm_sdiag_jobs_pending":           step.pending,
			"slurm_schedule_queue_len":           step.pending,
			"slurm_partitions":                   2,
			"slurm_partition_jobs/batch":         1,
			"slurm_partition_jobs_running/batch": step.running,
			"slurm_partition_jobs_pending/batch": step.pending,
			"slurm_partition_jobs/debug":         0,
			"slurm_partition_jobs_running/debug": 0,
			"slurm_partition_jobs_pending/debug": 0,
		}
		for _, s := range metrics.All() {
			if !s.T.Equal(now) {
				continue
			}
			key := s.Name
			labels := maps.Clone(target)
			if strings.HasPrefix(key, "slurm_partition_") {
				labels["partition"] = s.Labels["partition"]
				key += "/" + s.Labels["partition"]
			}
			value, exists := want[key]
			if !exists || s.Kind != promrw.KindGauge || s.Value != value || !maps.Equal(labels, s.Labels) {
				t.Fatalf("minute %d: unexpected gauge %+v, want %s %v = %v", step.minute, s, key, labels, value)
			}
			delete(want, key)
		}
		if len(want) > 0 {
			t.Fatalf("minute %d: missing %v", step.minute, want)
		}
	}
	if len(logs.Streams) != 2 {
		t.Fatalf("want two completion streams, got %+v", logs.Streams)
	}
	pattern := regexp.MustCompile(`^_job_complete: JobId=[1-9][0-9]* done$`)
	for i, stream := range logs.Streams {
		if !maps.Equal(stream.Labels, target) || len(stream.Lines) != 1 {
			t.Fatalf("unexpected controller stream %+v", stream)
		}
		line := stream.Lines[0]
		if !line.T.Equal(at.Add(time.Duration(9+i*10)*time.Minute)) || !pattern.MatchString(line.Body) || len(line.Meta) != 0 {
			t.Fatalf("unexpected completion %+v", line)
		}
	}
	if logs.Streams[0].Lines[0].Body == logs.Streams[1].Lines[0].Body {
		t.Fatal("job ID reused across cycles")
	}
}
