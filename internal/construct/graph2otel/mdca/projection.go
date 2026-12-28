// SPDX-License-Identifier: AGPL-3.0-only

package mdca

import (
	"context"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	discoveryCollector = "mdca.cloud_discovery"
	parseCollector     = "mdca.discovery_parse"
	discoveryInterval  = time.Hour
	parseInterval      = 10 * time.Minute
	parseLag           = 5 * time.Minute
)

// NewPassiveProjection prepares one tenant projection. It observes
// fictional aggregate snapshots and parse verdicts without calling either source.
func NewPassiveProjection(tenantID string) (common.Family, error) {
	tenantID = common.CanonicalTenantID(tenantID)
	if tenantID == "" {
		return common.Family{}, fmt.Errorf("mdca projection requires a tenant ID")
	}
	collectors := []common.Collector{
		{Name: discoveryCollector, Transport: common.TransportGraph, Interval: discoveryInterval},
		{Name: parseCollector, Transport: common.TransportMDCA, Interval: parseInterval},
	}
	var source *estate
	var lastDiscovery time.Time
	var discoveryGauges common.GaugeSnapshot
	var parse parseState
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit: func(_ context.Context, tick *common.Tick) error {
			if tick.World == nil || common.CanonicalTenantID(tick.World.TenantID) != tenantID {
				return fmt.Errorf("mdca: tick does not match the bound tenant world")
			}
			if source == nil {
				source = newEstate(tick.World, tick.Now)
			}
			for _, collector := range collectors {
				tick.Emitter.CollectorInterval(collector)
			}
			discovery := tick.Now.Truncate(discoveryInterval)
			if discovery.After(lastDiscovery) {
				source.emitDiscovery(discoveryGauges.Poll(tick), discovery)
				lastDiscovery = discovery
				// Every snapshot polls the configured upload stream, even if it contains no apps.
				tick.RecordCompletedPoll(common.CompletedPoll{
					Collector: discoveryCollector, Finished: tick.Now, Result: common.PollSuccess,
				})
			} else {
				discoveryGauges.Observe(tick)
			}
			parse.emit(tick, source)
			return nil
		},
	}, nil
}

func gauge(tick *common.Tick, name, unit string, points ...otlp.NumberPoint) {
	tick.Emitter.Metric(otlp.Metric{Name: name, Unit: unit, Kind: otlp.MetricGauge, Numbers: points})
}

func point(at time.Time, key, label string, value int) otlp.NumberPoint {
	p := otlp.NumberPoint{Time: at, Value: float64(value)}
	if key != "" {
		p.Attrs = map[string]any{key: label}
	}
	return p
}
