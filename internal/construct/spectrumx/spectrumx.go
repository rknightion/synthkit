// SPDX-License-Identifier: AGPL-3.0-only

// Package spectrumx models Cumulus switch observations. See signals/fabric.md.
package spectrumx

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/failuremode"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"github.com/rknightion/synthkit/internal/sink/promrw"
	"github.com/rknightion/synthkit/internal/state"
	"github.com/rknightion/synthkit/internal/syslog"
)

type Config struct {
	Path string `yaml:"path"` // One metric route for every selected fabric, direct or netq.
}

var portName = regexp.MustCompile(`^swp[1-9][0-9]*$`)

func (c *Config) ResolveIntegration(fx *fixture.Set) error {
	if c == nil || (c.Path != "direct" && c.Path != "netq") {
		return fmt.Errorf("spectrumx: path must be direct or netq")
	}
	if fx == nil || fx.GPU == nil || fx.GPU.Topology == nil || len(fx.GPU.FabricNames) == 0 || len(fx.GPU.PoolNames)+len(fx.GPU.StorageClusterNames)+len(fx.GPU.SchedulerNames) > 0 {
		return fmt.Errorf("spectrumx: select gpu_fabrics only")
	}
	fabrics := fx.GPU.Fabrics()
	if len(fabrics) != len(fx.GPU.FabricNames) {
		return fmt.Errorf("spectrumx: explicitly select all connected fabrics")
	}
	for _, f := range fabrics {
		if len(f.Devices) == 0 {
			return fmt.Errorf("spectrumx: empty fabric %s", f.Name)
		}
		for _, d := range f.Devices {
			if (d.Kind != "leaf" && d.Kind != "spine") || d.Vendor != "NVIDIA" || d.OSVersion != "Cumulus Linux 5.16" || len(d.Ports) == 0 {
				return fmt.Errorf("spectrumx: %s requires an NVIDIA Cumulus Linux 5.16 leaf or spine with ports", d.Key)
			}
			for _, p := range d.Ports {
				if !portName.MatchString(p.Name) {
					return fmt.Errorf("spectrumx: %s requires physical swpN ports", d.Key)
				}
			}
		}
	}
	return nil
}

// CoversLocalGPUFault matches push sources without requiring unrelated SNMP collection.
func (c *Config) CoversLocalGPUFault(s *fixture.GPUSelection, mode, key string) bool {
	for _, f := range s.Fabrics() {
		if mode == "spectrumx_netq_outage" {
			if c.Path == "netq" && key == f.Key {
				return true
			}
			continue
		}
		for _, d := range f.Devices {
			if d.Key == key {
				return true
			}
		}
		for _, p := range f.Ports {
			if p.Key == key {
				return true
			}
		}
	}
	return false
}

func FailureModes() []failuremode.Mode {
	return append(fixture.GPUFailureModes("spectrumx"),
		failuremode.Mode{Name: "spectrumx_link_flap", Axis: fixture.AxisGPUPort, Help: "Carrier loss and recovery"},
		failuremode.Mode{Name: "spectrumx_optic_degradation", Axis: fixture.AxisGPUPort, Help: "Low transceiver voltage and symbol errors"},
		failuremode.Mode{Name: "spectrumx_psu_failure", Axis: fixture.AxisGPUSwitch, Help: "PSU fan failure"},
		failuremode.Mode{Name: "spectrumx_fan_failure", Axis: fixture.AxisGPUSwitch, Help: "Fan tray failure"},
		failuremode.Mode{Name: "spectrumx_netq_outage", Axis: fixture.AxisGPUFabric, Help: "NetQ forwarding gap, switch continues sampling"},
	)
}

type device struct {
	fabric   fixture.GPUFabric
	sw       fixture.GPUDevice
	ports    []fixture.GPUFabricPort
	routing  map[string]bool
	receiver *syslog.Receiver
	samples  *state.State
	previous map[string]bool
}

type construct struct {
	netq    bool
	devices []*device
	last    time.Time
}

func New(raw any, fx *fixture.Set) (core.Construct, error) {
	cfg, ok := raw.(*Config)
	if !ok {
		return nil, fmt.Errorf("spectrumx: invalid config")
	}
	if err := cfg.ResolveIntegration(fx); err != nil {
		return nil, err
	}
	c := &construct{netq: cfg.Path == "netq"}
	for _, f := range fx.GPU.Fabrics() {
		routing := map[string]bool{}
		for _, link := range f.Links {
			routing[link.APortKey] = true
			routing[link.BPortKey] = true
		}
		for _, sw := range f.Devices {
			receiver, err := syslog.New(syslog.Config{Receiver: "loki", Site: f.Site, Device: sw.Name, SourceType: "syslog"})
			if err != nil {
				return nil, err
			}
			d := &device{fabric: f, sw: sw, routing: routing, receiver: receiver, samples: state.NewState(), previous: map[string]bool{}}
			for _, p := range f.Ports {
				if p.DeviceKey == sw.Key {
					d.ports = append(d.ports, p)
				}
			}
			c.devices = append(c.devices, d)
		}
	}
	return c, nil
}

