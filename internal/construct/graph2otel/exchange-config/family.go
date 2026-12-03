// SPDX-License-Identifier: AGPL-3.0-only

// Package exchangeconfig owns the graph2otel exchange-config family.
package exchangeconfig

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the exchange-config family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant exchange-config family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "m365.exchange_dkim", Transport: common.TransportExchangeOnline, Interval: 1 * time.Hour,
	}), nil
}
