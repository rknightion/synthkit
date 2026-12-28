// SPDX-License-Identifier: AGPL-3.0-only

package defenderdeviceactivity_test

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	activity "github.com/rknightion/synthkit/internal/construct/graph2otel/defender-device-activity"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type capture struct {
	common.Emitter
	logs      []otlp.LogRecord
	intervals map[string]common.Collector
}

func (c *capture) Log(transport common.Transport, record otlp.LogRecord) {
	if transport != common.TransportBlob {
		panic("unexpected log transport")
	}
	c.logs = append(c.logs, record)
}

func (c *capture) CollectorInterval(collector common.Collector) {
	c.intervals[collector.Name] = collector
}

func activityWorld(t *testing.T, tenant string, count int) *common.World {
	t.Helper()
	world, err := common.NewWorld("fictional-activity", common.TenantConfig{ID: tenant, UserCount: &count})
	if err != nil {
		t.Fatal(err)
	}
	return world
}

func activityRoster(t *testing.T, world *common.World, count int) []devicefacts.Device {
	t.Helper()
	rows, err := devicefacts.NewRoster(world, count)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// windowsRows keeps the rows outside the Intune families' macOS cohort.
func windowsRows(world *common.World, roster []devicefacts.Device) []devicefacts.Device {
	var rows []devicefacts.Device
	for i, row := range roster {
		if (37*i+int(world.Seed%100))%100%5 != 4 {
			rows = append(rows, row)
		}
	}
	return rows
}

func TestDeviceActivityUsesSelectedRoster(t *testing.T) {
	world := activityWorld(t, "", 8)
	roster := activityRoster(t, world, 8)
	windows := windowsRows(world, roster)
	// Not a census prefix and not in census order.
	first, second := windows[3], windows[1]
	selected := []devicefacts.Device{first, second}
	want := map[string]devicefacts.Device{string(first.DefenderID): first, string(second.DefenderID): second}
	family, err := (activity.Config{Enabled: true}).BuildWithRoster(world, selected)
	if err != nil {
		t.Fatal(err)
	}
	// Changing the caller's slice must not change the bound cohort.
	selected[0] = roster[0]
	at := time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC)
	aliases := make(map[string]bool)
	for _, row := range roster {
		aliases[string(row.EntraID)] = true
		aliases[string(row.IntuneID)] = true
	}
	seen := make(map[string]map[string]int)
	for i := range 32 {
		sink := &capture{intervals: make(map[string]common.Collector)}
		if err := family.Emit(t.Context(), &common.Tick{World: world, Now: at.Add(time.Duration(i) * 15 * time.Minute), Emitter: sink}); err != nil {
			t.Fatal(err)
		}
		for _, row := range sink.logs {
			id, _ := row.Attrs["device_id"].(string)
			d, selected := want[id]
			if !selected || row.Attrs["device_name"] != d.Name {
				t.Fatalf("%s emitted an unselected or misnamed machine: %q / %v", row.EventName, id, row.Attrs["device_name"])
			}
			for k, v := range row.Attrs {
				text, _ := v.(string)
				if aliases[text] || k == "aad_device_id" || k == "intune_device_id" {
					t.Errorf("%s emitted a foreign device alias at %q", row.EventName, k)
				}
			}
			if seen[id] == nil {
				seen[id] = make(map[string]int)
			}
			seen[id][row.EventName]++
		}
	}
	// Eight uninterrupted hours cover two four-hour refreshes per workstation.
	wantCounts := map[string]int{
		"defender.device_process": 4, "defender.device_file": 2,
		"defender.device_file_certificate": 32, "defender.device_image_load": 2,
		"defender.device_registry": 2,
	}
	for id := range want {
		if !maps.Equal(seen[id], wantCounts) {
			t.Errorf("machine %s observations = %v, want %v", id, seen[id], wantCounts)
		}
	}
}

func TestDeviceActivityRejectsWrongRosterScope(t *testing.T) {
	world := activityWorld(t, "00000000-0000-8000-8000-000000000001", 1)
	other := activityWorld(t, "00000000-0000-8000-8000-000000000002", 1)
	local := activityRoster(t, world, 1)[0]
	foreign := activityRoster(t, other, 1)[0]
	if local.UserID != foreign.UserID || local.SiteID != foreign.SiteID || local.Name != foreign.Name || local.DefenderID == foreign.DefenderID {
		t.Fatal("scope control must differ only in tenant-scoped device keys")
	}
	cfg := activity.Config{Enabled: true}
	for _, tc := range []struct {
		name string
		key  devicefacts.DefenderMachineID
	}{
		{"Intune namespace", devicefacts.DefenderMachineID(local.IntuneID)},
		{"Entra namespace", devicefacts.DefenderMachineID(local.EntraID)},
		{"other tenant", foreign.DefenderID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := local
			bad.DefenderID = tc.key
			if _, err := cfg.BuildWithRoster(world, []devicefacts.Device{bad}); err == nil {
				t.Fatal("accepted a machine key outside this tenant's Defender roster")
			}
		})
	}
	t.Run("other tenant tick", func(t *testing.T) {
		family, err := cfg.BuildWithRoster(world, []devicefacts.Device{local})
		if err != nil {
			t.Fatal(err)
		}
		sink := &capture{intervals: make(map[string]common.Collector)}
		at := time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC)
		if err := family.Emit(t.Context(), &common.Tick{World: other, Now: at, Emitter: sink}); err == nil || len(sink.logs) != 0 || len(sink.intervals) != 0 {
			t.Fatalf("foreign tick did not fail before emission: %v, %d rows, %d intervals", err, len(sink.logs), len(sink.intervals))
		}
		if err := family.Emit(t.Context(), &common.Tick{World: world, Now: at, Emitter: sink}); err != nil || len(sink.logs) == 0 {
			t.Fatalf("rejected tick consumed the local poll: %v, %d rows", err, len(sink.logs))
		}
	})
}