func (*construct) Kind() string { return "spectrumx" }
func (*construct) Signals() []core.SignalClass {
	return []core.SignalClass{core.OTLPMetrics, core.Logs}
}
func (*construct) Interval() time.Duration { return time.Minute }

type observation struct {
	at      time.Time
	seconds float64
	world   *core.World
}

func (o observation) intensity(mode string, keys ...string) float64 {
	var v float64
	if o.world.Shape != nil {
		for _, key := range keys {
			if active, i := o.world.Shape.Eval(o.at, mode, key); active {
				v = max(v, i)
			}
		}
	}
	return v
}

func (c *construct) Tick(ctx context.Context, now time.Time, w *core.World) error {
	if w == nil {
		return fmt.Errorf("spectrumx: world required")
	}
	if !c.last.IsZero() && !now.After(c.last) {
		return nil
	}
	o := observation{at: now, world: w}
	if !c.last.IsZero() {
		o.seconds = now.Sub(c.last).Seconds()
	}
	c.last = now
	var batch []otlp.MetricResource
	for _, d := range c.devices {
		if err := d.observe(ctx, o); err != nil {
			return err
		}
		if w.OTLPMetrics == nil || (c.netq && o.intensity("spectrumx_netq_outage", d.fabric.Key) > 0) {
			continue
		}
		batch = append(batch, d.resource(now, c.netq))
	}
	if len(batch) == 0 {
		return nil
	}
	return w.OTLPMetrics.Write(ctx, batch)
}

func (d *device) log(ctx context.Context, o observation, text string) error {
	if o.world.Logs == nil {
		return nil
	}
	return d.receiver.Receive(ctx, syslog.Message{Protocol: "rfc3164", Time: o.at, ObservedTime: o.at, Hostname: d.sw.Name, Raw: text, Text: text}, o.world)
}

func (d *device) observe(ctx context.Context, o observation) error {
	d.samples.Set("nvswitch_platform_environment_temp_current", map[string]string{"name": "Temp2", "description": "Port Ambient Sensor"}, 32)
	for _, sensor := range []struct{ kind, name, desc, event string }{
		{"fan", "Fan1", "Fan Tray 1, Fan 1", "Fan1(Fan Tray 1, Fan 1)"},
		{"psu", "PSU2", "Power Supply Unit 2", "PSU2Fan1(PSU2 Fan)"},
	} {
		bad := o.intensity("spectrumx_"+sensor.kind+"_failure", d.sw.Key) > 0
		value, status := 1.0, "OK"
		if bad {
			value, status = 3, "BAD"
		}
		d.samples.Set("nvswitch_platform_environment_"+sensor.kind+"_state", map[string]string{"name": sensor.name, "description": sensor.desc}, value)
		if prev, seen := d.previous[sensor.name]; !seen || prev != bad {
			old := "UNKNOWN"
			if seen {
				old = "OK"
				if prev {
					old = "BAD"
				}
			}
			if err := d.log(ctx, o, fmt.Sprintf("/usr/sbin/smond : : %s: state changed from %s to %s", sensor.event, old, status)); err != nil {
				return err
			}
			d.previous[sensor.name] = bad
		}
	}
	for _, p := range d.ports {
		down := o.intensity("spectrumx_link_flap", p.Key) > 0
		if down != d.previous[p.Key] {
			direction := "up"
			if down {
				direction = "down"
			}
			lines := []string{fmt.Sprintf("switchd[5692]: nic.c:213 nic_set_carrier: %s: setting kernel carrier: %s", p.Name, direction),
				fmt.Sprintf("switchd[5692]: netlink.c:291 libnl: %s, family 0, ifi 20, oper %s", p.Name, direction)}
			if down && d.routing[p.Key] {
				lines = append(lines, fmt.Sprintf("bgpd[3000]: %%ADJCHANGE: neighbor %s Down BGP Notification send", p.Name))
			}
			for _, line := range lines {
				if err := d.log(ctx, o, line); err != nil {
					return err
				}
			}
		}
		d.port(o, p, down)
		d.previous[p.Key] = down
	}
	return nil
}

