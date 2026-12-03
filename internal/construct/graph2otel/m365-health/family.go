// SPDX-License-Identifier: AGPL-3.0-only

// Package m365health owns the graph2otel m365-health family.
package m365health

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the m365-health family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant m365-health family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "m365.servicehealth", Transport: common.TransportGraph, Interval: 15 * time.Minute,
	}), nil
}
