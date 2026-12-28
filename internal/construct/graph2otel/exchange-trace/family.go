// SPDX-License-Identifier: AGPL-3.0-only

// Package exchangetrace owns the graph2otel exchange-trace family.
package exchangetrace

import (
	"errors"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the exchange-trace family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant exchange-trace family.
func (c Config) Build(source EpisodeSource) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	if source == nil {
		return common.Family{}, errors.New("message trace requires an episode source")
	}
	return NewProjection(source), nil
}
