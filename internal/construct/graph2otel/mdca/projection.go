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
	discoveryInterval = time.Hour
	parseInterval     = 10 * time.Minute
	parseLag          = 5 * time.Minute
)

// NewPassiveProjection prepares one unregistered tenant projection. It observes
// fictional aggregate snapshots and parse verdicts without calling either source.
// Config.Build continues to expose only the existing interval stub.
func NewPassiveProjection(tenantID string) (common.Family, error) {
	tenantID = common.CanonicalTenantID(tenantID)
	if tenantID == "" {
		return common.Family{}, fmt.Errorf("mdca projection requires a tenant ID")
	}
	collectors := []common.Collector{
		{Name: "mdca.cloud_discovery", Transport: common.TransportGraph, Interval: discoveryInterval},
		{Name: "mdca.discovery_parse", Transport: common.TransportMDCA, Interval: parseInterval},
	}
	var source *estate
	var lastDiscovery time.Time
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
				source.emitDiscovery(tick, discovery)
				lastDiscovery = discovery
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
