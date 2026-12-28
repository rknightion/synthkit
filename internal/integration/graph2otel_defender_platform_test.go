// SPDX-License-Identifier: AGPL-3.0-only

package integration

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	activity "github.com/rknightion/synthkit/internal/construct/graph2otel/defender-device-activity"
	state "github.com/rknightion/synthkit/internal/construct/graph2otel/defender-device-state"
	tvm "github.com/rknightion/synthkit/internal/construct/graph2otel/defender-tvm"
	intune "github.com/rknightion/synthkit/internal/construct/graph2otel/intune-devices"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type defenderPlatformCapture struct {
	common.Emitter
	logs []otlp.LogRecord
}

func (c *defenderPlatformCapture) Log(_ common.Transport, r otlp.LogRecord) {
	c.logs = append(c.logs, r)
}
func (*defenderPlatformCapture) Metric(otlp.Metric)                 {}
func (*defenderPlatformCapture) CollectorInterval(common.Collector) {}

// The fixture assigns one census-ordinal cohort in five to macOS. The three
// Defender endpoint projections must describe exactly the Windows partition.
func TestGraph2otelDefenderDevicePlatformJoin(t *testing.T) {
	users := 40
	world, err := common.NewWorld("fictional-defender-platform", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	roster, err := devicefacts.NewRoster(world, users)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for i, row := range roster {
		if (37*i+int(world.Seed%100))%100%5 != 4 {
			want = append(want, string(row.DefenderID))
		}
	}
	slices.Sort(want)
	if len(want) == 0 || len(want) == len(roster) {
		t.Fatalf("fixture needs both platforms: %d of %d", len(want), len(roster))
	}

	stateFamily, err := (state.Config{Enabled: true}).BuildWithRoster(world.TenantID, roster)
	if err != nil {
		t.Fatal(err)
	}
	activityFamily, err := (activity.Config{Enabled: true}).BuildWithRoster(world, roster)
	if err != nil {
		t.Fatal(err)
	}
	tvmFamily, err := (tvm.Config{Enabled: true}).BuildWithFacts(world.TenantID, roster, nil)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2030, 1, 7, 8, 17, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		family common.Family
	}{{"device state", stateFamily}, {"device activity", activityFamily}, {"vulnerability management", tvmFamily}} {
		out := &defenderPlatformCapture{}
		if err := tc.family.Emit(t.Context(), &common.Tick{World: world, Now: at, Emitter: out}); err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		platforms := 0
		for _, r := range out.logs {
			if id, ok := r.Attrs["device_id"].(string); ok {
				seen[id] = true
			}
			platform, hasPlatform := r.Attrs["os_platform"]
			version, hasVersion := r.Attrs["os_version"]
			// graph2otel 752c2ae secureconfig.configTwin also omits the raw build.
			if r.EventName == "defender.secure_config" || (r.EventName == "defender.exposure_graph_node" && r.Attrs["node_label"] == "device") {
				// Raw OS version is table-specific, not a key for the platform join.
				platforms++
				if platform != "Windows11" || hasVersion {
					t.Errorf("%s: %s has platform %v and version %v (present: %t)", tc.name, r.EventName, platform, version, hasVersion)
				}
			} else if hasPlatform {
				platforms++
				if platform != "Windows11" || version != "10.0.26100" {
					t.Fatalf("%s: %s describes %v %v", tc.name, r.EventName, platform, version)
				}
			}
			for key, value := range r.Attrs {
				if s, ok := value.(string); ok && (strings.HasPrefix(s, "/Applications") || strings.HasPrefix(s, "/dev/") || s == "launchd" || s == "en0" || strings.Contains(s, "Posix")) {
					t.Fatalf("%s: %s %s carries a non-Windows value %q", tc.name, r.EventName, key, s)
				}
			}
		}
		if got := slices.Sorted(maps.Keys(seen)); !slices.Equal(got, want) {
			t.Fatalf("%s: covers %d endpoints, want the %d Windows endpoints of the shared roster", tc.name, len(got), len(want))
		}
		if tc.name != "device activity" && platforms == 0 {
			t.Fatalf("%s: no platform observation to join", tc.name)
		}
	}
}

func TestGraph2otelSparseDevicePlatformAndIdentity(t *testing.T) {
	users := 40
	world, err := common.NewWorld("fictional-defender-platform", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	roster, err := devicefacts.NewRoster(world, users)
	if err != nil {
		t.Fatal(err)
	}
	selected := []devicefacts.Device{roster[36], roster[35], roster[34], roster[33], roster[32]}
	intuneFamily, err := (intune.Config{Enabled: true}).BuildWithRoster(world, selected)
	if err != nil {
		t.Fatal(err)
	}
	defenderFamily, err := (state.Config{Enabled: true}).BuildWithRoster(world.TenantID, selected)
	if err != nil {
		t.Fatal(err)
	}
	observe := func(family common.Family) []otlp.LogRecord {
		t.Helper()
		out := &defenderPlatformCapture{}
		tick := &common.Tick{World: world, Now: time.Date(2030, 1, 7, 8, 17, 0, 0, time.UTC), Emitter: out}
		if err := family.Emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		return out.logs
	}
	managed := make(map[string]devicefacts.Device, len(selected))
	windows := make(map[string]devicefacts.Device, len(selected))
	for _, row := range selected {
		managed[string(row.IntuneID)] = row
	}
	for _, log := range observe(intuneFamily) {
		if log.EventName != "intune.managed_device" {
			continue
		}
		id, _ := log.Attrs["id"].(string)
		row, ok := managed[id]
		if !ok || log.Attrs["device_name"] != row.Name {
			t.Fatalf("unexpected Intune managed-device identity: %v", log.Attrs)
		}
		delete(managed, id)
		switch log.Attrs["operating_system"] {
		case "Windows":
			windows[string(row.DefenderID)] = row
		case "macOS":
		default:
			t.Fatalf("unexpected Intune operating system: %v", log.Attrs["operating_system"])
		}
	}
	if len(managed) != 0 || len(windows) == 0 || len(windows) == len(selected) {
		t.Fatalf("Intune must observe the complete mixed selection: missing=%d Windows=%d", len(managed), len(windows))
	}
	for _, log := range observe(defenderFamily) {
		if log.EventName != "defender.device_info" {
			continue
		}
		id, _ := log.Attrs["device_id"].(string)
		row, ok := windows[id]
		if !ok || log.Attrs["device_name"] != row.Name || log.Attrs["aad_device_id"] != string(row.EntraID) || log.Attrs["os_platform"] != "Windows11" {
			t.Fatalf("unexpected Defender platform or endpoint identity: %v", log.Attrs)
		}
		delete(windows, id)
	}
	if len(windows) != 0 {
		t.Fatalf("Defender omitted %d Windows endpoints selected by Intune", len(windows))
	}
}
