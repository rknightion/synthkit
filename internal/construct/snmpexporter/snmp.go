// SPDX-License-Identifier: AGPL-3.0-only

// Package snmpexporter renders the Prometheus scrape of a multi-target SNMP
// exporter. The generated module projections are pinned in signals/snmpexporter.md.
package snmpexporter

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/failuremode"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/promrw"
	"github.com/rknightion/synthkit/internal/state"
)

const (
	nearLimit   = "pdu_near_limit"
	kind        = "snmp_exporter"
	unreachable = "snmp_unreachable"
	authFailure = "snmp_v3_auth_failure"
	slowWalk    = "snmp_slow_walk"
)

// Config describes one Prometheus job polling independent targets.
type Config struct {
	// Job defaults to snmp.
	Job string `yaml:"job"`
	// Devices lists distinct targets. Environment fan-out would duplicate their series.
	Devices []Device `yaml:"devices"`
	meters  []Device
}

// Device selects the walks in one target scrape.
type Device struct {
	// ID is the instance label and network incident target. Reuse the topology device ID.
	ID string `yaml:"id"`
	// Modules selects if_mib, infrapower_pdu or both.
	Modules []string `yaml:"modules"`
	// Interfaces sets the if_mib port count (default 1, maximum 128).
	Interfaces int `yaml:"interfaces"`
	// Location supplies the required pduLocation lookup for infrapower_pdu.
	Location   string `yaml:"location"`
	rack, peer string
}

// Registration exposes a scrape-only substrate integration.
func Registration() core.ConstructReg {
	return core.ConstructReg{
		Kind: kind, Doc: "SNMP exporter target health, interface counters and InfraPower rack metering",
		Group: core.GroupIntegration, Scope: core.ScopeSubstrate,
		NewConfig: func() any { return &Config{} }, Build: build,
		FailureModes: []failuremode.Mode{
			{Name: nearLimit, Axis: "pdu", Help: "Shift rack load towards one of two metered feeds"},
			{Name: unreachable, Axis: failuremode.AxisNetwork, Help: "SNMP target times out"},
			{Name: authFailure, Axis: failuremode.AxisNetwork, Help: "SNMPv3 target rejects authentication"},
			{Name: slowWalk, Axis: failuremode.AxisNetwork, Help: "SNMP walks slow down but succeed"},
		},
	}
}

func (c *Config) job() string {
	if c.Job == "" {
		return "snmp"
	}
	return c.Job
}

// ResolveIntegration rejects collisions and unsupported walks during blueprint loading.
func (c *Config) ResolveIntegration(fx *fixture.Set) error {
	c.meters = nil
	if fx != nil && fx.GPU != nil {
		if c.Devices != nil {
			return fmt.Errorf("snmp_exporter devices cannot consume GPU selectors")
		}
		var err error
		c.meters, err = rackMeters(fx.GPU)
		if err != nil {
			return err
		}
	}
	if fx != nil && fx.Env != nil {
		return fmt.Errorf("snmp_exporter does not support environment fan-out")
	}
	if strings.TrimSpace(c.job()) == "" || len(c.targets()) == 0 {
		return fmt.Errorf("snmp_exporter requires a nonblank job and devices")
	}
	ids := map[string]bool{}
	for _, d := range c.targets() {
		if d.ID == "" || strings.ContainsAny(d.ID, "@/# \t\r\n") || strings.HasSuffix(d.ID, ":*") || ids[d.ID] {
			return fmt.Errorf("invalid or duplicate SNMP device id %q", d.ID)
		}
		ids[d.ID] = true
		if len(d.Modules) == 0 {
			return fmt.Errorf("SNMP device %q requires modules", d.ID)
		}
		for i, m := range d.Modules {
			if (m != "if_mib" && m != "infrapower_pdu") || slices.Contains(d.Modules[:i], m) {
				return fmt.Errorf("invalid or duplicate SNMP module %q", m)
			}
		}
		if d.Interfaces < 0 || d.Interfaces > 128 || (d.Interfaces != 0 && !slices.Contains(d.Modules, "if_mib")) {
			return fmt.Errorf("SNMP device %q: interfaces requires if_mib and a count from 0 to 128", d.ID)
		}
		if slices.Contains(d.Modules, "infrapower_pdu") != (strings.TrimSpace(d.Location) != "") {
			return fmt.Errorf("SNMP device %q: location must accompany infrapower_pdu", d.ID)
		}
	}
	return nil
}

func (c *Config) targets() []Device {
	if c.meters != nil {
		return c.meters
	}
	return c.Devices
}

// IdentityClaims prevents two blueprints from polling the same job and instance.
func (c *Config) IdentityClaims() [][2]string {
	var out [][2]string
	for _, d := range c.targets() {
		out = append(out, [2]string{"SNMP target", fmt.Sprintf("%q %q", c.job(), d.ID)})
	}
	return out
}

// FailureTargets lets incidents affect one poll without disrupting its neighbours.
func (c *Config) FailureTargets() []failuremode.Target {
	var out []failuremode.Target
	for _, d := range c.targets() {
		out = append(out, failuremode.Target{Name: d.ID, Axis: failuremode.AxisNetwork})
		if d.peer != "" {
			out = append(out, failuremode.Target{Name: "feed:" + d.ID, Axis: "pdu"})
		}
	}
	return out
}

type exporter struct {
	targets  []target
	topology *fixture.GPUTopology
}
type target struct {
	Device
	labels   map[string]string
	readings *state.State
	last     time.Time
	watts    float64
}

