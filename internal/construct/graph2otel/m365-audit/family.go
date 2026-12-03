// SPDX-License-Identifier: AGPL-3.0-only

// Package m365audit owns the graph2otel m365-audit family.
package m365audit

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the m365-audit family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant m365-audit family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "m365.unified_audit", Transport: common.TransportAuditQuery, Interval: 30 * time.Minute,
	}), nil
}
