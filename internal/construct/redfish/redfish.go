// SPDX-License-Identifier: AGPL-3.0-only

// Package redfish models the SAPCC exporter and iDRAC fault notifications.
package redfish

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/failuremode"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/sink/promrw"
	"github.com/rknightion/synthkit/internal/syslog"
)

// Config selects a synthetic BMC inventory for a compute pool.
type Config struct {
	Profile         string `yaml:"profile"`          // idrac (default), Dell iDRAC on H100 HGX nodes.
	ServerModel     string `yaml:"server_model"`     // Required synthetic server model.
	FirmwareVersion string `yaml:"firmware_version"` // Required installed iDRAC version.
}

// ResolveIntegration validates the same profile at blueprint load and construction.
func (c *Config) ResolveIntegration(fx *fixture.Set) error {
	if c == nil || (c.Profile != "" && c.Profile != "idrac") || c.ServerModel == "" || c.FirmwareVersion == "" {
		return fmt.Errorf("redfish: idrac profile requires server_model and firmware_version")
	}
	if fx == nil || fx.GPU == nil || len(fx.GPU.Nodes()) == 0 || len(fx.GPU.FabricNames)+len(fx.GPU.SchedulerNames)+len(fx.GPU.StorageClusterNames) != 0 {
		return fmt.Errorf("redfish: select compute pools only")
	}
	for _, n := range fx.GPU.Nodes() {
		b := n.BMC
		if b.Kind != "bmc" || b.Name == "" || b.Collection != nil || (b.Vendor != "" && b.Vendor != "Dell") || (b.Model != "" && b.Model != "iDRAC") || (b.OSVersion != "" && b.OSVersion != c.FirmwareVersion) {
			return fmt.Errorf("redfish: incompatible BMC on %s", n.Key)
		}
		if n.Operating.Constraints == nil || n.Operating.Constraints.DriverVersion != "595.91.07" {
			return fmt.Errorf("redfish: H100 HGX operating constraints for driver 595.91.07 required")
		}
	}
	return fixture.RequireGPUFaultProfile(fx.GPU, "595.91.07")
}

type construct struct {
	cfg      Config
	topology *fixture.GPUTopology
	targets  map[string]*target
}

type target struct {
	node     *fixture.GPUNode
	receiver *syslog.Receiver
	previous faults
}

type faults struct{ psu, fan, drive bool }

// New binds a receiver to each selected BMC's inventory identity.
func New(raw any, fx *fixture.Set) (core.Construct, error) {
	cfg, ok := raw.(*Config)
	if !ok {
		return nil, fmt.Errorf("redfish: config required")
	}
	if err := cfg.ResolveIntegration(fx); err != nil {
		return nil, err
	}
	c := &construct{cfg: *cfg, topology: fx.GPU.Topology, targets: map[string]*target{}}
	for _, n := range fx.GPU.Nodes() {
		rx, err := syslog.New(syslog.Config{Receiver: "loki", Site: n.Site, Device: n.BMC.Name, SourceType: "idrac"})
		if err != nil {
			return nil, err
		}
		c.targets[n.Key] = &target{node: n, receiver: rx}
	}
	return c, nil
}

func (*construct) Kind() string                { return "redfish" }
func (*construct) Signals() []core.SignalClass { return []core.SignalClass{core.Metrics, core.Logs} }
func (*construct) Interval() time.Duration     { return time.Minute }

// FailureModes adds node-local BMC faults to shared rack and node effects.
func FailureModes() []failuremode.Mode {
	return append(fixture.GPUFailureModes("redfish"),
		failuremode.Mode{Name: "redfish_psu_failure", Axis: fixture.AxisGPUNode, Help: "Loss of input power on the first supply"},
		failuremode.Mode{Name: "redfish_fan_failure", Axis: fixture.AxisGPUNode, Help: "Critical cooling fan health"},
		failuremode.Mode{Name: "redfish_drive_fault", Axis: fixture.AxisGPUNode, Help: "Fault detected on the first drive"},
		failuremode.Mode{Name: "redfish_unreachable", Axis: fixture.AxisGPUNode, Help: "BMC poll failed"},
	)
}

