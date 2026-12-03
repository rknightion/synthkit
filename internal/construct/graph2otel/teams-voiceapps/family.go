// SPDX-License-Identifier: AGPL-3.0-only

// Package teamsvoiceapps owns the graph2otel teams-voiceapps family.
package teamsvoiceapps

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the teams-voiceapps family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant teams-voiceapps family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "teams.voice_apps", Transport: common.TransportVAAC, Interval: 5 * time.Minute,
	}), nil
}
