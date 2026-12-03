// SPDX-License-Identifier: AGPL-3.0-only

// Package entrapolicy owns the graph2otel entra-policy family.
package entrapolicy

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the entra-policy family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant entra-policy family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "entra.conditional_access", Transport: common.TransportGraph, Interval: 15 * time.Minute,
	}), nil
}
