// SPDX-License-Identifier: AGPL-3.0-only

// Package teamscalls owns the graph2otel teams-calls family.
package teamscalls

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the teams-calls family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant teams-calls family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "teams.call_records", Transport: common.TransportGraph, Interval: 5 * time.Minute,
	}), nil
}
