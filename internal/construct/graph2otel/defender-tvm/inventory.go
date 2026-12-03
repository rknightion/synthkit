// SPDX-License-Identifier: AGPL-3.0-only

package defendertvm

import (
	"context"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const pollInterval = 6 * time.Hour

// BuildWithFacts prepares passive inventory for an explicit caller. The public
// catalogue still uses Build. The caller supplies the tenant of origin for the
// roster, which is not self-identifying, and keeps both inputs read-only.
// Absent inventories are not replaced by locally invented identities.
func (c Config) BuildWithFacts(tenantID string, devices []devicefacts.Device, apps *directoryfacts.ApplicationInventory) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	tenantID = common.CanonicalTenantID(tenantID)
	if tenantID == "" || (apps != nil && apps.TenantID != tenantID) {
		return common.Family{}, fmt.Errorf("defender-tvm facts require one matching tenant")
	}
	collectors := []common.Collector{
		{Name: "defender.exposure_graph", Transport: common.TransportGraph, Interval: pollInterval},
		{Name: "defender.oauth_app", Transport: common.TransportGraph, Interval: pollInterval},
		{Name: "defender.software_inventory", Transport: common.TransportGraph, Interval: pollInterval},
	}
	var next time.Time
	var inventory *estate
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit: func(ctx context.Context, t *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if t.World == nil || common.CanonicalTenantID(t.World.TenantID) != tenantID {
				return fmt.Errorf("defender-tvm facts belong to a different tenant")
			}
			if inventory == nil {
				var err error
				inventory, err = newEstate(t.World, t.Now, devices, apps)
				if err != nil {
					return err
				}
				next = t.Now
			}
			for _, collector := range collectors {
				t.Emitter.CollectorInterval(collector)
			}
			if t.Now.Before(next) {
				return nil
			}
			// Report one snapshot after a gap rather than inventing source history.
			next = next.Add(t.Now.Sub(next).Truncate(pollInterval)).Add(pollInterval)
			inventory.software(t)
			inventory.oauth(t)
			inventory.exposureGraph(t)
			return nil
		},
	}, nil
}

type attrs = map[string]any

func logTwin(t *common.Tick, name, body string, fields attrs, severity otlp.Severity) {
	t.Emitter.Log(common.TransportGraph, otlp.LogRecord{EventName: name, Body: body, Attrs: fields, Severity: severity})
}

func gauge(t *common.Tick, name, unit, description string, points []otlp.NumberPoint) {
	if len(points) == 0 {
		return
	}
	for i := range points {
		points[i].Time = t.Now
	}
	t.Emitter.Metric(otlp.Metric{Name: name, Unit: unit, Description: description, Kind: otlp.MetricGauge, Numbers: points})
}

func point(fields attrs, value float64) otlp.NumberPoint {
	return otlp.NumberPoint{Attrs: fields, Value: value}
}
