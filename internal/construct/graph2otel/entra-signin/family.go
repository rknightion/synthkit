// SPDX-License-Identifier: AGPL-3.0-only

// Package entrasignin owns the graph2otel entra-signin family.
package entrasignin

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the entra-signin family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant entra-signin family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "entra.signins.interactive", Transport: common.TransportGraph, Interval: 5 * time.Minute,
	}), nil
}

// BuildProjection opts into the sign-in and Graph activity projection.
func (c Config) BuildProjection() (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	return NewProjection(), nil
}
