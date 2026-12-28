// SPDX-License-Identifier: AGPL-3.0-only

// Package intunedevices owns the graph2otel intune-devices family.
package intunedevices

import (
	"context"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
)

// Config gates the intune-devices family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build retains interval-only registration until composition supplies a roster.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "intune.devices", Transport: common.TransportGraph, Interval: time.Hour,
	}), nil
}

// BuildWithRoster binds the model to the selected devices of an admitted tenant world.
// Composition supplies the roster once. An empty selection does not create a fleet.
func (c Config) BuildWithRoster(world *common.World, roster []devicefacts.Device) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	devices, err := tenantDevices(world, roster)
	if err != nil {
		return common.Family{}, err
	}
	tenant, seed := world.TenantID, world.Seed
	p := []poll{
		{common.Collector{Name: "intune.devices", Transport: common.TransportGraph, Interval: time.Hour}, managedDevices, time.Time{}},
		{common.Collector{Name: "intune.devices_blob", Transport: common.TransportBlob, Interval: blobInterval}, inventoryProjector(), time.Time{}},
		{common.Collector{Name: "intune.compliance", Transport: common.TransportGraph, Interval: 15 * time.Minute}, compliance, time.Time{}},
		{common.Collector{Name: "intune.enrollment", Transport: common.TransportGraph, Interval: 15 * time.Minute}, enrollment, time.Time{}},
		{common.Collector{Name: "intune.enrollment_events", Transport: common.TransportGraph, Interval: enrollmentInterval}, enrollmentEvents, time.Time{}},
		{common.Collector{Name: "intune.compliance_alerts", Transport: common.TransportBlob, Interval: blobInterval}, complianceAlerts, time.Time{}},
		{common.Collector{Name: "intune.detected_apps", Transport: common.TransportGraph, Interval: time.Hour}, detectedApps, time.Time{}},
		{common.Collector{Name: "intune.device_encryption", Transport: common.TransportGraph, Interval: time.Hour}, encryption, time.Time{}},
		{common.Collector{Name: "intune.malware", Transport: common.TransportGraph, Interval: 30 * time.Minute}, malware, time.Time{}},
		{common.Collector{Name: "intune.hardware_inventory", Transport: common.TransportGraph, Interval: 24 * time.Hour}, hardware, time.Time{}},
		{common.Collector{Name: "intune.device_boot_security", Transport: common.TransportReportExport, Interval: 6 * time.Hour}, bootSecurity, time.Time{}},
		{common.Collector{Name: "intune.device_attestation", Transport: common.TransportReportExport, Interval: 6 * time.Hour}, attestation, time.Time{}},
		{common.Collector{Name: "intune.devices_without_compliance_policy", Transport: common.TransportReportExport, Interval: 6 * time.Hour}, withoutPolicy, time.Time{}},
		{common.Collector{Name: "intune.noncompliant_settings", Transport: common.TransportReportExport, Interval: 6 * time.Hour}, noncompliantSettings, time.Time{}},
		{common.Collector{Name: "intune.firewall_status", Transport: common.TransportReportExport, Interval: 6 * time.Hour}, firewall, time.Time{}},
		{common.Collector{Name: "intune.defender_agents", Transport: common.TransportReportExport, Interval: 6 * time.Hour}, defenderAgents, time.Time{}},
	}
	collectors := make([]common.Collector, 0, len(p))
	for _, v := range p {
		collectors = append(collectors, v.collector)
	}
	snapshots := make([]common.GaugeSnapshot, len(p))
	started := false
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit: func(ctx context.Context, t *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if t == nil || t.World == nil || t.World.TenantID != tenant || t.World.Seed != seed {
				return fmt.Errorf("intune devices tick does not match the admitted tenant world")
			}
			if !started {
				for i := range devices {
					devices[i].firstObserved = t.Now
				}
				started = true
			}
			for i := range p {
				v := &p[i]
				t.Emitter.CollectorInterval(v.collector)
				boundary := t.Now.Truncate(v.collector.Interval)
				if !boundary.After(v.last) {
					snapshots[i].Observe(t)
					continue
				}
				v.last = boundary
				t.Source(v.collector.Name)
				v.project(snapshots[i].Poll(t), v.collector.Transport, devices)
				if v.collector.Name == "intune.enrollment_events" {
					t.CompleteGraphWindow(ctx, v.collector.Name, boundary.Add(-enrollmentLag))
				} else {
					t.CompleteSource(ctx, v.collector.Name, nil)
				}
			}
			return nil
		},
	}, nil
}

type poll struct {
	collector common.Collector
	project   func(*common.Tick, common.Transport, []device)
	last      time.Time
}
