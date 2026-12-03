// SPDX-License-Identifier: AGPL-3.0-only

// Package entradirectory owns the graph2otel entra-directory family.
package entradirectory

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the entra-directory family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant entra-directory family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "entra.organization", Transport: common.TransportGraph, Interval: 15 * time.Minute,
	}), nil
}
