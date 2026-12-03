// SPDX-License-Identifier: AGPL-3.0-only

// Package teamspstn owns the graph2otel teams-pstn family.
package teamspstn

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the teams-pstn family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant teams-pstn family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "teams.pstn_calls", Transport: common.TransportGraph, Interval: 5 * time.Minute,
	}), nil
}
