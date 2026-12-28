// SPDX-License-Identifier: AGPL-3.0-only

package entraapps

import (
	"context"
	"errors"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
)

// BuildWithInventory binds all four application collectors to one tenant's
// census. The first observation anchors both the poll grid and expiry dates.
func (c Config) BuildWithInventory(shared *directoryfacts.ApplicationInventory) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	if shared == nil || common.CanonicalTenantID(shared.TenantID) == "" {
		return common.Family{}, errors.New("entra-apps requires an application inventory")
	}
	collectors := []common.Collector{
		{Name: "entra.app_ownership", Transport: common.TransportGraph, Interval: 6 * time.Hour},
		{Name: "entra.credential_expiry", Transport: common.TransportGraph, Interval: 15 * time.Minute},
		{Name: "entra.agent_governance", Transport: common.TransportGraph, Interval: 15 * time.Minute},
		{Name: "entra.consent", Transport: common.TransportGraph, Interval: 15 * time.Minute},
	}
	var inv *inventory
	var first time.Time
	last := make([]time.Time, len(collectors))
	standing := make([]common.GaugeSnapshot, len(collectors))
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit: func(ctx context.Context, tick *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if tick.World == nil || tick.World.TenantID != shared.TenantID || tick.Now.IsZero() {
				return errors.New("entra-apps requires a collection time and matching tenant world")
			}
			if inv == nil {
				built, err := buildInventory(tick.World, shared, tick.Now)
				if err != nil {
					return err
				}
				inv, first = built, tick.Now
				// The workflow provisions the pilot and its blueprint. A certificate
				// carries a synthetic public identifier only, never key material.
				if len(shared.Applications) > 0 {
					inv.makerAppID = string(shared.Applications[0].App.AppID)
				}
				for i, cred := range inv.credentials {
					if cred.kind == certificate {
						inv.credentials[i].customKeyID = fixture.HexID(cred.id, 24, "public-identifier")
					}
				}
			}
			for i, collector := range collectors {
				tick.Emitter.CollectorInterval(collector)
				// A late tick observes current state once, without replaying old snapshots.
				boundary := first.Add(tick.Now.Sub(first).Truncate(collector.Interval))
				if !boundary.After(last[i]) {
					standing[i].Observe(tick)
					continue
				}
				last[i] = boundary
				var out Snapshot
				tick.Source(collector.Name)
				switch collector.Name {
				case "entra.app_ownership":
					tick.Rows(len(inv.apps) + len(inv.principals) + len(inv.trusts))
					out.projectOwnership(tick.Now, inv)
				case "entra.credential_expiry":
					tick.Rows(len(inv.credentials))
					out.projectExpiry(tick.Now, inv)
				case "entra.agent_governance":
					tick.Rows(len(inv.blueprints) + len(inv.agents))
					out.projectAgents(tick.Now, shared.TenantID, inv)
				case "entra.consent":
					if n := len(shared.Applications); n > 0 {
						tick.Rows(n)
						if n > 1 {
							tick.Rows(len(tick.World.Users))
						}
						if shared.Applications[0].Principal.OwnerUserID != "" {
							tick.Rows(1)
						}
					}
					out.projectConsent(tick.Now, inv, shared, len(tick.World.Users))
				}
				poll := standing[i].Poll(tick)
				for _, m := range out.Metrics {
					poll.Emitter.Metric(m)
				}
				for _, r := range out.Logs {
					tick.Emitter.Log(common.TransportGraph, r)
				}
				tick.CompleteSource(ctx, collector.Name, nil)
			}
			return nil
		},
	}, nil
}
