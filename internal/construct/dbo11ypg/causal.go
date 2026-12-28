// SPDX-License-Identifier: AGPL-3.0-only

package dbo11ypg

import (
	"time"

	"github.com/rknightion/synthkit/internal/causal"
	"github.com/rknightion/synthkit/internal/core"
)

var (
	_ causal.Consumer        = (*Config)(nil)
	_ causal.BindingDeclarer = (*Config)(nil)
	_ causal.Advancer        = (*construct)(nil)
)

// ResourceBindings identifies the instance using its connection_info join key.
func (c *Config) ResourceBindings(ctx causal.BindContext) []causal.Binding {
	if c.resource == "" {
		return nil
	}
	return []causal.Binding{{Resource: c.resource, Identity: map[string]string{"db_instance_identifier": ctx.Instance}}}
}

// Bound instances ignore ALL legacy database-axis incidents, including direct injection.
func (c *construct) legacyFactor(now time.Time, w *core.World, mode string, peak float64) float64 {
	if c.model != nil {
		return 1
	}
	return w.Shape.FailFactor(now, mode, c.db.Name, peak)
}

// AdvanceCausal advances the construct's model to now (causal.Advancer); the runner calls it on
// every master tick so every consumer samples live faults at the same instants. An unbound
// instance holds no model and ignores it.
func (c *construct) AdvanceCausal(now time.Time, clk causal.Clock) {
	if c.model != nil {
		c.model.Advance(now, clk)
	}
}
