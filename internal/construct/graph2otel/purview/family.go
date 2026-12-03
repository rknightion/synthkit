// SPDX-License-Identifier: AGPL-3.0-only

// Package purview owns the graph2otel purview family.
package purview

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the purview family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant purview family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "purview.dlp_policies", Transport: common.TransportGraph, Interval: 1 * time.Hour,
	}), nil
}
