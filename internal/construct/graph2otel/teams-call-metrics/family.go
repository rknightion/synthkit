// SPDX-License-Identifier: AGPL-3.0-only

// Package teamscallmetrics owns the graph2otel teams-call-metrics family.
package teamscallmetrics

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

const recordCollector = "teams.call_records"

// Config gates the teams-call-metrics family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant teams-call-metrics family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: recordCollector, Transport: common.TransportGraph, Interval: 5 * time.Minute,
	}), nil
}
