// SPDX-License-Identifier: AGPL-3.0-only

// Package defendertvm owns the graph2otel defender-tvm family.
package defendertvm

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the defender-tvm family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant defender-tvm family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "defender.software_inventory", Transport: common.TransportGraph, Interval: 6 * time.Hour,
	}), nil
}