func TestDeviceActivityWithoutRoster(t *testing.T) {
	world := activityWorld(t, "", 1)
	cfg := activity.Config{Enabled: true}
	for _, tc := range []struct {
		name       string
		build      func() (common.Family, error)
		collectors []string
	}{
		{"reachable Build", cfg.Build, []string{"defender.device_process"}},
		{"explicit empty roster", func() (common.Family, error) { return cfg.BuildWithRoster(world, nil) }, []string{
			"defender.device_process", "defender.device_file", "defender.device_file_certificate", "defender.device_image_load", "defender.device_registry",
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			family, err := tc.build()
			if err != nil {
				t.Fatal(err)
			}
			want := make(map[string]common.Collector)
			for _, name := range tc.collectors {
				want[name] = common.Collector{Name: name, Interval: 15 * time.Minute, Transport: common.TransportBlob}
			}
			if len(family.Collectors) != len(want) || !slices.Equal(family.Signals, []core.SignalClass{core.OTLPMetrics}) {
				t.Errorf("metadata-only registration = %v / %v, want %v / OTLP metrics", family.Collectors, family.Signals, want)
			}
			sink := &capture{intervals: make(map[string]common.Collector)}
			if err := family.Emit(t.Context(), &common.Tick{World: world, Now: time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC), Emitter: sink}); err != nil || len(sink.logs) != 0 || !maps.Equal(sink.intervals, want) {
				t.Fatalf("expected exact interval metadata only: %v, %d rows, intervals %v", err, len(sink.logs), sink.intervals)
			}
		})
	}
}

