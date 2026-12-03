// SPDX-License-Identifier: AGPL-3.0-only

package intuneupdates

import (
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
)

func roster(t *testing.T, world *common.World, count int) []devicefacts.Device {
	t.Helper()
	rows, err := devicefacts.NewRoster(world, count)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func buildFullProjection(t *testing.T, world *common.World) common.Family {
	t.Helper()
	f, err := (Config{Enabled: true}).BuildWithRoster(world, roster(t, world, len(world.Users)))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRegistrationAndReportsWithoutManagedTargets(t *testing.T) {
	w := testWorld(t)
	full := buildFullProjection(t, w)
	without, err := (Config{Enabled: true}).BuildWithRoster(w, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Take a failed registration sync so absence cannot pass by omitting all
	// registration records. This compares identical observations, not rates.
	now := time.Date(2026, 10, 3, 6, 0, 0, 0, time.UTC)
	var baseline *capture
	for range 28 {
		baseline = emitAt(t, full, w, now)
		if len(baseline.logs["intune.autopilot.sync"]) != 0 {
			break
		}
		now = now.AddDate(0, 0, 1)
	}
	got := emitAt(t, without, w, now)
	syncName := "intune.autopilot.sync"
	if len(baseline.logs[syncName]) != 1 || !reflect.DeepEqual(got.logs[syncName], baseline.logs[syncName]) || !reflect.DeepEqual(got.metrics, baseline.metrics) {
		t.Fatal("removing all managed targets changed the registration sync or metric populations")
	}
	assertSnapshot(t, got, got.logs[syncName][0], common.TransportGraph)
	assertLogTypes(t, got.logs[syncName][0])
	for _, name := range []string{"intune.feature_update_device", "intune.autopilot_deployment", "intune.autopilot_deployment_apps", "intune.autopilot_deployment_scripts"} {
		if rows := got.logs[name]; len(rows) == 0 || len(rows) != len(baseline.logs[name]) {
			t.Fatalf("%s: empty roster dropped report observations", name)
		}
		for _, row := range got.logs[name] {
			for _, key := range []string{"device_id", "device_name", "upn"} {
				if _, ok := row.Attrs[key]; ok {
					t.Fatalf("%s: empty roster emitted %s", name, key)
				}
			}
		}
	}
	before := emitAt(t, without, w, now.Add(29*time.Minute))
	after := emitAt(t, without, w, now.Add(30*time.Minute))
	if len(before.logs[syncName]) != 0 || len(after.logs[syncName]) != 1 || len(after.logs["intune.autopilot_deployment"]) != 0 {
		t.Fatal("registration sync did not follow its own 30-minute cadence")
	}
}

func TestSharedManagedTargets(t *testing.T) {
	w := testWorld(t)
	other, err := common.NewWorld("fictional-other-update-fixture", common.TenantConfig{UserCount: new(len(w.Users))})
	if err != nil {
		t.Fatal(err)
	}
	selected, foreign := roster(t, w, len(w.Users)/2), roster(t, other, len(other.Users)/2)
	cfg := Config{Enabled: true}
	if _, err := cfg.BuildWithRoster(w, foreign); err == nil {
		t.Error("accepted another tenant's device roster")
	}
	// Matching census placement is not proof that the roster is from this tenant.
	samePlacement := *w
	samePlacement.TenantID = other.TenantID
	if _, err := cfg.BuildWithRoster(w, roster(t, &samePlacement, len(selected))); err == nil {
		t.Error("accepted another tenant's managed keys with matching census placement")
	}
	build := func(world *common.World, rows []devicefacts.Device) common.Family {
		t.Helper()
		f, err := cfg.BuildWithRoster(world, rows)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	full := buildFullProjection(t, w)
	now := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	baseline := emitAt(t, full, w, now)
	partial := emitAt(t, build(w, selected), w, now)
	if !reflect.DeepEqual(baseline.metrics, partial.metrics) {
		t.Error("device binding changed metric populations, phases or object keys")
	}

	byID := map[any]devicefacts.Device{}
	for _, d := range selected {
		byID[string(d.IntuneID)] = d
	}
	otherOutput := emitAt(t, build(other, foreign), other, now)
	otherTargets := map[any]bool{}
	for _, d := range foreign {
		otherTargets[string(d.IntuneID)] = true
	}
	joined := 0
	for _, row := range otherOutput.logs["intune.feature_update_device"] {
		id, present := row.Attrs["device_id"]
		if !present {
			continue
		}
		joined++
		if _, overlap := byID[id]; overlap || !otherTargets[id] {
			t.Fatal("foreign report target did not stay in its own tenant roster")
		}
	}
	if joined == 0 {
		t.Fatal("no foreign target observed")
	}
	upn := map[string]string{}
	for _, u := range w.Users {
		upn[u.ID] = u.UPN
	}
	eventPoll := map[bool]time.Time{}
	for _, name := range []string{"intune.feature_update_device", "intune.autopilot_deployment", "intune.autopilot_deployment_apps", "intune.autopilot_deployment_scripts"} {
		before, after := baseline.logs[name], partial.logs[name]
		if len(before) == 0 || len(before) != len(after) {
			t.Fatalf("%s: target binding added, dropped or failed to witness rows", name)
		}
		seen := map[bool]bool{}
		for i, row := range after {
			assertSnapshot(t, partial, row, common.TransportReportExport)
			assertLogTypes(t, row)
			original := before[i]
			target, known := byID[original.Attrs["device_id"]]
			seen[known] = true
			if got, present := row.Attrs["device_id"]; present != known || (known && got != string(target.IntuneID)) {
				t.Fatalf("%s: target did not join the selected tenant roster or was not omitted", name)
			}
			for key, want := range map[string]string{"device_name": target.Name, "upn": upn[target.UserID]} {
				_, sourced := original.Attrs[key]
				got, present := row.Attrs[key]
				if present != (known && sourced) || (present && got != want) {
					t.Errorf("%s: wrong target %s", name, key)
				}
			}
			a, b := maps.Clone(original.Attrs), maps.Clone(row.Attrs)
			for _, key := range []string{"device_id", "device_name", "upn"} {
				delete(a, key)
				delete(b, key)
			}
			if !reflect.DeepEqual(a, b) || row.Severity != original.Severity {
				t.Errorf("%s: non-target attributes or severity changed", name)
			}
			if name == "intune.autopilot_deployment" && eventPoll[known].IsZero() {
				at, err := time.Parse("2006-01-02 15:04:05.0000000", a["enrollment_time"].(string))
				if err != nil {
					t.Fatal(err)
				}
				eventPoll[known] = at.Add(-time.Nanosecond).Truncate(20 * time.Minute).Add(20 * time.Minute)
			}
		}
		if !seen[true] || !seen[false] {
			t.Fatalf("%s: need both joined and unreferenced observations", name)
		}
	}
	for _, poll := range eventPoll {
		f := buildFullProjection(t, w)
		name := "intune.autopilot_event"
		before := emitAt(t, f, w, poll)
		after := emitAt(t, build(w, selected), w, poll)
		if len(before.logs[name]) == 0 || len(before.logs[name]) != len(after.logs[name]) || after.transports[name] != common.TransportGraph {
			t.Fatal("Autopilot source window or transport changed")
		}
		for i, row := range after.logs[name] {
			assertLogTypes(t, row)
			original := before.logs[name][i]
			target, known := byID[original.Attrs["device_id"]]
			got, present := row.Attrs["device_id"]
			id, _ := row.Attrs["id"].(string)
			if present != known || (present && got != string(target.IntuneID)) || id == "" || id == got || id == original.Attrs["id"] {
				t.Fatal("event ID was reused or device reference did not follow the roster")
			}
			who := row.Attrs["device_serial_number"].(string)
			if present {
				who = got.(string)
			}
			if !strings.HasPrefix(row.Body, "autopilot event for "+who+":") {
				t.Error("event body did not use the sourced device or serial fallback")
			}
			a, b := maps.Clone(original.Attrs), maps.Clone(row.Attrs)
			for _, key := range []string{"id", "device_id"} {
				delete(a, key)
				delete(b, key)
			}
			if !reflect.DeepEqual(a, b) || row.Time != original.Time || row.Severity != original.Severity {
				t.Error("event source time, phase attributes or severity changed")
			}
		}
	}
	for _, name := range []string{"intune.autopilot.sync", "intune.windows_update_policy", "intune.windows_update_deployment"} {
		if !reflect.DeepEqual(baseline.logs[name], partial.logs[name]) {
			t.Errorf("%s: non-device record changed", name)
		}
	}
}
