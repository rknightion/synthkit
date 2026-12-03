// SPDX-License-Identifier: AGPL-3.0-only

// Package selfobscollectors owns the graph2otel selfobs-collectors family.
package selfobscollectors

import (
	"context"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the selfobs-collectors family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant selfobs-collectors family.
func (c Config) Build() (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	return common.Family{
		Signals: []core.SignalClass{core.OTLPMetrics},
		Emit: func(_ context.Context, tick *common.Tick) error {
			for _, collector := range tick.Collectors {
				tick.Emitter.CollectorInterval(collector)
			}
			return nil
		},
	}, nil
}
