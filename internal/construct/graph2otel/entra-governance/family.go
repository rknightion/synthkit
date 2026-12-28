// SPDX-License-Identifier: AGPL-3.0-only

// Package entragovernance owns the graph2otel entra-governance family.
package entragovernance

import (
	"fmt"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
)

// Config gates the entra-governance family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns a standalone projection with only user memberships.
func (c Config) Build() (common.Family, error) {
	return c.BuildWithInventory(nil)
}

// BuildWithInventory includes a standing Security Reader from the tenant's
// ordinary service principals. A nil inventory selects the standalone model.
func (c Config) BuildWithInventory(inventory *directoryfacts.ApplicationInventory) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	if inventory == nil {
		return NewProjection(), nil
	}
	if len(inventory.Applications) == 0 {
		return common.Family{}, fmt.Errorf("standing Security Reader requires an ordinary application")
	}
	// Model one read-only reporting integration. The shared census puts the
	// reporting service second. A single-app census uses its only principal.
	// This is a synthetic membership, independent of application ownership.
	pair := inventory.Applications[min(1, len(inventory.Applications)-1)]
	return NewProjectionWithStandingPrincipal(*inventory, StandingPrincipalFact{
		RoleName: "Security Reader", PrincipalID: pair.Principal.ObjectID,
	})
}
