// SPDX-License-Identifier: AGPL-3.0-only

// Package teamsnetwork owns the graph2otel teams-network family.
package teamsnetwork

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the teams-network family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant teams-network family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "teams.network_topology", Transport: common.TransportTeamsAdmin, Interval: 1 * time.Hour,
	}), nil
}
