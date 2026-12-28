// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"fmt"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
)

// Construct the read-only census once per admitted tenant, outside the
// individual builders. Sign-in alone needs only the world supplied at tick time.
func bindGraph2otelEntra(c *graph2otelConfig, world *common.World) (graph2otelAreaBinding, error) {
	var apps directoryfacts.ApplicationInventory
	if c.EntraDirectory.Enabled || c.EntraRisk.Enabled || c.EntraApps.Enabled || c.EntraGovernance.Enabled {
		var err error
		apps, err = directoryfacts.NewApplicationInventory(world)
		if err != nil {
			return graph2otelAreaBinding{}, fmt.Errorf("graph2otel Entra applications: %w", err)
		}
	}
	builders := [...]struct {
		name  string
		build func() (common.Family, error)
	}{
		{string(graphAreaEntraSignin), func() (common.Family, error) {
			return bindGraph2otelRuntimeArea(graphAreaEntraSignin, c.EntraSignin.BuildProjection)
		}},
		{"entra-risk", func() (common.Family, error) { return c.EntraRisk.BuildWithInventory(&apps) }},
		{"entra-directory", func() (common.Family, error) {
			return c.EntraDirectory.BuildWithActivityReport(&apps)
		}},
		{"entra-apps", func() (common.Family, error) { return c.EntraApps.BuildWithInventory(&apps) }},
		{"entra-policy", c.EntraPolicy.Build},
		{"entra-governance", func() (common.Family, error) { return c.EntraGovernance.BuildWithInventory(&apps) }},
	}
	var binding graph2otelAreaBinding
	for _, b := range builders {
		family, err := b.build()
		if err != nil {
			return graph2otelAreaBinding{}, fmt.Errorf("graph2otel %s: %w", b.name, err)
		}
		binding.families = append(binding.families, family)
	}
	return binding, nil
}
