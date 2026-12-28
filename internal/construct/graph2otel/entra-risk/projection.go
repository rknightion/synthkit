// SPDX-License-Identifier: AGPL-3.0-only

package entrarisk

import (
	"context"
	"errors"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
)

// NewProjection builds the offline risk projection for one synthetic tenant.
// A nil inventory limits projection to user and case telemetry and binds the
// projection to the first admitted tick's tenant.
func NewProjection(inventory *directoryfacts.ApplicationInventory) (common.Family, error) {
	collectors := []common.Collector{
		{Name: "entra.risk", Transport: common.TransportGraph, Interval: 15 * time.Minute},
		{Name: "entra.risk_detections", Transport: common.TransportGraph, Interval: 30 * time.Minute},
		{Name: "entra.security_alerts", Transport: common.TransportGraph, Interval: 10 * time.Minute},
		{Name: "entra.security_incidents", Transport: common.TransportGraph, Interval: 12 * time.Minute},
	}
	var tenantID string
	if inventory != nil {
		tenantID = inventory.TenantID
		if tenantID == "" || common.CanonicalTenantID(tenantID) != tenantID {
			return common.Family{}, errors.New("entra-risk inventory requires a canonical tenant ID")
		}
		collectors = append(collectors,
			common.Collector{Name: "entra.service_principal_risk_detections", Transport: common.TransportGraph, Interval: 30 * time.Minute},
			common.Collector{Name: "entra.risky_agents", Transport: common.TransportGraph, Interval: 15 * time.Minute},
			common.Collector{Name: "entra.agent_risk_detections", Transport: common.TransportGraph, Interval: 30 * time.Minute},
		)
	}
	last := make([]time.Time, len(collectors))
	snapshots := map[string]*common.GaugeSnapshot{
		"entra.risk":         {},
		"entra.risky_agents": {},
	}
	cases := caseIDs{}
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit: func(ctx context.Context, t *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if t == nil || t.World == nil || t.World.TenantID == "" || common.CanonicalTenantID(t.World.TenantID) != t.World.TenantID {
				return errors.New("entra-risk tick requires a canonical tenant ID")
			}
			if tenantID != "" && t.World.TenantID != tenantID {
				return errors.New("entra-risk projection does not match the tick tenant")
			}
			tenantID = t.World.TenantID
			for i, c := range collectors {
				t.Emitter.CollectorInterval(c)
				boundary := t.Now.UTC().Truncate(c.Interval)
				snapshot := snapshots[c.Name]
				if !boundary.After(last[i]) {
					if snapshot != nil {
						snapshot.Observe(t)
					}
					continue
				}
				t.Source(c.Name)
				last[i] = boundary
				poll := t
				if snapshot != nil {
					poll = snapshot.Poll(t)
				}
				if inventory != nil {
					emitSubjects(poll, inventory, boundary, c)
				}
				if len(t.World.Users) > 0 {
					s := scheduleFor(t.World.Seed, len(t.World.Users))
					switch c.Name {
					case "entra.risk":
						emitSnapshot(poll, s, boundary)
					case "entra.risk_detections":
						emitDetections(t, s, boundary, c.Interval)
					case "entra.security_alerts", "entra.security_incidents":
						cases.emit(t, s, boundary, c)
					}
				}
				switch c.Name {
				case "entra.risk", "entra.risky_agents":
					t.CompleteSource(ctx, c.Name, nil)
				default:
					t.CompleteGraphWindow(ctx, c.Name, boundary.Add(-publicationLag))
				}
			}
			return nil
		},
	}, nil
}
