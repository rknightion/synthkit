// SPDX-License-Identifier: AGPL-3.0-only

// Package m365audit owns the graph2otel m365-audit family.
package m365audit

import (
	"fmt"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Config gates the m365-audit family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
	// Transport selects one audit feed, audit_query (default) or o365_activity.
	Transport common.Transport `yaml:"transport,omitempty" json:",omitempty"`
	// ActivityGeneral adds Teams records from Audit.General to o365_activity.
	ActivityGeneral bool `yaml:"activity_general,omitempty" json:",omitempty"`
	// ActivityDirectory adds Audit.AzureActiveDirectory records to o365_activity.
	ActivityDirectory bool `yaml:"activity_directory,omitempty" json:",omitempty"`
}

// Build returns the per-tenant m365-audit family.
func (c Config) Build() (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	if !c.ActivityGeneral && !c.ActivityDirectory {
		return NewProjection(c.Transport)
	}
	if c.Transport != common.TransportO365Activity {
		return common.Family{}, fmt.Errorf("activity_general and activity_directory require o365_activity")
	}
	return c.projection()
}
