// SPDX-License-Identifier: AGPL-3.0-only

package dbo11ymysql

import (
	"time"

	"github.com/rknightion/synthkit/internal/causal"
)

// BindResource records the resolver-selected database resource; no telemetry identity changes.
func (c *Config) BindResource(name string) { c.resource = name }

// UseResources injects the immutable declarations. Each Build compiles an independent model.
func (c *Config) UseResources(s causal.Set) { c.set = s }

var (
	_ causal.Consumer        = (*Config)(nil)
	_ causal.BindingDeclarer = (*Config)(nil)
	_ causal.Advancer        = (*construct)(nil)
)

// ResourceBindings uses the dbo connection_info identity, not a CloudWatch dimension.
func (c *Config) ResourceBindings(ctx causal.BindContext) []causal.Binding {
	if c.resource == "" {
		return nil
	}
	return []causal.Binding{{Resource: c.resource, Identity: map[string]string{"db_instance_identifier": ctx.Instance}}}
}

// AdvanceCausal receives every master tick, including ticks without emission.
func (c *construct) AdvanceCausal(now time.Time, clk causal.Clock) {
	if c.model != nil {
		c.model.Advance(now, clk)
	}
}