func TestDeviceActivityObservations(t *testing.T) {
	const (
		process = "defender.device_process"
		file    = "defender.device_file"
		image   = "defender.device_image_load"
		cert    = "defender.device_file_certificate"
		reg     = "defender.device_registry"
		poll    = 15 * time.Minute
	)
	disabled, err := (activity.Config{}).Build()
	if err != nil || disabled.Emit != nil || len(disabled.Collectors) != 0 || len(disabled.Signals) != 0 {
		t.Fatalf("disabled declaration is not inert: %v", err)
	}
	world := activityWorld(t, "", 1)
	family, err := (activity.Config{Enabled: true}).BuildWithRoster(world, activityRoster(t, world, 1))
	if err != nil {
		t.Fatal(err)
	}
	wantCollectors := make(map[string]common.Collector)
	for _, name := range []string{process, file, image, cert, reg} {
		wantCollectors[name] = common.Collector{Name: name, Interval: poll, Transport: common.TransportBlob}
	}
	registered := make(map[string]common.Collector)
	for _, collector := range family.Collectors {
		registered[collector.Name] = collector
	}
	if len(family.Collectors) != len(wantCollectors) || !maps.Equal(registered, wantCollectors) {
		t.Errorf("collector registration = %v, want %v", family.Collectors, wantCollectors)
	}

	first := time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC)
	seen := make(map[string]bool)
	var deviceID, deviceName, sha1 any
	var starts int
	for i := range 32 {
		at := first.Add(time.Duration(i) * poll)
		sink := &capture{intervals: make(map[string]common.Collector)}
		tick := &common.Tick{World: world, Now: at, Emitter: sink}
		if err := family.Emit(context.Background(), tick); err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(sink.intervals, wantCollectors) {
			t.Errorf("published interval metadata = %v, want %v", sink.intervals, wantCollectors)
		}
		rows := make(map[string][]otlp.LogRecord)
		for _, row := range sink.logs {
			a := row.Attrs
			if row.Severity != otlp.SeverityInfo || !row.Time.Before(at) || !row.Time.After(at.Add(-poll-5*time.Minute)) {
				t.Fatalf("unexpected source time or severity at %v for %s: %v, %v", at, row.EventName, row.Time, row.Severity)
			}
			if deviceID == nil {
				deviceID, deviceName = a["device_id"], a["device_name"]
			}
			if deviceID == nil || deviceName == nil || a["device_id"] != deviceID || a["device_name"] != deviceName {
				t.Fatalf("device identity drifted across tables or polls: %v", a)
			}
			reportID, ok := a["report_id"].(float64)
			if !ok || reportID <= 0 {
				t.Fatalf("report_id is not a positive OTLP double: %v", a["report_id"])
			}
			key := fmt.Sprintf("%s/%v/%s", deviceID, reportID, row.Time)
			if seen[key] {
				t.Fatalf("repeated observation %s", key)
			}
			seen[key] = true
			for k, v := range a {
				if v == nil || v == "" {
					t.Errorf("empty column %s on %s", k, row.EventName)
				}
			}
			rows[row.EventName] = append(rows[row.EventName], row)
		}
		if len(rows[cert]) != 1 {
			t.Fatalf("poll %d got %d certificate observations, want one", i, len(rows[cert]))
		}
		certificate := rows[cert][0]
		ca := certificate.Attrs
		if sha1 == nil {
			sha1 = ca["sha1"]
		}
		if sha1 == nil || ca["sha1"] != sha1 || ca["is_signed"] != "true" || ca["is_trusted"] != "true" || ca["is_root_signer_microsoft"] != "false" || ca["signature_type"] != "Embedded" || ca["action_type"] != nil || ca["initiating_process_id"] != nil || certificate.Body != fmt.Sprintf("cert %s on %s (signer=%s)", sha1, deviceName, ca["signer"]) {
			t.Fatalf("bad certificate observation: %+v", certificate)
		}
		if len(rows) > 1 {
			starts++
			if len(rows) != 5 || len(rows[process]) != 2 || len(rows[file]) != 1 || len(rows[image]) != 1 || len(rows[reg]) != 1 {
				t.Fatalf("incomplete group: %v", rows)
			}
			parent, child := rows[process][0], rows[process][1]
			if !parent.Time.Before(child.Time) || child.Attrs["account_object_id"] != world.Users[0].ID || child.Attrs["account_upn"] != world.Users[0].UPN || child.Attrs["action_type"] != "ProcessCreated" {
				t.Fatalf("invalid process creation pair: %+v %+v", parent, child)
			}
			for _, join := range []struct{ childKey, parentKey string }{{"initiating_process_id", "process_id"}, {"initiating_process_unique_id", "process_unique_id"}, {"initiating_process_creation_time", "process_creation_time"}, {"initiating_process_sha256", "sha256"}} {
				if parent.Attrs[join.parentKey] == nil || child.Attrs[join.childKey] != parent.Attrs[join.parentKey] {
					t.Errorf("child %s does not join to parent %s", join.childKey, join.parentKey)
				}
			}
			for _, kind := range []string{file, image, reg} {
				row := rows[kind][0]
				if !child.Time.Before(row.Time) || row.Attrs["initiating_process_unique_id"] != child.Attrs["process_unique_id"] || row.Attrs["initiating_process_parent_id"] != parent.Attrs["process_id"] || row.Attrs["is_initiating_process_remote_session"] != "false" {
					t.Errorf("%s is not linked to the created child process: %+v", kind, row)
				}
			}
			created, loaded := rows[file][0], rows[image][0]
			for _, k := range []string{"file_origin_ip", "file_origin_url", "file_origin_referrer_url", "request_source_ip", "request_source_port", "share_name"} {
				if _, ok := created.Attrs[k]; ok {
					t.Errorf("local observation claims a remote source at %s", k)
				}
			}
			for _, k := range []string{"file_name", "folder_path", "file_size", "sha1", "sha256", "md5"} {
				if created.Attrs[k] == nil || created.Attrs[k] != loaded.Attrs[k] {
					t.Errorf("created and loaded files disagree on %s", k)
				}
			}
			if !created.Time.Before(loaded.Time) || loaded.Attrs["sha1"] != sha1 || created.Attrs["action_type"] != "FileCreated" || loaded.Attrs["action_type"] != "ImageLoaded" || rows[reg][0].Attrs["action_type"] != "RegistryValueSet" {
				t.Fatal("file actions, order or certificate join did not match")
			}
			for _, row := range sink.logs {
				for _, k := range []string{"process_command_line", "initiating_process_command_line"} {
					if v, present := row.Attrs[k]; present && strings.ContainsAny(v.(string), " \\;&|<>") {
						t.Errorf("%s contains more than a fictional image name", k)
					}
				}
			}
		}
		sink.logs = nil
		tick.Now = at.Add(time.Minute)
		if err := family.Emit(context.Background(), tick); err != nil || len(sink.logs) != 0 {
			t.Fatalf("same poll re-emitted %d rows: %v", len(sink.logs), err)
		}
	}
	if starts != 2 {
		t.Errorf("got %d workstation activity groups over eight hours, want two", starts)
	}
}
