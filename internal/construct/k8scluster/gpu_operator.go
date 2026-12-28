// SPDX-License-Identifier: AGPL-3.0-only

package k8scluster

import (
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/state"
)

type gpuKSM struct {
	operands      map[string]bool
	requests      map[string]int
	driverCrashes map[string]bool
}

// gpuKSMView limits operand pods to KSM. Generic pod log templates do not
// establish an NVIDIA log contract.
func (c *Construct) gpuKSMView(cl *fixture.Cluster, w *core.World, now time.Time) (*fixture.Cluster, gpuKSM) {
	if len(c.gpuNodes) == 0 {
		return cl, gpuKSM{}
	}
	snapshot := fixture.GPUAllocationPlan(cl.GPU, now, w.Shape.Eval)
	view := fixture.GPUClusterView(cl, snapshot)
	view.SubstrateWorkloads = append(view.SubstrateWorkloads, c.operands...)
	g := gpuKSM{operands: make(map[string]bool), requests: make(map[string]int), driverCrashes: make(map[string]bool)}
	for _, operand := range c.operands {
		g.operands[operand.Name] = true
	}
	for _, scheduler := range cl.GPU.Schedulers {
		for _, workload := range scheduler.Workloads {
			for _, worker := range workload.Workers {
				g.requests[worker.Key] = len(worker.GPUKeys)
			}
		}
	}
	unavailable := make(map[string]bool)
	for _, a := range snapshot.Allocations {
		if a.State == "unavailable" {
			unavailable[a.GPUKey] = true
		}
	}
	crashed := make(map[string]bool)
	for _, fault := range snapshot.Faults {
		if fault.Mode == "gpu_operand_unavailable" {
			crashed[fault.Target] = true
		}
	}
	for _, n := range c.gpuNodes {
		host := n.Node.Hostname
		if crashed[n.Key] {
			g.driverCrashes[host] = true
		}
		available := len(n.GPUs)
		for _, gpu := range n.GPUs {
			if unavailable[gpu.Key] {
				available--
			}
		}
		labels := merge(ksmLabels(cl.Name), map[string]string{"node": host, "resource": "nvidia_com_gpu", "unit": "integer"})
		c.st.Set("kube_node_status_capacity", labels, float64(len(n.GPUs)))
		c.st.Set("kube_node_status_allocatable", labels, float64(available))
	}
	return &view, g
}

func (g gpuKSM) replicas(w *fixture.Workload, replicas, nodeCount int) int {
	if w != nil && g.operands[w.Name] {
		return len(w.NodeIdx)
	}
	return substrateReps(w, replicas, nodeCount)
}

func (g gpuKSM) driverStatus(st *state.State, cluster string, wl fixture.Workload) {
	if !g.operands[wl.Name] || wl.Name != "nvidia-driver-daemonset" {
		return
	}
	labels := merge(ksmLabels(cluster), map[string]string{"namespace": wl.Namespace, "daemonset": wl.Name})
	ready := float64(wl.Replicas - len(g.driverCrashes))
	st.Set("kube_daemonset_status_number_ready", labels, ready)
	st.Set("kube_daemonset_status_number_available", labels, ready)
	st.Set("kube_daemonset_status_number_unavailable", labels, float64(len(g.driverCrashes)))
}
