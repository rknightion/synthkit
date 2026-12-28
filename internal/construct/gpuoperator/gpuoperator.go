// SPDX-License-Identifier: AGPL-3.0-only

// Package gpuoperator renders NVIDIA GPU Operator controller gauges.
package gpuoperator

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

const kind = "gpu_operator"

// Registration exposes controller metrics and the shared GPU faults
// for a cluster add-on. KSM owns the node, worker and operand series.
func Registration() core.ConstructReg {
	return core.ConstructReg{
		Kind:         kind,
		Scope:        core.ScopeSubstrate,
		Doc:          "NVIDIA GPU Operator controller and GPU-bound Kubernetes operands",
		NewConfig:    func() any { return &Config{} },
		Build:        newGPUOperator,
		FailureModes: fixture.GPUFailureModes(kind),
	}
}

// Config has no overrides. The cluster binding selects its pools.
type Config struct{}

type operator struct {
	cluster string
	nodes   []*fixture.GPUNode
}

func newGPUOperator(_ any, fx *fixture.Set) (core.Construct, error) {
	if fx == nil || fx.Cluster == nil || !slices.Contains(fx.Cluster.Addons, kind) {
		return nil, fmt.Errorf("gpu_operator requires cluster.addons")
	}
	nodes := fx.GPU.Nodes()
	var driver string
	for _, node := range nodes {
		if node.KubernetesCluster != fx.Cluster.Name || node.Operating.Constraints == nil {
			return nil, fmt.Errorf("gpu_operator requires cluster-bound nodes with operating.constraints")
		}
		if driver != "" && driver != node.Operating.Constraints.DriverVersion {
			return nil, fmt.Errorf("gpu_operator requires a common driver profile")
		}
		driver = node.Operating.Constraints.DriverVersion
	}
	if len(nodes) > 0 {
		if err := fixture.RequireGPUFaultProfile(fx.GPU, driver); err != nil {
			return nil, fmt.Errorf("gpu_operator: %w", err)
		}
	}
	return &operator{cluster: fx.Cluster.Name, nodes: nodes}, nil
}

func (*operator) Kind() string                { return kind }
func (*operator) Signals() []core.SignalClass { return []core.SignalClass{core.Metrics} }
func (*operator) Interval() time.Duration     { return time.Minute }

func (op *operator) Tick(ctx context.Context, now time.Time, w *core.World) error {
	if w == nil || w.Metrics == nil || len(op.nodes) == 0 {
		return nil
	}
	status := 1.0
	for _, n := range op.nodes {
		if active, intensity := w.Shape.Eval(now, "gpu_operand_unavailable", n.Key); active && intensity > 0 {
			status = 0
			break
		}
	}
	labels := map[string]string{"cluster": op.cluster, "k8s_cluster_name": op.cluster}
	return w.Metrics.Write(ctx, []promrw.Series{
		{Name: "gpu_operator_gpu_nodes_total", Labels: labels, Kind: promrw.KindGauge, T: now, Value: float64(len(op.nodes))},
		{Name: "gpu_operator_reconciliation_status", Labels: labels, Kind: promrw.KindGauge, T: now, Value: status},
	})
}
