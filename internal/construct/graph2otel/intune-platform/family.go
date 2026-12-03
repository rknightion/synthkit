// SPDX-License-Identifier: AGPL-3.0-only

// Package intuneplatform owns the graph2otel intune-platform family.
package intuneplatform

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the intune-platform family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant intune-platform family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "intune.connectors", Transport: common.TransportGraph, Interval: 15 * time.Minute,
	}), nil
}