func (c *construct) Tick(ctx context.Context, now time.Time, w *core.World) error {
	var eval fixture.GPUFailureEval
	if w.Shape != nil {
		eval = w.Shape.Eval
	}
	allocation := fixture.GPUAllocationPlan(c.topology, now, eval)
	physical, err := fixture.GPUOperatingPoints(c.topology, allocation)
	if err != nil {
		return err
	}
	var out []promrw.Series
	for _, point := range physical.Nodes {
		t := c.targets[point.NodeKey]
		if t == nil {
			continue
		}
		active := func(mode string) bool {
			if eval == nil {
				return false
			}
			on, i := eval(now, mode, point.NodeKey)
			return on && i > 0
		}
		f := faults{active("redfish_psu_failure"), active("redfish_fan_failure"), active("redfish_drive_fault")}
		// Remote syslog is independent of the exporter's ability to poll the API.
		if w.Logs != nil {
			if err := t.events(ctx, w, now, f); err != nil {
				return err
			}
		}
		if w.Metrics == nil {
			continue
		}
		temp := t.node.Operating.AmbientTempC
		for _, fault := range allocation.Faults {
			if fault.Mode != "gpu_cooling_fault" {
				continue
			}
			x, _ := c.topology.Target(fault.Target)
			if x.Key == t.node.RackKey || slices.Contains(x.ParentKeys, t.node.RackKey) {
				temp = max(temp, t.node.Operating.AmbientTempC+t.node.Operating.CoolingFaultRiseC*fault.Intensity)
			}
		}
		out = append(out, c.cfg.poll(now, t.node, point.PowerW, temp, f, active("redfish_unreachable"))...)
	}
	if len(out) == 0 {
		return nil
	}
	return w.Metrics.Write(ctx, out)
}

func (t *target) events(ctx context.Context, w *core.World, now time.Time, f faults) error {
	send := func(text string) error {
		return t.receiver.Receive(ctx, syslog.Message{Raw: "<171>" + text, Protocol: "rfc3164", Priority: 171, Time: now, ObservedTime: now, Text: text, SourceIP: t.node.BMC.ManagementIP}, w)
	}
	if f.psu && !t.previous.psu {
		if err := send("Severity: Critical, Category: System Health, MessageID: PSU0003, Message: The power input for power supply 1 is lost."); err != nil {
			return err
		}
		t.previous.psu = true
	}
	if f.drive && !t.previous.drive {
		if err := send("Severity: Critical, Category: System Health, MessageID: PDR1001, Message: Fault detected on drive 1 in disk drive bay 0."); err != nil {
			return err
		}
	}
	t.previous = f
	return nil
}

func indicator(on bool) float64 {
	if on {
		return 1
	}
	return 0
}

func (c Config) poll(now time.Time, n *fixture.GPUNode, watts, temp float64, f faults, down bool) []promrw.Series {
	var out []promrw.Series
	base := map[string]string{"host": n.BMC.Name}
	gauge := func(name string, v float64, extra map[string]string) {
		labels := maps.Clone(base)
		maps.Copy(labels, extra)
		out = append(out, promrw.Series{Name: name, Kind: promrw.KindGauge, Labels: labels, T: now, Value: v})
	}
	gauge("redfish_up", indicator(!down), nil)
	if down {
		gauge("redfish_response_duration_seconds", 10, nil)
		return out
	}
	gauge("redfish_response_duration_seconds", 0.04, nil)
	base["server_manufacturer"] = "Dell"
	base["server_model"] = c.ServerModel
	base["server_serial"] = n.Serial
	gauge("redfish_health_scrape_duration_seconds", 1.2, nil)
	gauge("redfish_firmware_scrape_duration_seconds", 0.8, nil)
	gauge("redfish_performance_scrape_duration_seconds", 0.65, nil)
	gauge("redfish_powerstate", 1, nil)
	gauge("redfish_power", watts, map[string]string{"type": "PowerConsumedWatts", "id": "0"})
	gauge("redfish_temperature", temp, map[string]string{"type": "Inlet"})
	gauge("redfish_firmware", 1, map[string]string{"item_name": "iDRAC", "item_id": "Installed-iDRAC", "item_manufacturer": "Dell", "serial": "n/a", "version": c.FirmwareVersion})
	health := func(kind, name, id, serial string, failed bool, extra map[string]string) {
		labels := map[string]string{"device_type": kind, "device_name": name, "id": id, "serial": serial}
		maps.Copy(labels, extra)
		gauge("redfish_health", indicator(failed), labels)
	}
	health("system", "summary", "summary", "n/a", f.psu || f.fan || f.drive, nil)
	health("chassis", "Chassis", "1", n.Serial, f.psu || f.fan, nil)
	health("powersupply", "Power Supply 1", "1", "n/a", f.psu, map[string]string{"device_model": "PSU-A"})
	health("fan", "Fan 1", "1", "n/a", f.fan, nil)
	health("disk", "Drive 1", "1", "n/a", f.drive, map[string]string{"controller_id": "Controller 0", "disk_type": "SSD", "disk_protocol": "NVMe", "disk_capacity": "1920000000000", "device_manufacturer": "Example", "disk_model": "SSD-A"})
	return out
}
