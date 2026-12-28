// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func spectrumFixture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../../e2e/fixtures/spectrumx.yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSpectrumXPublicLoader(t *testing.T) {
	src := spectrumFixture(t)
	scenario := func(mode, target string) string {
		return fmt.Sprintf("\nscenarios:\n  - name: fault\n    effects:\n      - {mode: %s, target: %q}\n", mode, target)
	}
	flap := scenario("spectrumx_link_flap", "port:backend-a/backend-leaf-a/swp1")
	outage := scenario("spectrumx_netq_outage", "fabric:backend-a")
	netq := strings.Replace(src, "path: direct", "path: netq", 1)
	for _, s := range []string{src + flap, netq + outage, src + scenario("spectrumx_psu_failure", "switch:frontend-a/frontend-spine")} {
		if _, err := blueprint.Load([]byte(s), Catalog()); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []string{
		strings.Replace(src, "path: direct", "path: [direct, netq]", 1),
		strings.Replace(src, "path: direct", "path: both", 1),
		strings.Replace(src, "path: direct", "path: direct\n    path: netq", 1),
		strings.Replace(src, "Cumulus Linux 5.16", "Cumulus Linux 5.15", 1),
		strings.Replace(src, "[frontend-a, backend-a]", "[frontend-a]", 1) + flap,
		src + outage, src + scenario("gpu_backend_congestion", "fabric:frontend-a"),
	} {
		if _, err := blueprint.Load([]byte(s), Catalog()); err == nil {
			t.Fatal("invalid spectrumx route, device or target admitted")
		}
	}
	disabled := strings.Replace(src, "path: direct", "enabled: false\n    path: ignored", 1)
	res, err := blueprint.Load([]byte(disabled), Catalog())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range res.Constructs {
		if c.Kind == "spectrumx" {
			t.Fatal("disabled integration built")
		}
	}
}

type spectrumRun struct {
	r    *Runner
	sink *otlp.MetricsSink
	logs *coretest.LogCapture
}

func newSpectrumRun(t *testing.T, path string) *spectrumRun {
	t.Helper()
	reg := Catalog()
	res, err := blueprint.Load([]byte(strings.Replace(spectrumFixture(t), "path: direct", "path: "+path, 1)), reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
		t.Fatal(err)
	}
	sink := otlp.NewMetrics("", "", "", true)
	sink.Capture = true
	logs := &coretest.LogCapture{}
	r := New(Sinks{Metrics: &coretest.MetricCapture{}, OTLPMetrics: sink, Logs: logs}, reg, Options{SendShards: 1, SendCapacity: 20000, SendBatchMax: 1000})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	return &spectrumRun{r, sink, logs}
}

type fabricFrame map[string]map[string]float64

func (f fabricFrame) check(t *testing.T, device, key string, want float64) {
	t.Helper()
	if v, ok := f[device][key]; !ok || v != want {
		t.Fatalf("%s %s got %g present=%v, want %g", device, key, v, ok, want)
	}
}

