// SPDX-License-Identifier: AGPL-3.0-only

// Package intuneanalytics owns the graph2otel intune-analytics family.
package intuneanalytics

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the intune-analytics family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant intune-analytics family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "intune.endpoint_analytics", Transport: common.TransportGraph, Interval: 1 * time.Hour,
	}), nil
}