func (d *device) port(o observation, p fixture.GPUFabricPort, down bool) {
	iface := map[string]string{"interface": p.Name}
	speed, oper, flap := p.SpeedGbps*1e9, 1.0, 0.0
	if down {
		speed, oper = 0, 2
		if !d.previous[p.Key] {
			flap = 1
		}
	}
	d.samples.Set("nvswitch_interface_oper_state", iface, oper)
	d.samples.Set("nvswitch_interface_oper_aggregate_speed", iface, speed)
	d.samples.Add("nvswitch_interface_carrier_down_changes_total", iface, flap)
	optic := o.intensity("spectrumx_optic_degradation", p.Key)
	number := strings.TrimPrefix(p.Name, "swp")
	d.samples.Set("nvswitch_platform_transceiver_voltage", map[string]string{"port": number, "name": "transceiver" + number}, 3.23-0.5*optic)
	if down {
		optic = 0
	}
	errors := o.seconds * optic
	d.samples.Add("nvswitch_interface_dot3_stats_symbol_errors", iface, errors)
	d.samples.Add("nvswitch_interface_if_in_errors", iface, errors)
	// A steady tenth of line rate, with one modelled traffic class.
	octets := speed * 0.1 * o.seconds / 8
	d.samples.Add("nvswitch_interface_if_out_octets", iface, octets)
	var storm float64
	if d.fabric.Role == "backend" && !down {
		storm = o.intensity("gpu_backend_congestion", d.fabric.Key, d.sw.Key, p.Key)
	}
	d.samples.Add("nvswitch_interface_if_in_discards", iface, storm*o.seconds)
	if d.fabric.Role != "backend" {
		return
	}
	tc := map[string]string{"interface": p.Name, "tc": "3"}
	pg := map[string]string{"interface": p.Name, "pg": "3"}
	d.samples.Add("nvswitch_interface_tc_tx_octet", tc, octets)
	d.samples.Add("nvswitch_interface_pg_rx_octet", pg, octets)
	d.samples.Set("nvswitch_interface_shared_buffer_port_tc_curr_occupancy", tc, 4096*storm)
	d.samples.Set("nvswitch_interface_shared_buffer_port_pg_curr_occupancy", pg, 2048*storm)
	d.samples.Add("nvswitch_interface_tc_tx_ecn_marked_tc", tc, 100*storm*o.seconds)
	// A full storm blocks transmission for 1% of the sample interval, in ns.
	d.samples.Add("nvswitch_interface_tx_wait", iface, 1e7*storm*o.seconds)
	d.samples.Add("nvswitch_interface_sp_rx_pause", iface, 10*storm*o.seconds)
	d.samples.Add("nvswitch_interface_dot3_in_pause_frames", iface, 10*storm*o.seconds)
	d.samples.Add("nvswitch_interface_dot3_out_pause_frames", iface, 5*storm*o.seconds)
}

func whitelisted(name string) bool {
	switch name {
	case "nvswitch_interface_oper_state", "nvswitch_interface_carrier_down_changes_total", "nvswitch_interface_dot3_stats_symbol_errors",
		"nvswitch_interface_tc_tx_octet", "nvswitch_interface_pg_rx_octet", "nvswitch_interface_tc_tx_ecn_marked_tc",
		"nvswitch_interface_dot3_in_pause_frames", "nvswitch_interface_dot3_out_pause_frames", "nvswitch_interface_tx_wait":
		return true
	}
	return false
}

func (d *device) resource(now time.Time, netq bool) otlp.MetricResource {
	r := otlp.MetricResource{Attrs: map[string]any{"net.host.name": d.sw.Name}, PreserveEmptyScope: true}
	byName := map[string]int{}
	series := d.samples.Collect(now)
	slices.SortFunc(series, func(a, b promrw.Series) int {
		if a.Name != b.Name {
			return strings.Compare(a.Name, b.Name)
		}
		return strings.Compare(state.LabelSig(a.Labels), state.LabelSig(b.Labels))
	})
	for _, s := range series {
		if netq && !whitelisted(s.Name) {
			continue
		}
		idx, ok := byName[s.Name]
		if !ok {
			idx = len(r.Metrics)
			byName[s.Name] = idx
			r.Metrics = append(r.Metrics, otlp.Metric{Name: s.Name, Kind: otlp.MetricGauge})
		}
		attrs := map[string]any{}
		for k, v := range s.Labels {
			attrs[k] = v
		}
		m := &r.Metrics[idx]
		m.Numbers = append(m.Numbers, otlp.NumberPoint{Attrs: attrs, Value: s.Value, Time: now})
	}
	return r
}