func build(cfg any, fx *fixture.Set) (core.Construct, error) {
	c, ok := cfg.(*Config)
	if !ok || c == nil {
		return nil, fmt.Errorf("snmp_exporter requires *Config")
	}
	if err := c.ResolveIntegration(fx); err != nil {
		return nil, err
	}
	e := &exporter{}
	if fx != nil && fx.GPU != nil {
		e.topology = fx.GPU.Topology
	}
	for _, d := range c.targets() {
		e.targets = append(e.targets, target{Device: d, labels: map[string]string{"job": c.job(), "instance": d.ID}, readings: state.NewState()})
	}
	return e, nil
}

func (*exporter) Kind() string                { return kind }
func (*exporter) Interval() time.Duration     { return time.Minute }
func (*exporter) Signals() []core.SignalClass { return []core.SignalClass{core.Metrics} }

func (e *exporter) Tick(ctx context.Context, now time.Time, w *core.World) error {
	if w == nil {
		return nil
	}
	if e.topology != nil {
		var eval fixture.GPUFailureEval
		if w.Shape != nil {
			eval = w.Shape.Eval
		}
		points, err := e.topology.RackReadings(now, eval)
		if err != nil {
			return err
		}
		for i := range e.targets {
			t := &e.targets[i]
			t.watts = t.feedPower(now, eval, points[t.rack].PowerW)
		}
	}
	var batch []promrw.Series
	for i := range e.targets {
		batch = append(batch, e.targets[i].poll(now, w.Shape)...)
	}
	if w.Metrics == nil {
		return nil
	}
	return w.Metrics.Write(ctx, batch)
}

func (t *target) poll(now time.Time, eng *shape.Engine) []promrw.Series {
	var timeout, denied, slow float64
	if eng != nil {
		_, timeout = eng.Eval(now, unreachable, t.ID)
		_, denied = eng.Eval(now, authFailure, t.ID)
		_, slow = eng.Eval(now, slowWalk, t.ID)
	}
	// Scrape reports survive errors. Do not collect retained device samples
	// on a failed scrape. The next successful poll sees elapsed counter growth.
	report := state.NewState()
	if timeout > 0 || denied > 0 {
		duration := 0.04 // immediate v3 rejection
		if timeout > 0 {
			duration = 10
		}
		report.Set("up", t.labels, 0)
		report.Set("scrape_duration_seconds", t.labels, duration)
		return report.Collect(now)
	}
	seconds := time.Minute.Seconds()
	if !t.last.IsZero() {
		seconds = max(0, now.Sub(t.last).Seconds())
	}
	t.last = now
	duration := 0.005
	for _, module := range t.Modules {
		labels := maps.Clone(t.labels)
		labels["module"] = module
		packets, pdus := 6, 6 // six InfraPower OIDs for one PDU
		switch module {
		case "if_mib":
			n := max(1, t.Interfaces)
			for port := 1; port <= n; port++ {
				t.port(now, eng, port, seconds)
			}
			pdus = 40 * n // approximate ifTable + ifXTable walk, including unprojected objects
			packets = 2 + (pdus+24)/25
		case "infrapower_pdu":
			t.meter(now, eng)
		}
		walk := (0.02 + float64(packets)*0.002) * (1 + 15*slow)
		total := walk + 0.001 + float64(pdus)*0.00001
		duration += total
		report.Set("snmp_scrape_walk_duration_seconds", labels, walk)
		report.Set("snmp_scrape_duration_seconds", labels, total)
		report.Set("snmp_scrape_packets_sent", labels, float64(packets))
		report.Set("snmp_scrape_packets_retried", labels, 0)
		report.Set("snmp_scrape_pdus_returned", labels, float64(pdus))
	}
	report.Set("up", t.labels, 1)
	report.Set("scrape_duration_seconds", t.labels, duration)
	return append(report.Collect(now), t.readings.Collect(now)...)
}

func (t *target) port(now time.Time, eng *shape.Engine, port int, seconds float64) {
	l := maps.Clone(t.labels)
	index := strconv.Itoa(port)
	l["ifIndex"] = index
	l["ifName"] = "eth" + strconv.Itoa(port-1)
	l["ifDescr"] = l["ifName"]
	l["ifAlias"] = "uplink-" + index
	// Lightly loaded gigabit interfaces, roughly 80/40 Mbit/s in/out.
	volume := seconds * 10_000_000
	if eng != nil {
		key := t.ID + "/" + index
		volume *= eng.Spread(key, 0.3) * eng.Wander(key, now, 0.15)
	}
	t.readings.Add("ifHCInOctets", l, math.Round(volume))
	t.readings.Add("ifHCOutOctets", l, math.Round(volume/2))
	t.readings.Add("ifInErrors", l, 0)
	t.readings.Add("ifOutErrors", l, 0)
	t.readings.Set("ifOperStatus", l, 1)
}

func (t *target) meter(now time.Time, eng *shape.Engine) {
	l := maps.Clone(t.labels)
	l["pduIndex"] = "1"
	l["pduName"] = t.ID
	l["pduLocation"] = t.Location
	// A 230 V single-phase feed at about 8 A, power factor 0.95.
	amps := 8.0
	if eng != nil {
		amps = math.Round(amps*eng.Wander(t.ID, now, 0.1)*10) / 10
	}
	watts := 230 * amps * 0.95
	if t.rack != "" {
		watts = t.watts
		amps = math.Round(watts/(230*0.95)*10) / 10
	}
	t.readings.Set("pduMainLoadVoltage", l, 230)
	t.readings.Set("pduMainLoadAmp", l, amps)
	t.readings.Set("pduMainActivePower", l, math.Round(watts*100)/100)
}
