// SPDX-License-Identifier: AGPL-3.0-only

// Package exchangetrace owns the graph2otel exchange-trace family.
package exchangetrace

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the exchange-trace family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant exchange-trace family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "m365.message_trace", Transport: common.TransportExchangeOnline, Interval: 10 * time.Minute,
	}), nil
}
