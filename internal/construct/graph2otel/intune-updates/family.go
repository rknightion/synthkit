// SPDX-License-Identifier: AGPL-3.0-only

// Package intuneupdates owns the graph2otel intune-updates family.
package intuneupdates

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Config gates the intune-updates family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

var autopilotRegistration = common.Collector{Name: "intune.autopilot", Transport: common.TransportGraph, Interval: 30 * time.Minute}

// Build registers only the Autopilot interval for callers without a world.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, autopilotRegistration), nil
}

// BuildWithRoster binds update and Autopilot reports to the runner’s tenant.
// The roster must be its exact devicefacts.NewRoster prefix. An empty roster
// leaves managed-device references absent without dropping observations.
func (c Config) BuildWithRoster(w *common.World, roster []devicefacts.Device) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	expected, err := devicefacts.NewRoster(w, len(roster))
	if err != nil {
		return common.Family{}, fmt.Errorf("intune-updates: %w", err)
	}
	if !slices.Equal(roster, expected) {
		return common.Family{}, fmt.Errorf("intune-updates roster does not match the tenant census prefix")
	}
	targets := make(reportTargets, len(expected))
	for i, row := range expected {
		targets[i] = reportTarget{id: row.IntuneID, name: row.Name, upn: w.Users[i].UPN}
	}
	return build(w, windowsFleet(w), targets), nil
}

func build(world *common.World, fleet []device, targets reportTargets) common.Family {
	collectors := []common.Collector{
		autopilotRegistration,
		{Name: "intune.updates", Transport: common.TransportGraph, Interval: 30 * time.Minute},
		{Name: "intune.windows_updates", Transport: common.TransportGraph, Interval: time.Hour},
		{Name: "intune.autopilot_events", Transport: common.TransportGraph, Interval: 20 * time.Minute},
		{Name: "intune.autopilot_deployment", Transport: common.TransportReportExport, Interval: 6 * time.Hour},
		{Name: "intune.autopilot_deployment_apps", Transport: common.TransportReportExport, Interval: 6 * time.Hour},
		{Name: "intune.autopilot_deployment_scripts", Transport: common.TransportReportExport, Interval: 6 * time.Hour},
		{Name: "intune.driver_update_summary", Transport: common.TransportReportExport, Interval: 6 * time.Hour},
		{Name: "intune.feature_update_devices", Transport: common.TransportReportExport, Interval: 6 * time.Hour},
		{Name: "intune.feature_update_summary", Transport: common.TransportReportExport, Interval: 6 * time.Hour},
		{Name: "intune.quality_update_summary", Transport: common.TransportReportExport, Interval: 6 * time.Hour},
	}
	lastPoll := map[time.Duration]time.Time{}
	var halfHourly, hourly, reports common.GaugeSnapshot
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit: func(ctx context.Context, t *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if t.World != world {
				return fmt.Errorf("intune-updates family is bound to another world")
			}
			for _, collector := range collectors {
				t.Emitter.CollectorInterval(collector)
			}
			// Snapshots are observations, not history. When a tick jumps across
			// polls, collect one current snapshot, not backdated copies.
			due := func(interval time.Duration) bool {
				slot := t.Now.Truncate(interval)
				if last, ok := lastPoll[interval]; ok && !slot.After(last) {
					return false
				}
				lastPoll[interval] = slot
				return true
			}
			if due(30 * time.Minute) {
				poll := halfHourly.Poll(t)
				t.Source("intune.autopilot")
				t.Rows(len(fleet))
				autopilot(poll, fleet)
				t.CompleteSource(ctx, "intune.autopilot", nil)
				t.Source("intune.updates")
				t.Rows(6) // Two rings, one feature profile, two quality objects and a driver profile.
				updates(poll, fleet)
				t.CompleteSource(ctx, "intune.updates", nil)
			} else {
				halfHourly.Observe(t)
			}
			if due(time.Hour) {
				t.Source("intune.windows_updates")
				windowsUpdates(hourly.Poll(t))
				t.CompleteSource(ctx, "intune.windows_updates", nil)
			} else {
				hourly.Observe(t)
			}
			if due(6 * time.Hour) {
				poll := reports.Poll(t)
				deploymentReports(poll, fleet, targets)
				updateReports(poll, fleet, targets)
				for _, c := range collectors {
					if c.Transport == common.TransportReportExport {
						t.CompleteSource(ctx, c.Name, nil)
					}
				}
			} else {
				reports.Observe(t)
			}
			if due(20 * time.Minute) {
				t.Source("intune.autopilot_events")
				autopilotEvents(t, fleet, targets)
				t.CompleteGraphWindow(ctx, "intune.autopilot_events", t.Now.Truncate(20*time.Minute))
			}
			return nil
		},
	}
}

type counts map[[4]string]int

func (c counts) add(value int, labels ...string) {
	var key [4]string
	copy(key[:], labels)
	c[key] += value
}

func gauge(t *common.Tick, name, unit string, value float64, attrs map[string]any) {
	t.Emitter.Metric(otlp.Metric{Name: name, Unit: unit, Kind: otlp.MetricGauge,
		Numbers: []otlp.NumberPoint{{Time: t.Now, Value: value, Attrs: attrs}}})
}

func (c counts) emit(t *common.Tick, name, unit string, dimensions ...string) {
	if len(c) == 0 {
		return
	}
	keys := slices.SortedFunc(maps.Keys(c), func(a, b [4]string) int {
		return slices.CompareFunc(a[:], b[:], cmp.Compare[string])
	})
	points := make([]otlp.NumberPoint, 0, len(keys))
	for _, key := range keys {
		attrs := make(map[string]any, len(dimensions))
		for i, k := range dimensions {
			attrs[k] = key[i]
		}
		points = append(points, otlp.NumberPoint{Time: t.Now, Value: float64(c[key]), Attrs: attrs})
	}
	t.Emitter.Metric(otlp.Metric{Name: name, Unit: unit, Kind: otlp.MetricGauge, Numbers: points})
}

func snapshot(t *common.Tick, transport common.Transport, name, body string, severity otlp.Severity, attrs map[string]any) {
	if transport == common.TransportReportExport || name == "intune.windows_update_policy" || name == "intune.windows_update_deployment" {
		t.Rows(1)
	}
	t.Emitter.Log(transport, otlp.LogRecord{EventName: name, Body: body, Severity: severity, Attrs: attrs})
}

func timestamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
