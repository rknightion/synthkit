// SPDX-License-Identifier: AGPL-3.0-only

// Package runai projects the shared GPU allocation onto Run:ai v2.17 metrics.
package runai

import (
	"context"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

// Config adds queue labels to one scheduler selected by gpu_schedulers.
type Config struct {
	Queues []Queue `yaml:"queues"` // One entry per project in the selected single-pool scheduler.
}

// Queue carries the quota label values supplied by the operator.
type Queue struct {
	Project     string `yaml:"project"`      // Existing project name, also used as queue_name.
	CPUQuota    string `yaml:"cpu_quota"`    // CPU limit as displayed by the exporter.
	MemoryQuota string `yaml:"memory_quota"` // Memory limit as displayed by the exporter.
}

type scheduler struct {
	selection *fixture.GPUSelection
	plan      fixture.GPUSchedulerPlan
	cluster   string
	queues    map[string]Queue
	waits     map[string]wait
}

type wait struct {
	execution  string
	lastBucket int64
	delayed    int64
}

// New binds the entire scheduler so project quotas cannot be counted across partial selections.
func New(raw any, fx *fixture.Set) (core.Construct, error) {
	cfg, ok := raw.(*Config)
	if !ok || cfg == nil || fx == nil || fx.GPU == nil || fx.GPU.Topology == nil {
		return nil, fmt.Errorf("runai: config and GPU selection required")
	}
	sel := fx.GPU
	if len(sel.SchedulerNames) != 1 || len(sel.PoolNames)+len(sel.StorageClusterNames)+len(sel.FabricNames) != 0 {
		return nil, fmt.Errorf("runai: select exactly one gpu_schedulers entry and no other selector")
	}
	c := &scheduler{selection: sel, queues: map[string]Queue{}, waits: map[string]wait{}}
	for _, plan := range sel.Topology.Schedulers {
		if plan.Name == sel.SchedulerNames[0] {
			c.plan = plan
			break
		}
	}
	if c.plan.Kind != "runai" || len(c.plan.PoolNames) != 1 || len(c.plan.Projects) == 0 {
		return nil, fmt.Errorf("runai: expected a runai scheduler with one pool and at least one project")
	}
	nodes := sel.Nodes()
	if len(nodes) == 0 || nodes[0].Operating.Constraints == nil {
		return nil, fmt.Errorf("runai: missing GPU nodes or driver constraints")
	}
	c.cluster = nodes[0].KubernetesCluster
	driver := nodes[0].Operating.Constraints.DriverVersion
	if err := fixture.RequireGPUFaultProfile(sel, driver); err != nil {
		return nil, fmt.Errorf("runai: %w", err)
	}
	for _, n := range nodes {
		if c.cluster == "" || n.KubernetesCluster != c.cluster || n.Operating.Constraints == nil || n.Operating.Constraints.DriverVersion != driver {
			return nil, fmt.Errorf("runai: one Kubernetes cluster and matching driver constraints required")
		}
	}
	for _, q := range cfg.Queues {
		if strings.TrimSpace(q.CPUQuota) == "" || strings.TrimSpace(q.MemoryQuota) == "" || c.queues[q.Project].Project != "" || q.Project == "" {
			return nil, fmt.Errorf("runai: unique queues with project, cpu_quota and memory_quota required")
		}
		c.queues[q.Project] = q
	}
	if len(c.queues) != len(c.plan.Projects) {
		return nil, fmt.Errorf("runai: expected one queue per project")
	}
	for _, p := range c.plan.Projects {
		if strings.TrimSpace(p.Department) == "" || c.queues[p.Name].Project == "" {
			return nil, fmt.Errorf("runai: project %q requires department and matching queue", p.Name)
		}
	}
	for _, w := range c.plan.Workloads {
		if w.Role != "training" && w.Role != "inference" {
			return nil, fmt.Errorf("runai: unsupported workload type %q", w.Role)
		}
	}
	return c, nil
}

func (*scheduler) Kind() string                { return "runai" }
func (*scheduler) Signals() []core.SignalClass { return []core.SignalClass{core.Metrics} }
func (*scheduler) Interval() time.Duration     { return time.Minute }

func (c *scheduler) Tick(ctx context.Context, now time.Time, world *core.World) error {
	if world == nil || world.Metrics == nil {
		return nil
	}
	var eval fixture.GPUFailureEval
	if world.Shape != nil {
		eval = world.Shape.Eval
	}
	snap := fixture.GPUAllocationPlan(c.selection.Topology, now, eval)
	physical, err := fixture.GPUOperatingPoints(c.selection.Topology, snap)
	if err != nil {
		return err
	}
	alloc := map[string]fixture.GPUAllocation{}
	for _, a := range snap.Allocations {
		alloc[a.GPUKey] = a
	}
	utilization := map[string]float64{}
	for _, p := range physical.GPUs {
		utilization[p.GPUKey] = 100 * p.Utilization
	}
	statuses := map[string]fixture.GPUWorkloadStatus{}
	for _, st := range snap.Workloads {
		statuses[st.WorkloadKey] = st
	}

	var out []promrw.Series
	add := func(name string, value float64, labels map[string]string) {
		labels["clusterId"] = c.cluster
		out = append(out, promrw.Series{Name: name, Value: value, Labels: labels, Kind: promrw.KindGauge, T: now})
	}
	for _, n := range c.selection.Nodes() {
		for _, g := range n.GPUs {
			a := alloc[g.Key]
			labels := map[string]string{"node": n.Node.Hostname, "gpu": strconv.Itoa(g.Minor)}
			held := 0.0
			if a.State == "held" {
				held = 1
				pod := podLabels(c.cluster, a.Pod)
				pod["gpu"] = labels["gpu"]
				add("runai_gpu_utilization_per_pod_per_gpu", utilization[g.Key], pod)
			}
			add("runai_allocated_gpu_count_per_gpu", held, labels)
		}
	}
	used := map[string]int{}
	for _, w := range c.plan.Workloads {
		st := statuses[w.Key]
		requested := 0
		for _, worker := range w.Workers {
			requested += len(worker.GPUKeys)
			if st.Phase == "running" {
				add("runai_allocated_gpu_count_per_pod", float64(len(worker.GPUKeys)), podLabels(c.cluster, worker.Pod))
			}
		}
		used[w.Project] += len(st.GPUKeys)
		_, age, end := fixture.GPUWorkloadWindow(c.selection.Topology.Seed, w, snap.Bucket)
		if age >= end {
			continue
		}
		add("runai_requested_gpus_per_workload", float64(requested), map[string]string{"workload_type": w.Role, "workload_id": st.ExecutionID, "workload_name": w.Name, "project": w.Project})
		delay := c.waits[w.Key]
		if delay.execution != st.ExecutionID {
			delay = wait{execution: st.ExecutionID, lastBucket: snap.Bucket - 1}
		}
		if age >= w.PendingFor && snap.Bucket > delay.lastBucket && (st.Phase == "pending" || st.Phase == "preempted" || st.RetryPending) {
			delay.delayed++
		}
		delay.lastBucket = snap.Bucket
		c.waits[w.Key] = delay
		add("runai_wait_time_seconds_per_workload", min(age, w.PendingFor).Seconds()+60*float64(delay.delayed), map[string]string{"workload_id": st.ExecutionID, "workload_name": w.Name})
	}
	for _, p := range c.plan.Projects {
		q := c.queues[p.Name]
		quota := p.EffectiveQuota(snap.Faults)
		labels := map[string]string{"project": p.Name}
		add("runai_project_guaranteed_gpus", float64(quota), labels)
		add("runai_allocated_gpu_count_per_project", float64(used[p.Name]), maps.Clone(labels))
		add("runai_queue_info", 1, map[string]string{"department": p.Department, "nodepool": c.plan.PoolNames[0], "queue_name": p.Name, "memory_quota": q.MemoryQuota, "cpu_quota": q.CPUQuota, "gpu_guaranteed_quota": strconv.Itoa(quota)})
	}
	return world.Metrics.Write(ctx, out)
}

func podLabels(cluster string, p *fixture.PodIdentity) map[string]string {
	return map[string]string{"pod_name": p.Pod, "pod_namespace": p.Namespace, "node": p.Node, "pod_uuid": fixture.PodUID(cluster, p.Namespace, p.Pod)}
}