func (s *spectrumRun) tick(t *testing.T, sec int64, faults map[string]string) fabricFrame {
	t.Helper()
	now := time.Unix(1800000000+sec, 0).UTC()
	ctl := control.State{VolumeMultiplier: 1, Failures: map[string]control.FailureSetting{}}
	for mode, target := range faults {
		ctl.Failures[mode] = control.FailureSetting{Enabled: true, Intensity: 1, Scope: target}
	}
	s.r.ApplyControl(ctl)
	start := len(s.sink.Captured())
	if err := s.r.RunOnce(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	frame := fabricFrame{}
	for _, r := range s.sink.Captured()[start:] {
		host, ok := r.Attrs["net.host.name"].(string)
		if !ok {
			continue
		}
		if len(r.Attrs) != 1 || frame[host] != nil || r.Producer != "otlp-native" || !r.PreserveEmptyScope {
			t.Fatalf("duplicate route or wrong resource for %s: %+v", host, r.Attrs)
		}
		frame[host] = map[string]float64{}
		for _, m := range r.Metrics {
			if m.Kind != otlp.MetricGauge || len(m.Numbers) == 0 {
				t.Fatalf("invalid gauge %s", m.Name)
			}
			for _, p := range m.Numbers {
				if !p.Time.Equal(now) || !p.Start.IsZero() {
					t.Fatalf("wrong gauge clock %v", p)
				}
				key := m.Name
				if iface, ok := p.Attrs["interface"].(string); ok {
					key += "/" + iface
				} else if port, ok := p.Attrs["port"].(string); ok {
					key += "/" + port
				}
				if _, dup := frame[host][key]; dup {
					t.Fatalf("duplicate sample %s %s", host, key)
				}
				frame[host][key] = p.Value
			}
		}
	}
	return frame
}

func TestSpectrumXPathExclusivity(t *testing.T) {
	for _, path := range []string{"direct", "netq"} {
		f := newSpectrumRun(t, path).tick(t, 0, nil)
		if len(f) != 5 {
			t.Fatalf("%s switches=%d", path, len(f))
		}
		for host, points := range f {
			backend := strings.HasPrefix(host, "backend-")
			n := map[string]int{"frontend-leaf-a": 3, "frontend-spine": 1, "backend-leaf-a": 2, "backend-leaf-b": 2, "backend-spine": 2}[host]
			if n == 0 {
				t.Fatalf("unknown host %q", host)
			}
			perPort, platform := 8, 3
			if backend {
				perPort += 9
			}
			if path == "netq" {
				perPort, platform = 3, 0
				if backend {
					perPort = 9
				}
			}
			if len(points) != n*perPort+platform {
				t.Fatalf("%s %s got %d points, want %d", path, host, len(points), n*perPort+platform)
			}
			for key := range points {
				name, _, _ := strings.Cut(key, "/")
				switch name {
				case "nvswitch_interface_oper_state", "nvswitch_interface_dot3_stats_symbol_errors", "nvswitch_interface_carrier_down_changes_total":
				case "nvswitch_interface_dot3_in_pause_frames", "nvswitch_interface_dot3_out_pause_frames", "nvswitch_interface_tc_tx_ecn_marked_tc", "nvswitch_interface_tx_wait", "nvswitch_interface_tc_tx_octet", "nvswitch_interface_pg_rx_octet":
					if !backend {
						t.Fatalf("frontend congestion %s", key)
					}
				default:
					if path == "netq" || (!backend && (strings.Contains(key, "buffer") || strings.Contains(key, "pause"))) {
						t.Fatalf("unexpected %s on %s %s", key, path, host)
					}
				}
			}
		}
	}
}

func TestSpectrumXFaults(t *testing.T) {
	s := newSpectrumRun(t, "direct")
	s.tick(t, 0, nil)
	f := s.tick(t, 60, map[string]string{
		"spectrumx_link_flap":         "port:frontend-a/frontend-leaf-a/swp3",
		"spectrumx_optic_degradation": "port:backend-a/backend-leaf-b/swp1",
		"spectrumx_psu_failure":       "switch:backend-a/backend-spine",
		"spectrumx_fan_failure":       "switch:frontend-a/frontend-spine",
		"gpu_backend_congestion":      "switch:backend-a/backend-leaf-a",
	})
	f.check(t, "frontend-leaf-a", "nvswitch_interface_oper_state/swp3", 2)
	f.check(t, "frontend-leaf-a", "nvswitch_interface_oper_state/swp1", 1)
	f.check(t, "backend-leaf-b", "nvswitch_interface_dot3_stats_symbol_errors/swp1", 60)
	f.check(t, "backend-leaf-b", "nvswitch_platform_transceiver_voltage/1", 2.73)
	f.check(t, "backend-spine", "nvswitch_platform_environment_psu_state", 3)
	f.check(t, "frontend-spine", "nvswitch_platform_environment_fan_state", 3)
	f.check(t, "backend-leaf-a", "nvswitch_interface_sp_rx_pause/swp1", 600)
	f.check(t, "backend-leaf-a", "nvswitch_interface_tc_tx_ecn_marked_tc/swp2", 6000)
	f.check(t, "backend-leaf-a", "nvswitch_interface_shared_buffer_port_tc_curr_occupancy/swp1", 4096)
	f.check(t, "backend-leaf-b", "nvswitch_interface_sp_rx_pause/swp1", 0)
	f = s.tick(t, 120, nil)
	f.check(t, "frontend-leaf-a", "nvswitch_interface_oper_state/swp3", 1)
	f.check(t, "frontend-leaf-a", "nvswitch_interface_carrier_down_changes_total/swp3", 1)
	f.check(t, "backend-leaf-a", "nvswitch_interface_sp_rx_pause/swp1", 600)
	f.check(t, "backend-leaf-a", "nvswitch_interface_shared_buffer_port_tc_curr_occupancy/swp1", 0)
	var lines []string
	for _, stream := range s.logs.Streams {
		if stream.Labels["source_type"] == "syslog" {
			for _, l := range stream.Lines {
				lines = append(lines, l.Body)
			}
		}
	}
	for _, want := range []string{"swp3: setting kernel carrier: down", "swp3, family 0, ifi 20, oper up", "%ADJCHANGE: neighbor swp3 Down", "PSU2Fan1(PSU2 Fan): state changed from OK to BAD", "Fan1(Fan Tray 1, Fan 1): state changed from BAD to OK"} {
		if !strings.Contains(strings.Join(lines, "\n"), want) {
			t.Fatalf("missing syslog %q", want)
		}
	}
}

func TestSpectrumXClockAndOutage(t *testing.T) {
	s := newSpectrumRun(t, "netq")
	const key = "nvswitch_interface_tc_tx_octet/swp1"
	s.tick(t, 0, nil).check(t, "backend-leaf-a", key, 0)
	gap := s.tick(t, 15, map[string]string{"spectrumx_netq_outage": "fabric:backend-a", "spectrumx_fan_failure": "switch:backend-a/backend-leaf-a"})
	if len(gap) != 2 || gap["frontend-spine"] == nil || gap["frontend-leaf-a"] == nil {
		t.Fatal("gap must affect only backend")
	}
	found := false
	for _, stream := range s.logs.Streams {
		if stream.Labels["device"] == "backend-leaf-a" {
			for _, l := range stream.Lines {
				if strings.Contains(l.Body, "OK to BAD") {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatal("NetQ gap swallowed syslog")
	}
	f := s.tick(t, 45, nil)
	f.check(t, "backend-leaf-a", key, 225e9)
	f.check(t, "backend-leaf-a", "nvswitch_interface_oper_state/swp1", 1)
	if len(s.tick(t, 45, nil)) != 0 || len(s.tick(t, 30, nil)) != 0 {
		t.Fatal("duplicate or backwards observation emitted")
	}
	s.tick(t, 60, nil).check(t, "backend-leaf-a", key, 300e9)
}
