// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"fmt"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
)

func bindGraph2otelEntra(c *graph2otelConfig, apps *directoryfacts.ApplicationInventory) (graph2otelAreaBinding, error) {
	builders := [...]struct {
		name  string
		build func() (common.Family, error)
	}{
		{string(graphAreaEntraSignin), func() (common.Family, error) {
			return bindGraph2otelRuntimeArea(graphAreaEntraSignin, c.EntraSignin.BuildProjection)
		}},
		{"entra-risk", c.EntraRisk.Build},
		{"entra-directory", func() (common.Family, error) {
			return c.EntraDirectory.BuildWithActivityReport(apps)
		}},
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
