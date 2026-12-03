// SPDX-License-Identifier: AGPL-3.0-only

// Package intunedevices owns the graph2otel intune-devices family.
package intunedevices

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the intune-devices family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant intune-devices family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "intune.devices", Transport: common.TransportGraph, Interval: 1 * time.Hour,
	}), nil
}
