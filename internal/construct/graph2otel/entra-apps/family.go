// SPDX-License-Identifier: AGPL-3.0-only

// Package entraapps owns the graph2otel entra-apps family.
package entraapps

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the entra-apps family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant entra-apps family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "entra.app_ownership", Transport: common.TransportGraph, Interval: 6 * time.Hour,
	}), nil
}
