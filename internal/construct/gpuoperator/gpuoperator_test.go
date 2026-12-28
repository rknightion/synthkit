// SPDX-License-Identifier: AGPL-3.0-only

package gpuoperator_test

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/gpuoperator"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/fixture"
)

func TestGPUOperatorAdmission(t *testing.T) {
	reg := gpuoperator.Registration()
	cl := &fixture.Cluster{Name: "compute", Addons: []string{"gpu_operator"}}
	fx := &fixture.Set{Cluster: cl}
	op, err := reg.Build(reg.NewConfig(), fx)
	if err != nil {
		t.Fatal(err)
	}
	mc := &coretest.MetricCapture{}
	if err := op.Tick(t.Context(), time.Unix(0, 0), coretest.World(mc, nil, nil)); err != nil {
		t.Fatal(err)
	}
	if len(mc.All()) != 0 {
		t.Fatal("emitted controller metrics without a bound pool")
	}
	fx.GPU = &fixture.GPUSelection{PoolNames: []string{"pool"}, Topology: &fixture.GPUTopology{Nodes: []*fixture.GPUNode{{Pool: "pool", KubernetesCluster: "compute"}}}}
	if _, err := reg.Build(reg.NewConfig(), fx); err == nil {
		t.Fatal("accepted GPU node without operating constraints")
	}
}
