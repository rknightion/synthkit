// SPDX-License-Identifier: AGPL-3.0-only

package entraapps

import (
	"errors"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Snapshot contains passive directory gauges and log records. It does not
// establish collector registration, poll success or delivery.
type Snapshot struct {
	Metrics []otlp.Metric
	Logs    []otlp.LogRecord
}

// ProjectSnapshot projects the admitted tenant's shared application inventory
// when explicitly enabled. Keep inventoryAt fixed for one inventory revision;
// observedAt is the instant at which to assess expiry. An inventory census does
// not include consent grants or maker relationships, so neither is projected.
func (c Config) ProjectSnapshot(world *common.World, shared *directoryfacts.ApplicationInventory, inventoryAt, observedAt time.Time) (Snapshot, error) {
	if !c.Enabled {
		return Snapshot{}, nil
	}
	if world == nil || shared == nil || shared.TenantID == "" || world.TenantID != shared.TenantID {
		return Snapshot{}, errors.New("entra-apps requires a shared application inventory for the tenant world")
	}
	if inventoryAt.IsZero() || observedAt.Before(inventoryAt) {
		return Snapshot{}, errors.New("entra-apps requires an inventory time at or before observation")
	}
	inv, err := buildInventory(world, shared, inventoryAt)
	if err != nil {
		return Snapshot{}, err
	}
	var out Snapshot
	out.projectOwnership(observedAt, inv)
	out.projectExpiry(observedAt, inv)
	out.projectAgents(observedAt, world.TenantID, inv)
	return out, nil
}

func (s *Snapshot) gauge(now time.Time, name, unit, description string, points []otlp.NumberPoint) {
	if len(points) == 0 {
		return
	}
	for i := range points {
		points[i].Time = now
	}
	s.Metrics = append(s.Metrics, otlp.Metric{Name: name, Unit: unit, Description: description, Kind: otlp.MetricGauge, Numbers: points})
}

func point(n int, attrs map[string]any) otlp.NumberPoint {
	return otlp.NumberPoint{Value: float64(n), Attrs: attrs}
}

func (s *Snapshot) logTwin(name, body string, attrs map[string]any, warn bool) {
	sev := otlp.SeverityInfo
	if warn {
		sev = otlp.SeverityWarn
	}
	// Directory state has no source event clock. A future caller owns observation time.
	s.Logs = append(s.Logs, otlp.LogRecord{EventName: name, Body: body, Severity: sev, Attrs: attrs})
}
