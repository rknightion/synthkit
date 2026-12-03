// SPDX-License-Identifier: AGPL-3.0-only

package intuneconfig

import (
	"context"
	"reflect"
	"slices"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestIntuneConfigRosterProjection(t *testing.T) {
	w := joinWorld(t, "intune-config-join")
	roster, err := devicefacts.NewRoster(w, 11)
	if err != nil {
		t.Fatal(err)
	}
	before := slices.Clone(roster)
	byName := make(map[string]devicefacts.IntuneManagedDeviceID, len(roster))
	for _, d := range roster {
		byName[d.Name] = d.IntuneID
	}
	cfg := Config{Enabled: true}
	unbound, err := cfg.BuildWithRoster(w, nil)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := cfg.BuildWithRoster(w, roster)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	for _, offset := range []time.Duration{0, time.Minute, time.Hour, 6 * time.Hour} {
		want := collectJoinSnapshot(t, unbound, w, now.Add(offset))
		got := collectJoinSnapshot(t, bound, w, now.Add(offset))
		for _, event := range []string{"intune.config_assignment_status", "intune.config_profile_device_status", "intune.remediation_run_states"} {
			selected, unselected := 0, 0
			for _, row := range got.logs[event] {
				name, _ := row.Attrs["device_name"].(string)
				id, hasID := row.Attrs["device_id"]
				if expected, ok := byName[name]; ok {
					selected++
					if id != string(expected) {
						t.Errorf("%s: selected row %s device_id = %v, want supplied Intune ID %s", event, name, id, expected)
					}
				} else {
					unselected++
					if hasID {
						t.Fatalf("%s: row outside the bound roster retained device_id %v", event, id)
					}
				}
				delete(row.Attrs, "device_id")
			}
			for _, row := range want.logs[event] {
				if _, present := row.Attrs["device_id"]; present {
					t.Fatalf("%s: empty roster emitted a managed device reference", event)
				}
			}
			if offset == 0 && (selected == 0 || unselected == 0) {
				t.Errorf("%s did not exercise both roster membership cases", event)
			}
		}
		if offset == 0 && (len(got.logs["intune.app_registration"]) == 0 || len(got.logs["intune.app_install_status"]) == 0 || len(got.logs["intune.config_setting_status"]) == 0) {
			t.Fatal("fixture did not exercise all non-device twins")
		}
		for _, row := range got.logs["intune.app_registration"] {
			tag, _ := row.Attrs["device_tag"].(string)
			if tag == "" || slices.ContainsFunc(roster, func(d devicefacts.Device) bool { return tag == string(d.IntuneID) }) {
				t.Fatal("app protection did not retain its separate registration key")
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("roster projection changed other log attributes, metrics, intervals or transports at %s", offset)
		}
	}
	if !slices.Equal(roster, before) {
		t.Fatal("family mutated the read-only roster")
	}
}

func TestIntuneConfigRosterTenantBoundary(t *testing.T) {
	w := joinWorld(t, "intune-config-local")
	other := *w
	other.TenantID = "bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb"
	local, err := devicefacts.NewRoster(w, 3)
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := devicefacts.NewRoster(&other, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i, d := range foreign {
		if d.UserID != local[i].UserID || d.SiteID != local[i].SiteID || d.IntuneID == local[i].IntuneID {
			t.Fatal("fixture must share census placement but not managed-device keys")
		}
	}
	mixed := slices.Clone(local[:2])
	mixed[1].IntuneID = foreign[1].IntuneID
	wrongUser := slices.Clone(local[:2])
	wrongUser[1].IntuneID = local[2].IntuneID
	cfg := Config{Enabled: true}
	for _, tc := range []struct {
		name string
		rows []devicefacts.Device
	}{
		{"foreign tenant with identical census", foreign},
		{"mixed tenant keys", mixed},
		{"managed key for another user", wrongUser},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := cfg.BuildWithRoster(w, tc.rows)
			if err == nil || !reflect.DeepEqual(f, common.Family{}) {
				t.Errorf("invalid managed-device roster must be rejected before a family can emit rows or account polls: err = %v", err)
			}
		})
	}
	bound, err := cfg.BuildWithRoster(w, local[:2])
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	s := snapshot{map[string]otlp.Metric{}, map[string][]otlp.LogRecord{}, map[string]common.Collector{}, map[string]common.Transport{}}
	if err := bound.Emit(context.Background(), &common.Tick{World: &other, Now: now, Emitter: s}); err == nil || len(s.logs)+len(s.metrics)+len(s.intervals) != 0 {
		t.Error("foreign tick was not rejected before emission")
	}
	// The construct can materialise its own World from the same topology.
	runtimeWorld := joinWorld(t, "intune-config-local")
	good := collectJoinSnapshot(t, bound, runtimeWorld, now)
	if len(good.logs["intune.config_assignment_status"]) == 0 {
		t.Error("foreign tick consumed the intended tenant's poll")
	}
}

func joinWorld(t *testing.T, name string) *common.World {
	t.Helper()
	w, err := common.NewWorld(name, common.TenantConfig{UserCount: new(125)})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func collectJoinSnapshot(t *testing.T, f common.Family, w *common.World, now time.Time) snapshot {
	t.Helper()
	s := snapshot{map[string]otlp.Metric{}, map[string][]otlp.LogRecord{}, map[string]common.Collector{}, map[string]common.Transport{}}
	if err := f.Emit(context.Background(), &common.Tick{World: w, Now: now, Emitter: s}); err != nil {
		t.Fatal(err)
	}
	return s
}
