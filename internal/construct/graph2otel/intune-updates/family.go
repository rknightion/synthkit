// SPDX-License-Identifier: AGPL-3.0-only

// Package intuneupdates owns the graph2otel intune-updates family.
package intuneupdates

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the intune-updates family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant intune-updates family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "intune.autopilot", Transport: common.TransportGraph, Interval: 30 * time.Minute,
	}), nil
}
