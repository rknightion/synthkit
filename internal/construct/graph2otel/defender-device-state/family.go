// SPDX-License-Identifier: AGPL-3.0-only

// Package defenderdevicestate owns the graph2otel defender-device-state family.
package defenderdevicestate

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the defender-device-state family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant defender-device-state family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "defender.device_network", Transport: common.TransportBlob, Interval: 15 * time.Minute,
	}), nil
}
