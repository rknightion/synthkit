// SPDX-License-Identifier: AGPL-3.0-only

package intuneconfig

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// BuildWithRoster prepares a passive projection from a read-only roster in
// census order with canonical managed-device keys for the bound tenant. It is
// not used by Build or the runner. Unselected workstations keep their report
// rows without a device ID; an empty roster omits all managed device references.
// The tick world must match the bound tenant, seed and census.
func (c Config) BuildWithRoster(world *common.World, roster []devicefacts.Device) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	// User and site placement can coincide across tenants. Compare the
	// managed key against the shared roster for the selected census prefix.
	canonical, err := devicefacts.NewRoster(world, len(roster))
	if err != nil {
		return common.Family{}, fmt.Errorf("intune-config device roster: %w", err)
	}
	for i, row := range roster {
		expected := canonical[i]
		if row.UserID != expected.UserID || row.SiteID != expected.SiteID {
			return common.Family{}, fmt.Errorf("intune-config device roster row %d does not match the tenant census", i)
		}
		if row.IntuneID != expected.IntuneID {
			return common.Family{}, fmt.Errorf("intune-config device roster row %d has a managed-device key outside the admitted tenant census", i)
		}
	}
	return rosterProjection(world, newEstate(world, roster)), nil
}

func rosterProjection(world *common.World, facts *estate) common.Family {
	const graph, report = common.TransportGraph, common.TransportReportExport
	polls := []struct {
		collector common.Collector
		emit      func(*common.Tick, *estate, common.Transport)
		last      time.Time
	}{
		{common.Collector{Name: "intune.app_install_status", Transport: report, Interval: 6 * time.Hour}, appInstallStatus, time.Time{}},
		{common.Collector{Name: "intune.app_protection", Transport: graph, Interval: 30 * time.Minute}, appProtection, time.Time{}},
		{common.Collector{Name: "intune.config_assignment_status", Transport: report, Interval: 6 * time.Hour}, configAssignments, time.Time{}},
		{common.Collector{Name: "intune.config_profile_device_status", Transport: report, Interval: 6 * time.Hour}, configProfileDeviceStatus, time.Time{}},
		{common.Collector{Name: "intune.config_profiles", Transport: graph, Interval: 30 * time.Minute}, configProfiles, time.Time{}},
		{common.Collector{Name: "intune.config_setting_status", Transport: report, Interval: 6 * time.Hour}, configSettingStatus, time.Time{}},
		{common.Collector{Name: "intune.gpo_analytics", Transport: graph, Interval: 24 * time.Hour}, gpoAnalytics, time.Time{}},
		{common.Collector{Name: "intune.mobile_apps", Transport: graph, Interval: 30 * time.Minute}, mobileApps, time.Time{}},
		{common.Collector{Name: "intune.remediation_run_states", Transport: graph, Interval: time.Hour}, remediationRunStates, time.Time{}},
		{common.Collector{Name: "intune.scripts", Transport: graph, Interval: 30 * time.Minute}, scripts, time.Time{}},
		{common.Collector{Name: "intune.settings_catalog", Transport: graph, Interval: 30 * time.Minute}, settingsCatalog, time.Time{}},
	}
	collectors := make([]common.Collector, 0, len(polls))
	for _, p := range polls {
		collectors = append(collectors, p.collector)
	}
	verifiedWorld := world
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit: func(ctx context.Context, t *common.Tick) error {
			if t == nil || t.World != verifiedWorld {
				if t == nil || t.World == nil || t.World.TenantID != world.TenantID || t.World.Seed != world.Seed || !slices.Equal(t.World.Users, world.Users) {
					return fmt.Errorf("intune-config device roster belongs to a different tenant world")
				}
				// The exporter can materialise its own copy of the admitted census.
				verifiedWorld = t.World
			}
			for i := range polls {
				if err := ctx.Err(); err != nil {
					return err
				}
				p := &polls[i]
				t.Emitter.CollectorInterval(p.collector)
				_, slot := (common.Clock{Interval: p.collector.Interval}).EventWindow(t.Now)
				if !slot.After(p.last) {
					continue
				}
				p.emit(t, facts, p.collector.Transport)
				p.last = slot
			}
			return nil
		},
	}
}

type attrs = map[string]any

func point(n int, a attrs) otlp.NumberPoint {
	return otlp.NumberPoint{Value: float64(n), Attrs: a}
}

func gauge(t *common.Tick, name, unit string, points ...otlp.NumberPoint) {
	if len(points) == 0 {
		return
	}
	for i := range points {
		points[i].Time = t.Now
	}
	t.Emitter.Metric(otlp.Metric{Name: "intune." + name, Unit: unit, Kind: otlp.MetricGauge, Numbers: points})
}

func twin(t *common.Tick, transport common.Transport, name, body string, warn bool, a attrs) {
	severity := otlp.SeverityInfo
	if warn {
		severity = otlp.SeverityWarn
	}
	// All six twins are snapshots. The source mapper leaves Time unset.
	t.Emitter.Log(transport, otlp.LogRecord{EventName: "intune." + name, Body: body, Severity: severity, Attrs: a})
}
