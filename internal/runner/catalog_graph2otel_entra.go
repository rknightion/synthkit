// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"fmt"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Sign-in uses the exporter's admitted world at tick time. The held families
// retain their interval registrations and do not build an application census.
func bindGraph2otelEntra(c *graph2otelConfig, _ *common.World) (graph2otelAreaBinding, error) {
	builders := [...]struct {
		name  string
		build func() (common.Family, error)
	}{
		{string(graphAreaEntraSignin), func() (common.Family, error) {
			return bindGraph2otelRuntimeArea(graphAreaEntraSignin, c.EntraSignin.BuildProjection)
		}},
		{"entra-risk", c.EntraRisk.Build},
		{"entra-directory", c.EntraDirectory.Build},
		{"entra-apps", c.EntraApps.Build},
		{"entra-policy", c.EntraPolicy.Build},
		{"entra-governance", c.EntraGovernance.Build},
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
