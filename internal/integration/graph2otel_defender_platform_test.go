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

// devicefacts declares no operating system. The Intune families derive it from
// the census ordinal: one cohort in five is macOS, the rest are Windows. The
// Defender endpoint projections model Windows only, so all three must describe
// exactly that partition of one shared roster, with one platform.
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
			if r.EventName == "defender.exposure_graph_node" && r.Attrs["node_label"] == "device" {
				// Raw OS version is table-specific, not a key for the platform join.
				platforms++
				if platform != "Windows11" || hasVersion {
					t.Errorf("%s: device node has platform %v and version %v (present: %t)", tc.name, platform, version, hasVersion)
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
