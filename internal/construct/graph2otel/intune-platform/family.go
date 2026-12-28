// SPDX-License-Identifier: AGPL-3.0-only

// Package intuneplatform emits passive graph2otel Intune platform telemetry.
package intuneplatform

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Config gates the intune-platform family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant intune-platform family.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "intune.connectors", Transport: common.TransportGraph, Interval: 15 * time.Minute,
	}), nil
}

// BuildWithRoster prepares the runner's passive product projection. The
// roster must be this tenant's canonical prefix;
// an empty roster selects no endpoints. The projection takes its own copy.
func (c Config) BuildWithRoster(world *common.World, roster []devicefacts.Device) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	// A Device has no tenant field. Validate against the canonical prefix
	// rather than trusting coincident user IDs or hostname strings.
	expected, err := devicefacts.NewRoster(world, len(roster))
	if err != nil {
		return common.Family{}, err
	}
	if !slices.Equal(roster, expected) {
		return common.Family{}, fmt.Errorf("intune platform: roster does not match the tenant census")
	}
	p := &platform{tenant: common.CanonicalTenantID(world.TenantID), seed: world.Seed, roster: slices.Clone(roster)}
	collectors := []collector{
		{"apple_tokens", common.TransportGraph, 6 * time.Hour, p.appleTokens},
		{"audit_events", common.TransportGraph, 15 * time.Minute, p.audit},
		{"certificates", common.TransportGraph, 30 * time.Minute, p.certificates},
		{"cert_inventory", common.TransportReportExport, 6 * time.Hour, p.certInventory},
		{"cloud_pc_audit", common.TransportBlob, 15 * time.Minute, p.cloudPCAudit},
		{"cloud_pki", common.TransportGraph, 12 * time.Hour, p.cloudPKI},
		{"connectors", common.TransportGraph, 15 * time.Minute, p.connectors},
		{"epm_denied", common.TransportReportExport, 6 * time.Hour, p.epmDenied},
		{"epm_elevation_events", common.TransportReportExport, 6 * time.Hour, p.epmEvents},
		{"epm_elevations", common.TransportReportExport, 6 * time.Hour, p.epmApps},
		{"epm_elevations_by_publisher", common.TransportReportExport, 6 * time.Hour, p.epmPublishers},
		{"epm_elevations_by_user", common.TransportReportExport, 6 * time.Hour, p.epmUsers},
		{"rbac", common.TransportGraph, 6 * time.Hour, p.rbac},
	}
	f := common.Family{Signals: []core.SignalClass{core.OTLPMetrics, core.OTLPLogs}}
	for _, c := range collectors {
		f.Collectors = append(f.Collectors, common.Collector{Name: "intune." + c.name, Transport: c.transport, Interval: c.interval})
	}
	last := make([]time.Time, len(collectors))
	gauges := make([]common.GaugeSnapshot, len(collectors))
	f.Emit = func(ctx context.Context, tick *common.Tick) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if tick.World == nil || common.CanonicalTenantID(tick.World.TenantID) != p.tenant || tick.World.Seed != p.seed {
			return fmt.Errorf("intune platform: tick does not match the bound tenant")
		}
		if p.start.IsZero() {
			p.start = tick.Now
		}
		for i, c := range collectors {
			tick.Emitter.CollectorInterval(f.Collectors[i])
			if !last[i].IsZero() && tick.Now.Before(last[i].Add(c.interval)) {
				gauges[i].Observe(tick)
				continue
			}
			// Late ticks collect the latest due slot once without moving the cadence.
			slot := p.start.Add(tick.Now.Sub(p.start).Truncate(c.interval))
			tick.Source(f.Collectors[i].Name)
			c.render(poll{gauges[i].Poll(tick), c.transport, slot, last[i]})
			if c.name == "audit_events" {
				tick.CompleteGraphWindow(ctx, f.Collectors[i].Name, slot.Add(-15*time.Minute))
			} else {
				tick.CompleteSource(ctx, f.Collectors[i].Name, nil)
			}
			last[i] = slot
		}
		return nil
	}
	return f, nil
}

type collector struct {
	name      string
	transport common.Transport
	interval  time.Duration
	render    func(poll)
}

type platform struct {
	tenant          string
	seed            uint64
	roster          []devicefacts.Device
	start           time.Time
	elevationStart  time.Time
	elevationTotals [2]float64
}

type poll struct {
	*common.Tick
	transport common.Transport
	slot      time.Time
	previous  time.Time
}

// window returns a non-overlapping source window. Limit replay after a gap
// to the same bound as cold collection rather than fabricating old polls.
func (p poll) window(lag, lookback time.Duration) (time.Time, time.Time) {
	end := p.slot.Add(-lag)
	from := end.Add(-lookback)
	if !p.previous.IsZero() && p.previous.Add(-lag).After(from) {
		from = p.previous.Add(-lag)
	}
	return from, end
}

const day = 24 * time.Hour

func (p poll) gauge(name, unit string, points ...otlp.NumberPoint) {
	if len(points) == 0 {
		return
	}
	for i := range points {
		points[i].Time = p.Now
	}
	p.Emitter.Metric(otlp.Metric{Name: "intune." + name, Description: metricDescriptions[name], Unit: unit, Numbers: points})
}

func point(value float64, attrs map[string]any) otlp.NumberPoint {
	return otlp.NumberPoint{Value: value, Attrs: attrs}
}

func (p poll) log(name, body string, warning bool, attrs map[string]any, ts time.Time) {
	severity := otlp.SeverityInfo
	if warning {
		severity = otlp.SeverityWarn
	}
	p.EventRow(ts)
	p.Emitter.Log(p.transport, otlp.LogRecord{EventName: "intune." + name, Body: body, Severity: severity, Attrs: attrs, Time: ts})
}

// counts groups actual rows by a bounded source tuple. Sorting keeps export order stable.
func counts(rows map[string]int, keys ...string) []otlp.NumberPoint {
	var points []otlp.NumberPoint
	for _, group := range slices.Sorted(maps.Keys(rows)) {
		attrs := make(map[string]any, len(keys))
		for i, v := range strings.Split(group, "\x00") {
			attrs[keys[i]] = v
		}
		points = append(points, point(float64(rows[group]), attrs))
	}
	return points
}

func tuple(values ...string) string { return strings.Join(values, "\x00") }
func timestamp(t time.Time) string  { return t.UTC().Format(time.RFC3339) }
func (p poll) localID(kind string, index int) string {
	return fmt.Sprintf("%s-%s-%d", p.World.TenantID, kind, index+1)
}

type endpointReference struct {
	id, name string
	shared   bool
}

func (m *platform) managedEndpoint(p poll, i int) endpointReference {
	if i < len(m.roster) {
		d := m.roster[i]
		u := p.World.Users[i]
		if u.ID == d.UserID && u.SiteID == d.SiteID {
			return endpointReference{id: string(d.IntuneID), name: d.Name, shared: true}
		}
	}
	return endpointReference{id: p.localID("endpoint", i), name: fmt.Sprintf("endpoint-%05d", i+1)}
}

func (p poll) unmanagedEndpoint(i int) endpointReference {
	return endpointReference{id: p.localID("unmanaged-endpoint", i), name: fmt.Sprintf("unmanaged-endpoint-%05d", i+1)}
}
