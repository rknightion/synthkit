// SPDX-License-Identifier: AGPL-3.0-only

// Package entragovernance owns the graph2otel entra-governance family.
package entragovernance

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the entra-governance family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant entra-governance family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "entra.secure_score", Transport: common.TransportGraph, Interval: 1 * time.Hour,
	}), nil
}
