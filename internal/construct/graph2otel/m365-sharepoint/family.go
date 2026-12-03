// SPDX-License-Identifier: AGPL-3.0-only

// Package m365sharepoint owns the graph2otel m365-sharepoint family.
package m365sharepoint

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the m365-sharepoint family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant m365-sharepoint family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "m365.sharepoint_settings", Transport: common.TransportGraph, Interval: 1 * time.Hour,
	}), nil
}
