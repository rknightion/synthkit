// SPDX-License-Identifier: AGPL-3.0-only

// Package selfobsexporter owns the graph2otel selfobs-exporter family.
package selfobsexporter

import (
	"context"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the selfobs-exporter family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant selfobs-exporter family.
func (c Config) Build() (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	return common.Family{
		Signals: []core.SignalClass{core.OTLPMetrics},
		Emit: func(_ context.Context, tick *common.Tick) error {
			tick.Emitter.SeriesTotal()
			return nil
		},
	}, nil
}
