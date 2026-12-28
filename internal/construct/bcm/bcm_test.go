// SPDX-License-Identifier: AGPL-3.0-only

package bcm_test

import (
	"testing"

	"github.com/rknightion/synthkit/internal/construct/bcm"
	"github.com/rknightion/synthkit/internal/fixture"
)

// Rack names in the exporter have no site dimension.
func TestBCMRackIdentityAcrossSites(t *testing.T) {
	top := &fixture.GPUTopology{
		Nodes: []*fixture.GPUNode{{Pool: "a", RackKey: "rack:a/one"}, {Pool: "b", RackKey: "rack:b/one"}},
		Racks: []fixture.GPURack{{Key: "rack:a/one", Name: "one", Cooling: "liquid"}, {Key: "rack:b/one", Name: "one", Cooling: "liquid"}},
	}
	fx := &fixture.Set{GPU: &fixture.GPUSelection{Topology: top, PoolNames: []string{"a"}}}
	cfg := &bcm.Config{HeadNode: "head-a"}
	if _, err := bcm.New(cfg, fx); err != nil {
		t.Fatal(err)
	}
	fx.GPU.PoolNames = []string{"a", "b"}
	if _, err := bcm.New(cfg, fx); err == nil {
		t.Fatal("accepted colliding deviceswithleaks labels")
	}
}
