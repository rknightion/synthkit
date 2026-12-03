// SPDX-License-Identifier: AGPL-3.0-only

// Package mdca owns the graph2otel mdca family.
package mdca

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the mdca family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant mdca family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "mdca.cloud_discovery", Transport: common.TransportGraph, Interval: 1 * time.Hour,
	}), nil
}
