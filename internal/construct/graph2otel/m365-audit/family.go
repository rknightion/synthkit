// SPDX-License-Identifier: AGPL-3.0-only

// Package m365audit owns the graph2otel m365-audit family.
package m365audit

import common "github.com/rknightion/synthkit/internal/fixture/graph2otel"

// Config gates the m365-audit family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
	// Transport selects one audit feed, audit_query (default) or o365_activity.
	Transport common.Transport `yaml:"transport,omitempty"`
}

// Build returns the per-tenant m365-audit family.
func (c Config) Build() (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	return NewProjection(c.Transport)
}
