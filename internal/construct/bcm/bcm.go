// SPDX-License-Identifier: AGPL-3.0-only

// Package bcm projects selected compute nodes into a CMDaemon scrape.
package bcm

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/failuremode"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

// Config identifies one synthetic head node.
type Config struct {
	HeadNode      string `yaml:"head_node"`      // Required synthetic hostname for the exporter instance. No connection is made.
	ForwardAlerts bool   `yaml:"forward_alerts"` // Emit synthetic Alertmanager webhook logs for selected NVL72 rack leaks and domain degradation.
}

var hostname = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

// IdentityClaims keeps the scrape series unique across enabled blueprints.
func (cfg *Config) IdentityClaims() [][2]string {
	return [][2]string{{"bcm head node", cfg.HeadNode}}
}

// ResolveIntegration validates selection and label uniqueness before loading.
func (cfg *Config) ResolveIntegration(fx *fixture.Set) error {
	if cfg == nil || !hostname.MatchString(cfg.HeadNode) {
		return fmt.Errorf("bcm: head_node must be a synthetic hostname")
	}
	if fx == nil || fx.GPU == nil || len(fx.GPU.Nodes()) == 0 {
		return fmt.Errorf("bcm: select at least one compute pool")
	}
	names := map[string]bool{}
	for _, r := range fx.GPU.Racks() {
		if r.Cooling != "liquid" {
			continue
		}
		if names[r.Name] {
			return fmt.Errorf("bcm: duplicate liquid rack name %q", r.Name)
		}
		names[r.Name] = true
	}
	return nil
}

type exporter struct {
	instance      string
	forwardAlerts bool
	nodes         []*fixture.GPUNode
	racks         []fixture.GPURack
	cdus          map[string][]string
	topology      *fixture.GPUTopology
	equipment     []fixture.GPUDevice
	shelves       map[string]int
	loops         map[string]int
	domains       map[string]fixture.NVLinkDomain
}

// New binds a single exporter to the selected nodes and their cooling devices.
func New(raw any, fx *fixture.Set) (core.Construct, error) {
	cfg, _ := raw.(*Config)
	if err := cfg.ResolveIntegration(fx); err != nil {
		return nil, err
	}
	e := &exporter{instance: cfg.HeadNode + ":8081", nodes: fx.GPU.Nodes(), racks: fx.GPU.Racks(), cdus: map[string][]string{}}
	e.topology = fx.GPU.Topology
	e.forwardAlerts = cfg.ForwardAlerts
	e.shelves, e.loops = map[string]int{}, map[string]int{}
	for _, d := range fx.GPU.FacilityDevices() {
		switch d.Kind {
		case "cdu":
			e.loops[d.RackKey]++
		case "power_shelf":
			e.shelves[d.RackKey]++
		default:
			continue
		}
		e.equipment = append(e.equipment, d)
	}
	e.domains = fx.GPU.CompleteNVL72Domains()
	for _, d := range fx.GPU.Devices() {
		if d.Kind == "cdu" {
			e.cdus[d.RackKey] = append(e.cdus[d.RackKey], d.Key)
		}
	}
	return e, nil
}

func (*exporter) Kind() string { return "bcm" }
func (e *exporter) Signals() []core.SignalClass {
	if e.forwardAlerts {
		return []core.SignalClass{core.Metrics, core.Logs}
	}
	return []core.SignalClass{core.Metrics}
}
func (*exporter) Interval() time.Duration { return time.Minute }

const expired = "bcm_certificate_expired"

// FailureModes adds scrape loss to the shared physical failures.
func FailureModes() []failuremode.Mode {
	return append(fixture.GPUFailureModes("bcm"),
		failuremode.Mode{Name: expired, Axis: fixture.AxisGPURack, Help: "A selected rack identifies the exporter whose client certificate expired"},
		failuremode.Mode{Name: "bcm_node_down", Axis: fixture.AxisGPUNode, Help: "CMDaemon reports the selected node down"})
}

