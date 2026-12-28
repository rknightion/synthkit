// SPDX-License-Identifier: AGPL-3.0-only

// Package entrarisk owns the graph2otel entra-risk family.
package entrarisk

import (
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
)

// Config gates the entra-risk family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build projects users and cases for a standalone tenant.
func (c Config) Build() (common.Family, error) {
	return c.BuildWithInventory(nil)
}

// BuildWithInventory also projects principal and agent risk from the runner's
// shared application census when supplied.
func (c Config) BuildWithInventory(inventory *directoryfacts.ApplicationInventory) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	return NewProjection(inventory)
}
