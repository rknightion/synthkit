// SPDX-License-Identifier: AGPL-3.0-only

package defendertvm

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const pollInterval = 6 * time.Hour

// BuildWithFacts binds read-only device and application snapshots to their tenant.
// Absent inventories are not replaced by locally invented identities.
func (c Config) BuildWithFacts(tenantID string, devices []devicefacts.Device, apps *directoryfacts.ApplicationInventory) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	tenantID = common.CanonicalTenantID(tenantID)
	if tenantID == "" || (apps != nil && apps.TenantID != tenantID) {
		return common.Family{}, fmt.Errorf("defender-tvm facts require one matching tenant")
	}
	reports := []struct {
		name    string
		project func(*estate, *common.Tick)
	}{
		{"defender.exposure_graph", (*estate).exposureGraph},
		{"defender.oauth_app", (*estate).oauth},
		{"defender.secure_config", (*estate).secureConfig},
		{"defender.software_inventory", (*estate).software},
		{"defender.vulnerabilities", (*estate).advisories},
	}
	collectors := make([]common.Collector, len(reports))
	for i, report := range reports {
		collectors[i] = common.Collector{Name: report.name, Transport: common.TransportGraph, Interval: pollInterval}
	}
	owners := map[string]string{}
	var gauges []otlp.Metric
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
			if !t.Now.Before(next) {
				// Coalesce gaps on the first poll's grid. Only a fresh report
				// produces twins and a completion, including a known empty table.
				cache := &snapshotEmitter{Emitter: t.Emitter}
				poll := *t
				poll.Emitter = cache
				for _, report := range reports {
					t.Source(report.name)
					before := len(cache.gauges)
					report.project(inventory, &poll)
					for _, m := range cache.gauges[before:] {
						owners[m.Name] = report.name
					}
					if err := ctx.Err(); err != nil {
						return err
					}
					result := common.PollSuccess
					if len(cache.gauges) == before {
						result = common.PollEmpty
					}
					t.RecordCompletedPoll(common.CompletedPoll{Collector: report.name, Finished: t.Now, Result: result})
				}
				gauges = cache.gauges
				next = t.Now.Add(pollInterval - t.Now.Sub(next)%pollInterval)
			}
			for _, m := range gauges {
				m.Numbers = slices.Clone(m.Numbers)
				for i := range m.Numbers {
					m.Numbers[i].Time = t.Now
				}
				t.FreshSource(owners[m.Name])
				t.Emitter.Metric(m)
			}
			return nil
		},
	}, nil
}

type snapshotEmitter struct {
	common.Emitter
	gauges []otlp.Metric
}

func (e *snapshotEmitter) Metric(m otlp.Metric) { e.gauges = append(e.gauges, m) }

type attrs = map[string]any

func logTwin(t *common.Tick, name, body string, fields attrs, severity otlp.Severity) {
	t.Rows(1)
	t.Emitter.Log(common.TransportGraph, otlp.LogRecord{EventName: name, Body: body, Attrs: fields, Severity: severity})
}

func gauge(t *common.Tick, name, unit, description string, points []otlp.NumberPoint) {
	if len(points) == 0 {
		return
	}
	t.Emitter.Metric(otlp.Metric{Name: name, Unit: unit, Description: description, Kind: otlp.MetricGauge, Numbers: points})
}

func point(fields attrs, value float64) otlp.NumberPoint {
	return otlp.NumberPoint{Attrs: fields, Value: value}
}
