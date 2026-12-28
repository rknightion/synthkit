// SPDX-License-Identifier: AGPL-3.0-only

package k8scluster_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/rknightion/synthkit/internal/core/coretest"
)

func TestGPUOperatorWithoutPool(t *testing.T) {
	render := func(enabled bool) []string {
		cl := coretest.Cluster()
		mc := &coretest.MetricCapture{}
		w := coretest.World(mc, &coretest.LogCapture{}, nil)
		if enabled {
			cl.Addons = append(cl.Addons, "gpu_operator")
		}
		tickWorld(t, buildConstruct(t, cl), w)
		var inventory []string
		for _, row := range mc.All() {
			inventory = append(inventory, fmt.Sprint(row.Name, row.Labels, row.Value, row.Kind))
		}
		slices.Sort(inventory)
		return inventory
	}
	before, after := render(false), render(true)
	if len(before) == 0 || !slices.Equal(before, after) {
		t.Fatalf("CPU-only inventory changed (%d to %d rows)", len(before), len(after))
	}
}
