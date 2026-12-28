// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
)

func TestGraph2otelDeviceRoster(t *testing.T) {
	const tenant = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	const decl = graph2otelDecl + `    tenant: {id: ` + tenant + `, user_count: 10}
    intune_devices: {enabled: true}
    intune_config: {enabled: true}
    intune_updates: {enabled: true}
    intune_analytics: {enabled: true}
    intune_platform: {enabled: true}
    defender_device_activity: {enabled: true}
    defender_device_state: {enabled: true}
`
	for _, tc := range []struct {
		name, config string
		want         int
	}{
		{"default", "", 10},
		{"prefix", "    device_count: 5\n", 5},
		{"empty", "    device_count: 0\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := Catalog()
			bp, err := blueprint.Load([]byte(decl+tc.config), reg)
			if err != nil {
				t.Fatal(err)
			}
			run, receive := newGraph2otelWireCapture(t, reg)
			if err := run.AddBlueprint(bp); err != nil {
				t.Fatal(err)
			}
			if err := run.RunOnce(t.Context(), time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)); err != nil {
				t.Fatal(err)
			}

			managed, assignments := map[string]string{}, map[string]string{}
			windows, defender := map[string]bool{}, map[string]bool{}
			for _, batch := range graph2otelWireLogs(t, receive()) {
				for _, row := range batch {
					attrs := row.GetAttributes()
					if graph2otelString(attrs, "tenant_id") != tenant {
						t.Fatalf("wrong tenant for %s", row.GetEventName())
					}
					name := graph2otelString(attrs, "device_name")
					id := graph2otelString(attrs, "device_id")
					switch row.GetEventName() {
					case "intune.managed_device":
						if name == "" || managed[name] != "" || graph2otelString(attrs, "id") == "" {
							t.Fatalf("invalid managed device %q", name)
						}
						managed[name] = graph2otelString(attrs, "id")
						if graph2otelString(attrs, "operating_system") == "Windows" {
							windows[name] = true
						}
					case "intune.config_assignment_status":
						if id != "" {
							assignments[name] = id
						}
					case "defender.device_info":
						if id == "" || graph2otelString(attrs, "aad_device_id") == "" || defender[name] {
							t.Fatalf("invalid Defender device %q", name)
						}
						defender[name] = true
					}
				}
			}
			if len(managed) != tc.want || !maps.Equal(managed, assignments) {
				t.Fatalf("want %d devices with matching assignment IDs, got managed %v and assignments %v", tc.want, managed, assignments)
			}
			// Four of every five census users have a Windows workstation.
			if len(windows) != tc.want*4/5 || !maps.Equal(windows, defender) {
				t.Fatalf("Windows endpoints %v differ from expected cohort or Defender %v", windows, defender)
			}
		})
	}
	for _, count := range []int{-1, 11} {
		reg := Catalog()
		run, receive := newGraph2otelWireCapture(t, reg)
		bp, err := blueprint.Load([]byte(decl+fmt.Sprintf("    device_count: %d\n", count)), reg)
		if err == nil {
			err = run.AddBlueprint(bp)
		}
		if err == nil || !strings.Contains(err.Error(), "device_count") || len(receive()) != 0 {
			t.Errorf("invalid count %d admitted or misdiagnosed: %v", count, err)
		}
	}
}

func TestGraph2otelDeviceRosterAdmission(t *testing.T) {
	// Keep the seed and placement identical so only product identities differ.
	makeRoster := func(id string) (*common.World, []devicefacts.Device) {
		t.Helper()
		world, err := common.NewWorld("roster", common.TenantConfig{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		rows, err := devicefacts.NewRoster(world, 2)
		if err != nil {
			t.Fatal(err)
		}
		return world, rows
	}
	world, local := makeRoster("aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa")
	_, foreign := makeRoster("bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb")
	cfg := &graph2otelConfig{}
	cfg.DefenderDeviceState.Enabled = true
	if _, err := buildGraph2otelWithRoster(cfg, world, local); err != nil {
		t.Fatal(err)
	}
	mixed := local[1]
	mixed.DefenderID = foreign[1].DefenderID
	for name, rows := range map[string][]devicefacts.Device{
		"foreign":    foreign,
		"mixed rows": {local[0], foreign[1]},
		"mixed keys": {local[0], mixed},
	} {
		exporter, err := buildGraph2otelWithRoster(cfg, world, rows)
		if exporter != nil || err == nil || !strings.Contains(err.Error(), "device roster row") {
			t.Errorf("%s: expected roster rejection before publication, got %T, %v", name, exporter, err)
		}
	}
}
