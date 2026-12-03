// SPDX-License-Identifier: AGPL-3.0-only

// Package defenderdeviceactivity owns the graph2otel defender-device-activity family.
package defenderdeviceactivity

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the defender-device-activity family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant defender-device-activity family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "defender.device_process", Transport: common.TransportBlob, Interval: 15 * time.Minute,
	}), nil
}
