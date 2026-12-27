// SPDX-License-Identifier: AGPL-3.0-only

// Package mdca owns the graph2otel mdca family.
package mdca

import common "github.com/rknightion/synthkit/internal/fixture/graph2otel"

// Config gates the mdca family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant mdca family.
func (c Config) Build(tenantID string) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	return NewPassiveProjection(tenantID)
}
