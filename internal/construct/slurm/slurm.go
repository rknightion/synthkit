// SPDX-License-Identifier: AGPL-3.0-only

// Package slurm projects GPU allocations as Slurm 25.11 OpenMetrics gauges and controller logs.
package slurm

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/failuremode"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/sink/loki"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

// Config uses only the shared gpu_schedulers selector.
type Config struct{}

// ResolveIntegration rejects ambiguous controller selection during blueprint loading.
func (*Config) ResolveIntegration(fx *fixture.Set) error {
	_, err := selectedScheduler(fx)
	return err
}

func selectedScheduler(fx *fixture.Set) (*fixture.GPUSchedulerPlan, error) {
	if fx == nil || fx.GPU == nil || fx.GPU.Topology == nil {
		return nil, fmt.Errorf("slurm: GPU scheduler required")
	}
	s := fx.GPU
	if len(s.SchedulerNames) != 1 || len(s.PoolNames)+len(s.FabricNames)+len(s.StorageClusterNames) != 0 {
		return nil, fmt.Errorf("slurm: select exactly one gpu_schedulers entry and no other selectors")
	}
	for i := range s.Topology.Schedulers {
		p := &s.Topology.Schedulers[i]
		if p.Name == s.SchedulerNames[0] && p.Kind == "slurm" {
			for _, project := range p.Projects {
				if strings.TrimSpace(project.Partition) == "" {
					return nil, fmt.Errorf("slurm: empty partition for project %q", project.Name)
				}
			}
			return p, nil
		}
	}
	return nil, fmt.Errorf("slurm: scheduler %q must have kind slurm", s.SchedulerNames[0])
}

type controller struct {
	topology          *fixture.GPUTopology
	nodes             []*fixture.GPUNode
	labels            map[string]string
	partitions        []string
	workloadPartition map[string]string
	lastCompletion    time.Time
}

// New binds one controller to its scheduler's projects and physical nodes.
func New(raw any, fx *fixture.Set) (core.Construct, error) {
	if cfg, ok := raw.(*Config); !ok || cfg == nil {
		return nil, fmt.Errorf("slurm: config required")
	}
	p, err := selectedScheduler(fx)
	if err != nil {
		return nil, err
	}
	c := &controller{
		topology: fx.GPU.Topology, nodes: fx.GPU.Nodes(),
		labels:            map[string]string{"job": "slurmctld", "instance": p.Name},
		workloadPartition: map[string]string{},
	}
	projects := map[string]string{}
	for _, project := range p.Projects {
		projects[project.Name] = project.Partition
		c.partitions = append(c.partitions, project.Partition)
	}
	slices.Sort(c.partitions)
	c.partitions = slices.Compact(c.partitions)
	for _, work := range p.Workloads {
		c.workloadPartition[work.Key] = projects[work.Project]
	}
	return c, nil
}

func (*controller) Kind() string                { return "slurm" }
func (*controller) Signals() []core.SignalClass { return []core.SignalClass{core.Metrics, core.Logs} }
func (*controller) Interval() time.Duration     { return time.Minute }

// FailureModes admits only shared faults that change ownership or job state.
func FailureModes() []failuremode.Mode {
	return slices.DeleteFunc(fixture.GPUFailureModes("slurm"), func(m failuremode.Mode) bool {
		switch m.Name {
		case "gpu_node_drain", "gpu_fallen_off_bus", "gpu_quota_exhaustion", "gpu_preemption_storm":
			return false
		}
		return true
	})
}

type jobs struct{ total, running, pending, failed, preempted, completed int }

func (j *jobs) add(phase string) {
	j.total++
	switch phase {
	case "running":
		j.running++
	case "pending":
		j.pending++
	case "failed":
		j.failed++
	case "preempted":
		j.preempted++
	case "completed":
		j.completed++
	}
}

func (c *controller) Tick(ctx context.Context, now time.Time, w *core.World) error {
	var eval fixture.GPUFailureEval
	if w.Shape != nil {
		eval = w.Shape.Eval
	}
	snapshot := fixture.GPUAllocationPlan(c.topology, now, eval)
	byPartition := map[string]jobs{}
	var all jobs
	var lines []loki.Line
	minute := now.Truncate(time.Minute)
	for _, st := range snapshot.Workloads {
		part, selected := c.workloadPartition[st.WorkloadKey]
		if !selected {
			continue
		}
		all.add(st.Phase)
		counts := byPartition[part]
		counts.add(st.Phase)
		byPartition[part] = counts
		if st.Phase == "completed" && !minute.Equal(c.lastCompletion) {
			// The internal execution key is opaque. Slurm's ordinary %pJ uses decimal digits.
			id, _ := strconv.ParseUint(fixture.Sum(st.ExecutionID, "slurm")[:8], 16, 32)
			lines = append(lines, loki.Line{T: now, Body: fmt.Sprintf("_job_complete: JobId=%d done", 1+id%67043328)})
		}
	}
	if w.Metrics != nil {
		if err := w.Metrics.Write(ctx, c.gauges(now, snapshot.Allocations, all, byPartition)); err != nil {
			return err
		}
	}
	if w.Logs != nil && len(lines) > 0 {
		if err := w.Logs.Write(ctx, []loki.Stream{{Labels: maps.Clone(c.labels), Lines: lines}}); err != nil {
			return err
		}
		c.lastCompletion = minute
	}
	return nil
}

func (c *controller) gauges(now time.Time, allocations []fixture.GPUAllocation, all jobs, byPartition map[string]jobs) []promrw.Series {
	state := map[string]string{}
	for _, a := range allocations {
		state[a.GPUKey] = a.State
	}
	var idle, allocated, mixed, drain int
	for _, node := range c.nodes {
		held, unavailable := 0, 0
		for _, gpu := range node.GPUs {
			switch state[gpu.Key] {
			case "held":
				held++
			case "unavailable":
				unavailable++
			}
		}
		if unavailable > 0 {
			drain++
		}
		switch {
		case held == len(node.GPUs):
			allocated++
		case held > 0:
			mixed++
		case unavailable == 0:
			idle++
		}
	}
	var out []promrw.Series
	labels := c.labels
	gauge := func(name string, value int) {
		out = append(out, promrw.Series{Name: name, Labels: maps.Clone(labels), T: now, Value: float64(value), Kind: promrw.KindGauge})
	}
	gauge("slurm_nodes", len(c.nodes))
	gauge("slurm_nodes_idle", idle)
	gauge("slurm_nodes_alloc", allocated)
	gauge("slurm_nodes_mixed", mixed)
	gauge("slurm_nodes_drain", drain)
	gauge("slurm_jobs", all.total)
	gauge("slurm_jobs_running", all.running)
	gauge("slurm_jobs_pending", all.pending)
	gauge("slurm_jobs_preempted", all.preempted)
	gauge("slurm_jobs_failed", all.failed)
	gauge("slurm_jobs_completed", all.completed)
	gauge("slurm_schedule_queue_len", all.pending)
	gauge("slurm_sdiag_jobs_running", all.running)
	gauge("slurm_sdiag_jobs_pending", all.pending)
	gauge("slurm_partitions", len(c.partitions))
	for _, name := range c.partitions {
		labels = maps.Clone(c.labels)
		labels["partition"] = name
		j := byPartition[name]
		gauge("slurm_partition_jobs", j.total)
		gauge("slurm_partition_jobs_running", j.running)
		gauge("slurm_partition_jobs_pending", j.pending)
	}
	return out
}
