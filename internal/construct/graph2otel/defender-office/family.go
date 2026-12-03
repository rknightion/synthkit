// SPDX-License-Identifier: AGPL-3.0-only

// Package defenderoffice owns the graph2otel defender-office family.
package defenderoffice

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the defender-office family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant defender-office family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "defender.quarantine", Transport: common.TransportExchangeOnline, Interval: 15 * time.Minute,
	}), nil
}
