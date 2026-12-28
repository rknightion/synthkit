// SPDX-License-Identifier: AGPL-3.0-only

package defenderdevicestate_test

import (
	"encoding/json"
	"maps"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	family "github.com/rknightion/synthkit/internal/construct/graph2otel/defender-device-state"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestDefenderDeviceStateLegacyBuild(t *testing.T) {
	want := common.Collector{Name: "defender.device_network", Transport: common.TransportBlob, Interval: 15 * time.Minute}
	model, err := (family.Config{Enabled: true}).Build()
	if err != nil || !slices.Equal(model.Collectors, []common.Collector{want}) || !slices.Equal(model.Signals, []core.SignalClass{core.OTLPMetrics}) {
		t.Fatalf("legacy Build must register only the original interval: collectors=%v signals=%v err=%v", model.Collectors, model.Signals, err)
	}
	first := collect(t, model, testWorld(t, 2), time.Date(2026, 4, 6, 8, 17, 0, 0, time.UTC))
	if len(first.intervals) != 1 || first.intervals[want.Name] != want || len(first.records) != 0 || first.metrics != 0 || first.unexpected {
		t.Fatalf("legacy Build must emit the interval and no records: %+v", first)
	}
}

func TestDefenderDeviceStatePinnedProjection(t *testing.T) {
	// Graph2otel 752c2ae signal goldens, mapper and SetNum/SetBool. Ingest
	// transport, tenant ID and collection time belong to the outer exporter.
	const device = "device_id device_name machine_group"
	const event = device + " action_type report_id:D"
	const process = "initiating_process_account_domain initiating_process_account_name initiating_process_account_sid initiating_process_command_line initiating_process_creation_time initiating_process_file_name initiating_process_file_size:D initiating_process_folder_path initiating_process_id:D initiating_process_md5 initiating_process_parent_creation_time initiating_process_parent_file_name initiating_process_parent_id:D initiating_process_sha1 initiating_process_sha256 initiating_process_unique_id is_initiating_process_remote_session"
	fields := map[string]string{
		"defender.device_network":      event + " " + process + " initiating_process_account_upn initiating_process_token_elevation initiating_process_version_info_company_name local_ip local_ip_type local_port:D protocol remote_ip remote_ip_type remote_port:D",
		"defender.device_logon":        event + " " + process + " account_domain account_name account_sid initiating_process_token_elevation logon_type",
		"defender.device_event":        event + " " + process + " additional_fields initiating_process_logon_id:D initiating_process_version_info_company_name is_process_remote_session sha256",
		"defender.device_info":         device + " aad_device_id connectivity_type device_category device_subtype device_type exposure_level hardware_uuid is_excluded is_transient logged_on_users model onboarding_status os_architecture os_platform os_version public_ip sensor_health_state vendor",
		"defender.device_network_info": device + " ip_addresses mac_address network_adapter_status tunnel_type",
	}
	world := testWorld(t, 20)
	model := fullRoster(t, world)
	start := time.Date(2026, 4, 6, 7, 0, 0, 0, time.UTC) // Monday
	first := collect(t, model, world, start)
	if !slices.Contains(model.Signals, core.OTLPLogs) || len(first.records) == 0 {
		t.Fatal("enabled family emitted no Defender snapshots")
	}
	if len(model.Collectors) != len(fields) || len(first.intervals) != len(fields) {
		t.Fatalf("collector registration=%v, interval gauges=%v", model.Collectors, first.intervals)
	}
	for _, c := range model.Collectors {
		if _, known := fields[c.Name]; !known || first.intervals[c.Name] != c || c.Interval != 15*time.Minute || c.Transport != common.TransportBlob {
			t.Fatalf("wrong collector registration: %+v", c)
		}
	}

	seen := map[string]bool{}
	devices := map[string]string{}
	deviceNames := map[string]int{}
	addresses := map[string]string{}
	sids := map[string]any{}
	gen := identity.New(world.Seed)
	for i := range world.Users {
		deviceNames[gen.DeviceName(uint64(i))] = i
	}
	for at := start; at.Before(start.Add(5 * time.Hour)); at = at.Add(time.Minute) {
		got := first
		if at != start {
			got = collect(t, model, world, at)
		}
		if got.metrics != 0 || got.unexpected {
			t.Fatalf("unexpected product metrics or transport at %v", at)
		}
		for _, row := range got.records {
			a := row.Attrs
			spec, known := fields[row.EventName]
			if !known || row.Severity != otlp.SeverityInfo || row.Time.IsZero() || !row.Time.Before(at) {
				t.Fatalf("invalid envelope for %q: severity=%v time=%v poll=%v", row.EventName, row.Severity, row.Time, at)
			}
			assertFields(t, row, spec)
			seen[row.EventName] = true
			id, name := a["device_id"].(string), a["device_name"].(string)
			i, ok := deviceNames[name]
			if !ok || len(id) != 40 || a["machine_group"] != world.Sites[i%len(world.Sites)].Name {
				t.Fatalf("wrong device or site binding: %q %q %v", id, name, a["machine_group"])
			}
			if prior, exists := devices[id]; exists && prior != name {
				t.Fatalf("device ID %q mapped to %q and %q", id, prior, name)
			}
			devices[id] = name
			user := world.Users[i]
			account, _, _ := strings.Cut(user.UPN, "@")
			switch row.EventName {
			case "defender.device_info":
				var users []struct{ UserName string }
				if err := json.Unmarshal([]byte(a["logged_on_users"].(string)), &users); err != nil || len(users) != 1 || users[0].UserName != account {
					t.Fatalf("device %q user projection: %v %v", name, users, err)
				}
				if a["is_excluded"] != "false" || a["is_transient"] != "false" || a["os_platform"] != "Windows11" || a["os_version"] != "10.0.26100" || a["os_architecture"] != "64-bit" || a["sensor_health_state"] != "Active" || a["onboarding_status"] != "Onboarded" || row.Body != name+": Windows11 "+a["os_version"].(string)+", health=Active" {
					t.Fatalf("wrong inventory state or body: %v", row)
				}
				assertDocumentationIP(t, a["public_ip"].(string))
			case "defender.device_network_info":
				var ips []struct {
					IPAddress, AddressType string
					SubnetPrefix           int
				}
				site := world.Sites[i%len(world.Sites)]
				if err := json.Unmarshal([]byte(a["ip_addresses"].(string)), &ips); err != nil || len(ips) != 1 || ips[0].AddressType != "Private" || ips[0].SubnetPrefix != site.Subnets[0].Bits() || !site.Subnets[0].Contains(netip.MustParseAddr(ips[0].IPAddress)) {
					t.Fatalf("adapter did not describe the device's site address: %v %v", ips, err)
				}
				if previous, exists := addresses[id]; exists && ips[0].IPAddress != previous {
					t.Fatalf("adapter address changed for %q", id)
				}
				addresses[id] = ips[0].IPAddress
				if a["network_adapter_status"] != "Up" || a["tunnel_type"] != "None" || row.Body != name+" network info: "+a["mac_address"].(string)+" ()" {
					t.Fatalf("wrong adapter state or body: %v", row)
				}
			case "defender.device_network":
				if local := a["local_ip"].(string); addresses[id] != local || a["local_ip_type"] != "Private" || a["initiating_process_account_upn"] != user.UPN {
					t.Fatalf("network record did not join its adapter and user: %v", row)
				}
				assertDocumentationIP(t, a["remote_ip"].(string))
				if a["action_type"] != "ConnectionRequest" || a["protocol"] != "Tcp" || a["remote_ip_type"] != "Public" || row.Body != "ConnectionRequest "+a["local_ip"].(string)+" -> "+a["remote_ip"].(string)+": on "+name {
					t.Fatalf("wrong network values or body: %v", row)
				}
			case "defender.device_logon":
				if a["account_name"] != account || a["account_domain"] != world.Domain || a["action_type"] != "LogonSuccess" || a["logon_type"] != "Local" || row.Body != "LogonSuccess Local on "+name+" as "+account {
					t.Fatalf("wrong local logon facts or body: %v", row)
				}
			case "defender.device_event":
				var payload struct{ ScriptContent string }
				if err := json.Unmarshal([]byte(a["additional_fields"].(string)), &payload); err != nil || !strings.HasPrefix(payload.ScriptContent, "# ") || strings.Contains(payload.ScriptContent, "\n") || a["action_type"] != "ScriptContent" || a["is_process_remote_session"] != "false" || row.Body != "ScriptContent on "+name {
					t.Fatalf("wrong passive catch-all observation: %v", row)
				}
			}
			if row.EventName == "defender.device_network" || row.EventName == "defender.device_logon" || row.EventName == "defender.device_event" {
				key := "initiating_process_account_sid"
				if row.EventName == "defender.device_logon" {
					key = "account_sid"
				}
				if previous, exists := sids[id]; exists && previous != a[key] {
					t.Fatalf("device %q had inconsistent user SID", id)
				}
				sids[id] = a[key]
				// Only the script observation has a payload; the POSIX-only fields of
				// the other two tables do not exist on a Windows endpoint.
				fields, present := a["additional_fields"].(string)
				if a["is_initiating_process_remote_session"] != "false" || present != (row.EventName == "defender.device_event") || (present && !json.Valid([]byte(fields))) {
					t.Fatalf("wrong process locality or JSON string: %v", row)
				}
			}
		}
	}
	windows := 0
	for i := range world.Users {
		if (37*i+int(world.Seed%100))%100%5 != 4 {
			windows++
		}
	}
	if windows == len(world.Users) || len(seen) != len(fields) || len(devices) != windows || len(sids) != windows {
		t.Fatalf("incomplete event or workstation coverage: events=%v devices=%d users observed=%d", seen, len(devices), len(sids))
	}
}

func TestDefenderDeviceStateWeeklyVolume(t *testing.T) {
	world := testWorld(t, 5)
	roster, err := devicefacts.NewRoster(world, 5)
	if err != nil {
		t.Fatal(err)
	}
	model := fullRoster(t, world)
	// Both offices use UTC and have enough addresses. Cover a full week of
	// source windows, including the weekend and all five inventory phases.
	start := time.Date(2026, 4, 6, 0, 15, 0, 0, time.UTC)
	counts := map[string]map[string]int{}
	for at := start; at.Before(start.AddDate(0, 0, 7)); at = at.Add(15 * time.Minute) {
		for _, row := range collect(t, model, world, at).records {
			id := row.Attrs["device_id"].(string)
			if counts[id] == nil {
				counts[id] = map[string]int{}
			}
			counts[id][row.EventName]++
		}
	}
	want := map[string]int{
		"defender.device_info": 7 * 96, "defender.device_network_info": 7 * 96,
		"defender.device_network": 5 * 10, "defender.device_logon": 5, "defender.device_event": 1,
	}
	if len(counts) != 4 {
		t.Fatalf("got %d machines, want four Windows machines per five census users", len(counts))
	}
	for i, device := range roster {
		if (37*i+int(world.Seed%100))%5 == 4 {
			continue
		}
		if got := counts[string(device.DefenderID)]; !maps.Equal(got, want) {
			t.Errorf("device %s weekly observations = %v, want %v", device.Name, got, want)
		}
	}
}

func TestDefenderDeviceStatePollGridAndOmissions(t *testing.T) {
	disabled, err := (family.Config{}).Build()
	if err != nil || disabled.Emit != nil || len(disabled.Collectors) != 0 || len(disabled.Signals) != 0 {
		t.Fatal("disabled declaration is not inert")
	}
	count := 3
	world, err := common.NewWorld("small-address-pool", common.TenantConfig{UserCount: &count, Sites: []common.SiteConfig{
		{Name: "Office-A", Country: "GB", TimeZone: "UTC", Subnets: []string{"10.45.1.7/32", "fd00:2::7/128"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	model := fullRoster(t, world)
	start := time.Date(2026, 4, 6, 8, 0, 0, 0, time.UTC) // Monday
	var firstIDs []any
	for _, check := range []struct {
		delta    time.Duration
		poll     time.Duration
		streams  int
		wantSnap bool
	}{
		{2 * time.Minute, 0, 0, true},                                         // Cold, off-grid start.
		{3 * time.Minute, 0, 0, false},                                        // Same poll.
		{-time.Minute, 0, 0, false},                                           // Stale caller time.
		{16 * time.Minute, 15 * time.Minute, 2, true},                         // One connection and one local logon.
		{16 * time.Minute, 0, 0, false},                                       // Duplicate call.
		{6*time.Hour + 32*time.Minute, 6*time.Hour + 30*time.Minute, 1, true}, // No catch-up replay.
	} {
		at := start.Add(check.delta)
		got := collect(t, model, world, at)
		if !check.wantSnap {
			if len(got.records) != 0 {
				t.Fatalf("%s: replayed %d rows in an already observed poll", at, len(got.records))
			}
			continue
		}
		sourceEnd := start.Add(check.poll - 2*time.Minute)
		var ids []any
		addresses := map[string]bool{}
		snapshots, streams := 0, 0
		for _, row := range got.records {
			if !row.Time.After(sourceEnd.Add(-15*time.Minute)) || row.Time.After(sourceEnd) {
				t.Fatalf("%s: row %q outside its source window: %s", at, row.EventName, row.Time)
			}
			switch row.EventName {
			case "defender.device_info":
				ids = append(ids, row.Attrs["device_id"])
				snapshots++
			case "defender.device_network_info":
				snapshots++
				if raw, present := row.Attrs["ip_addresses"]; present {
					text, ok := raw.(string)
					if !ok || addresses[text] {
						t.Fatalf("%s: non-string or reused adapter address: %v", at, raw)
					}
					addresses[text] = true
				}
			default:
				streams++
				if row.Time.Equal(sourceEnd) {
					t.Fatalf("%s: event %q used the snapshot time", at, row.EventName)
				}
			}
		}
		for _, raw := range []string{`[{"IPAddress":"10.45.1.7","SubnetPrefix":32,"AddressType":"Private"}]`, `[{"IPAddress":"fd00:2::7","SubnetPrefix":128,"AddressType":"Private"}]`} {
			if !addresses[raw] {
				t.Fatalf("%s: missing bound address: %s", at, raw)
			}
		}
		if snapshots != 2*count || streams != check.streams || len(ids) != count || len(addresses) != 2 {
			t.Fatalf("%s: snapshots=%d streams=%d device IDs=%v addresses=%v", at, snapshots, streams, ids, addresses)
		}
		if firstIDs == nil {
			firstIDs = ids
		} else if !slices.Equal(ids, firstIDs) {
			t.Fatalf("%s: device identities changed across polls: %v != %v", at, ids, firstIDs)
		}
	}
}

func TestDefenderDeviceStateInjectedRoster(t *testing.T) {
	world := testWorld(t, 8)
	roster, err := devicefacts.NewRoster(world, len(world.Users))
	if err != nil {
		t.Fatal(err)
	}
	cfg := family.Config{Enabled: true}
	full, err := cfg.BuildWithRoster(world.TenantID, roster)
	if err != nil {
		t.Fatal(err)
	}
	// Reverse a sparse selection. Existing per-device poll phase, addresses,
	// process identifiers and row order must not depend on cohort ordering.
	selected, registered := roster[4], roster[0]
	selected.EntraID = ""
	sparse, err := cfg.BuildWithRoster(world.TenantID, []devicefacts.Device{selected, registered})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	start := time.Date(2026, 4, 6, 7, 0, 0, 0, time.UTC) // Monday
	for at := start; at.Before(start.Add(12 * time.Hour)); at = at.Add(15 * time.Minute) {
		baseline := collect(t, full, world, at)
		var want []otlp.LogRecord
		for _, row := range baseline.records {
			switch row.Attrs["device_id"] {
			case string(registered.DefenderID):
				if row.EventName == "defender.device_info" && row.Attrs["aad_device_id"] != string(registered.EntraID) {
					t.Fatal("registered endpoint did not keep its separate Entra registration")
				}
			case string(selected.DefenderID):
				if row.EventName == "defender.device_info" {
					delete(row.Attrs, "aad_device_id")
				}
			default:
				continue
			}
			seen[row.EventName] = true
			want = append(want, row)
		}
		if got := collect(t, sparse, world, at); !reflect.DeepEqual(got.records, want) {
			t.Fatalf("%s: injected roster did not project only the selected machines and known registration IDs (got %d rows, want %d)", at, len(got.records), len(want))
		}
	}
	if len(seen) != 5 {
		t.Fatalf("expected all five tables, saw %v", seen)
	}
}

func TestDefenderDeviceStateUsesInjectedMachineIdentity(t *testing.T) {
	world := testWorld(t, 1)
	roster, err := devicefacts.NewRoster(world, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Give the fictional device a different identity from the default
	// roster while retaining its census placement and observed account.
	row := &roster[0]
	row.DefenderID = devicefacts.DefenderMachineID(strings.Repeat("d", 40))
	row.EntraID = "00000000-0000-8000-8000-000000000003"
	row.Name = "endpoint-test"
	model, err := (family.Config{Enabled: true}).BuildWithRoster(world.TenantID, roster)
	if err != nil {
		t.Fatal(err)
	}
	got := collect(t, model, world, time.Date(2026, 4, 6, 7, 0, 0, 0, time.UTC))
	if len(got.records) != 2 {
		t.Fatalf("expected two snapshots, got %d", len(got.records))
	}
	for _, snapshot := range got.records {
		a := snapshot.Attrs
		if a["device_id"] != string(row.DefenderID) || a["device_name"] != row.Name {
			t.Fatalf("%s ignored the injected machine identity", snapshot.EventName)
		}
		aad, hasAAD := a["aad_device_id"]
		if snapshot.EventName == "defender.device_info" {
			if aad != string(row.EntraID) {
				t.Fatal("DeviceInfo did not use the separate Entra registration")
			}
		} else if hasAAD {
			t.Fatalf("%s used an unsupported Entra registration", snapshot.EventName)
		}
	}
}

func TestDefenderDeviceStateRosterScope(t *testing.T) {
	world := testWorld(t, 3)
	roster, err := devicefacts.NewRoster(world, 1)
	if err != nil {
		t.Fatal(err)
	}
	foreign := *world // Same declaration seed, users, site and names; different tenant.
	foreign.TenantID = testWorldWithOtherTenant(t).TenantID
	cfg := family.Config{Enabled: true}
	model, err := cfg.BuildWithRoster(world.TenantID, roster)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 4, 6, 7, 0, 0, 0, time.UTC)
	out := &capture{intervals: make(map[string]common.Collector)}
	if err := model.Emit(t.Context(), &common.Tick{World: &foreign, Now: at, Emitter: out}); err == nil || len(out.records) != 0 || len(out.intervals) != 0 {
		t.Fatal("foreign tenant must be rejected before emission")
	}
	if got := collect(t, model, world, at); len(got.records) != 2 {
		t.Fatal("rejected tenant advanced the valid tenant's poll or bound its devices")
	}
	// Validate the tenant even after initialisation, including duplicate polls.
	if err := model.Emit(t.Context(), &common.Tick{World: &foreign, Now: at, Emitter: out}); err == nil {
		t.Fatal("initialised model accepted a foreign tenant")
	}
	empty, err := cfg.BuildWithRoster(world.TenantID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := collect(t, empty, world, at); len(got.records) != 0 || len(got.intervals) != 5 {
		t.Fatal("explicitly empty cohort must not fall back to user-derived devices")
	}
}

func fullRoster(t *testing.T, world *common.World) common.Family {
	t.Helper()
	rows, err := devicefacts.NewRoster(world, len(world.Users))
	if err != nil {
		t.Fatal(err)
	}
	model, err := (family.Config{Enabled: true}).BuildWithRoster(world.TenantID, rows)
	if err != nil {
		t.Fatal(err)
	}
	return model
}

func testWorldWithOtherTenant(t *testing.T) *common.World {
	t.Helper()
	world, err := common.NewWorld("other-fictional-tenant", common.TenantConfig{})
	if err != nil {
		t.Fatal(err)
	}
	return world
}

func assertFields(t *testing.T, row otlp.LogRecord, spec string) {
	t.Helper()
	want := map[string]bool{}
	for _, keyType := range strings.Fields(spec) {
		key, _, double := strings.Cut(keyType, ":")
		want[key] = double
	}
	if len(row.Attrs) != len(want) {
		t.Fatalf("%s: keys=%v want=%v", row.EventName, slices.Sorted(maps.Keys(row.Attrs)), slices.Sorted(maps.Keys(want)))
	}
	for k, v := range row.Attrs {
		double, ok := want[k]
		if !ok {
			t.Fatalf("%s: unexpected field %q", row.EventName, k)
		}
		if double {
			if n, ok := v.(float64); !ok || n <= 0 {
				t.Fatalf("%s.%s: expected positive OTLP double, got %T(%v)", row.EventName, k, v, v)
			}
		} else if s, ok := v.(string); !ok || s == "" {
			t.Fatalf("%s.%s: expected nonempty OTLP string, got %T(%v)", row.EventName, k, v, v)
		}
	}
}

func assertDocumentationIP(t *testing.T, raw string) {
	t.Helper()
	addr, err := netip.ParseAddr(raw)
	if err == nil {
		for _, prefix := range []string{"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24"} {
			if netip.MustParsePrefix(prefix).Contains(addr) {
				return
			}
		}
	}
	t.Fatalf("non-documentation address: %q", raw)
}

func testWorld(t *testing.T, users int) *common.World {
	t.Helper()
	world, err := common.NewWorld("fictional-device-state", common.TenantConfig{UserCount: &users, Sites: []common.SiteConfig{
		{Name: "Office-A", Country: "GB", TimeZone: "UTC", Subnets: []string{"10.34.1.0/24"}},
		{Name: "Office-B", Country: "GB", TimeZone: "UTC", Subnets: []string{"fd00:1::/64"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return world
}

type capture struct {
	records    []otlp.LogRecord
	intervals  map[string]common.Collector
	metrics    int
	unexpected bool
}

func (c *capture) Log(transport common.Transport, r otlp.LogRecord) {
	c.unexpected = c.unexpected || transport != common.TransportBlob
	c.records = append(c.records, r)
}
func (c *capture) StartupLog(otlp.LogRecord) { c.unexpected = true }
func (c *capture) Metric(otlp.Metric)        { c.metrics++ }
func (c *capture) ProcessMetric(otlp.Metric) { c.metrics++ }
func (c *capture) SeriesTotal()              { c.unexpected = true }
func (c *capture) CollectorInterval(col common.Collector) {
	c.intervals[col.Name] = col
}

func collect(t *testing.T, model common.Family, world *common.World, at time.Time) *capture {
	t.Helper()
	out := &capture{intervals: make(map[string]common.Collector)}
	if err := model.Emit(t.Context(), &common.Tick{World: world, Now: at, Emitter: out}); err != nil {
		t.Fatal(err)
	}
	return out
}
