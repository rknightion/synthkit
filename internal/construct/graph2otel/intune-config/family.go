// SPDX-License-Identifier: AGPL-3.0-only

// Package intuneconfig owns the graph2otel intune-config family.
package intuneconfig

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the intune-config family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant intune-config family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "intune.detected_apps", Transport: common.TransportGraph, Interval: 1 * time.Hour,
	}), nil
}