func (e *exporter) Tick(ctx context.Context, now time.Time, w *core.World) error {
	if w == nil {
		return nil
	}
	active := func(mode, key string) bool {
		if w.Shape == nil || key == "" {
			return false
		}
		on, i := w.Shape.Eval(now, mode, key)
		return on && i > 0
	}
	if e.forwardAlerts && w.Logs != nil {
		if err := e.writeAlerts(ctx, now, w.Logs, active); err != nil {
			return err
		}
	}
	if w.Metrics == nil {
		return nil
	}
	target := map[string]string{"job": "external-bcmexporter", "instance": e.instance}
	rows := []promrw.Series{{Name: "up", Labels: target, T: now, Value: 1}}
	for _, r := range e.racks {
		if active(expired, r.Key) {
			rows[0].Value = 0
			return w.Metrics.Write(ctx, rows)
		}
	}
	cooling, leak := map[string]bool{}, map[string]bool{}
	counts := map[string]float64{}
	for _, r := range e.racks {
		cooling[r.Key] = active("gpu_cooling_fault", r.Key)
		if r.Cooling != "liquid" {
			continue
		}
		counts[r.Key] = 0
		leak[r.Key] = active("gpu_leak_detected", r.Key)
		for _, key := range e.cdus[r.Key] {
			cooling[r.Key] = cooling[r.Key] || active("gpu_cooling_fault", key)
			leak[r.Key] = leak[r.Key] || active("gpu_leak_detected", key)
		}
	}
	downNodes := map[string]int{}
	for _, n := range e.nodes {
		labels := maps.Clone(target)
		labels["hostname"] = n.Node.Hostname
		add := func(name, param string, value float64) {
			l := maps.Clone(labels)
			if name == "rf_leakdetector" {
				l["base_type"], l["category"], l["type"] = "Device", "default", "PhysicalNode"
			}
			if param != "" {
				l["parameter"] = param
			}
			rows = append(rows, promrw.Series{Name: name, Labels: l, T: now, Value: value})
		}
		down := active("bcm_node_down", n.Key) || active("gpu_node_drain", n.Key) || active("gpu_node_drain", n.RackKey) || active("gpu_node_drain", n.TrayKey)
		var status, alerts float64
		if down {
			downNodes[n.RackKey]++
			status = 1
			alerts++
		}
		if cooling[n.RackKey] {
			alerts++
		}
		if _, liquid := counts[n.RackKey]; liquid {
			var detected float64
			if leak[n.RackKey] {
				detected = 1
				counts[n.RackKey]++
				alerts++
			}
			add("rf_leakdetector", "Chassis_0_LeakDetector_1_ColdPlate", detected)
		}
		add("devicestatus", "", status)
		add("alertlevel", "count", alerts)
		if !down {
			// Quiet node examples from BCM 11 monitoring §10.6.2.1.
			add("loadone", "", 0.04)
			add("blockedprocesses", "", 0)
		}
	}
	for _, r := range e.racks {
		if count, liquid := counts[r.Key]; liquid {
			l := maps.Clone(target)
			l["base_type"], l["name"] = "Rack", r.Name
			rows = append(rows, promrw.Series{Name: "deviceswithleaks", Labels: l, T: now, Value: count})
		}
	}
	if len(e.equipment) > 0 {
		var eval fixture.GPUFailureEval
		if w.Shape != nil {
			eval = w.Shape.Eval
		}
		points, err := e.topology.RackReadings(now, eval)
		if err != nil {
			return err
		}
		for _, d := range e.equipment {
			p := points[d.RackKey]
			add := func(name string, value float64) {
				l := maps.Clone(target)
				l["hostname"] = d.Name
				rows = append(rows, promrw.Series{Name: name, Labels: l, T: now, Value: value})
			}
			if d.Kind == "power_shelf" {
				add("rf_summary_metrics_power", p.PowerW/float64(e.shelves[d.RackKey]))
			} else if p.FlowLPM != nil {
				add("cduliquidflow", *p.FlowLPM/float64(e.loops[d.RackKey]))
				add("cduliquidsupplytemperature", *p.SupplyTempC)
				add("cduliquidreturntemperature", *p.ReturnTempC)
			}
		}
	}
	if len(e.domains) > 0 {
		rows = append(rows, e.nvlink(now, target, active, downNodes)...)
	}
	return w.Metrics.Write(ctx, rows)
}
