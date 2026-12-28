// SPDX-License-Identifier: AGPL-3.0-only

package entradirectory

import (
	"compress/gzip"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestSharedDirectoryCensusIsIndependentOfActivity(t *testing.T) {
	world := sampleWorld(t, 25)
	apps, err := directoryfacts.NewApplicationInventory(world)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 3, 2, 0, 0, time.UTC)
	for _, tc := range []struct {
		name                     string
		apps                     *directoryfacts.ApplicationInventory
		wantApps, wantPrincipals float64
	}{
		{"local", nil, 1, 1},
		{"shared", &apps, 4, 5}, // Three ordinary pairs, the agent blueprint pair, and the resource principal.
	} {
		t.Run(tc.name, func(t *testing.T) {
			family, err := (Config{Enabled: true}).BuildWithApplications(tc.apps)
			if err != nil {
				t.Fatal(err)
			}
			c := collect(t, family, world, now)
			objects := map[any]float64{}
			for _, p := range c.metrics["entra.directory.objects.total"] {
				objects[p.Attrs["type"]] = p.Value
			}
			if a, p := objects["application"], objects["service_principal"]; a != tc.wantApps || p != tc.wantPrincipals {
				t.Errorf("directory census: applications=%v principals=%v; want %v/%v", a, p, tc.wantApps, tc.wantPrincipals)
			}
			var principalRows []any
			for _, rec := range c.logs["entra.app_signin_activity"] {
				if rec.Attrs["key_id"] == nil {
					principalRows = append(principalRows, rec.Attrs["app_id"])
				}
			}
			if len(principalRows) != 1 {
				t.Fatalf("want one principal in the small tenant's activity report, got %v", principalRows)
			}
			if tc.apps != nil && principalRows[0] != string(apps.Applications[0].App.AppID) {
				t.Errorf("activity did not retain the first ordinary app: %v", principalRows)
			}
		})
	}
}

func TestSharedDirectoryIdentityOnNativeLogs(t *testing.T) {
	const users = 2000
	world := sampleWorld(t, users)
	foreign, err := common.NewWorld("other-directory-proof", common.TenantConfig{UserCount: new(users)})
	if err != nil {
		t.Fatal(err)
	}
	apps, err := directoryfacts.NewApplicationInventory(world)
	if err != nil {
		t.Fatal(err)
	}
	devices, err := devicefacts.NewRoster(world, users)
	if err != nil {
		t.Fatal(err)
	}
	config := Config{Enabled: true}
	family, err := config.BuildWithApplications(&apps)
	if err != nil {
		t.Fatal(err)
	}
	local, err := config.BuildWithApplications(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 3, 2, 0, 0, time.UTC)
	foreignCapture := &capture{metrics: map[string][]otlp.NumberPoint{}, logs: map[string][]otlp.LogRecord{}}
	if err := family.Emit(context.Background(), &common.Tick{World: foreign, Now: now, Emitter: foreignCapture}); err == nil || len(foreignCapture.logs)+len(foreignCapture.metrics) != 0 {
		t.Error("foreign tenant was not rejected before emission")
		// Rebuild after the faulty call so it cannot hide other failures.
		family, err = config.BuildWithApplications(&apps)
		if err != nil {
			t.Fatal(err)
		}
	}
	bound, unbound := collect(t, family, world, now), collect(t, local, world, now)
	const activity = "entra.app_signin_activity"
	const deleted = "entra.deleted_item"
	const credentialStale = "entra.app.credential.signin.stale.total"
	if _, exists := bound.metrics[credentialStale]; exists {
		t.Error("shared inventory without credential activity emitted a credential staleness gauge")
	}
	var localCredential bool
	for _, record := range unbound.logs[activity] {
		localCredential = localCredential || record.Attrs["key_id"] != nil
	}
	if !localCredential || len(unbound.metrics[credentialStale]) != 2 {
		t.Error("local-only model lost its credential activity or staleness buckets")
	}
	for name, points := range unbound.metrics {
		switch name {
		case "entra.directory.objects.total", "entra.serviceprincipal.signin.stale.total", "entra.app.signin.summary.total", credentialStale:
			// These are scoped to the app inventory or report cohort.
		default:
			if !reflect.DeepEqual(points, bound.metrics[name]) {
				t.Errorf("shared application inventory changed unrelated metric %s", name)
			}
		}
	}
	known := map[string]bool{}
	entityIDs := map[string]bool{
		string(apps.Resource.ObjectID): true, string(apps.Resource.AppID): true,
		string(apps.AgentBlueprint.App.AppID): true, string(apps.AgentBlueprint.App.ObjectID): true,
		string(apps.AgentBlueprint.Principal.ObjectID): true,
	}
	for _, pair := range apps.Applications {
		known[string(pair.App.AppID)] = true
		entityIDs[string(pair.App.AppID)] = true
		entityIDs[string(pair.App.ObjectID)] = true
		entityIDs[string(pair.Principal.ObjectID)] = true
	}
	liveDeviceIDs := map[string]bool{}
	for _, dev := range devices {
		liveDeviceIDs[string(dev.EntraID)] = true
		liveDeviceIDs[string(dev.IntuneID)] = true
		liveDeviceIDs[string(dev.DefenderID)] = true
	}
	seenRows, seenPrincipals := map[string]bool{}, map[string]bool{}
	var deletedDevices, credentialRows, outOfScopePrincipals int
	for _, record := range nativeIdentityLogs(t, append(bound.logs[activity], bound.logs[deleted]...)) {
		a := map[string]*commonpb.AnyValue{}
		for _, kv := range record.Attributes {
			a[kv.Key] = kv.Value
		}
		value := func(key string) string { return a[key].GetStringValue() }
		if record.EventName == deleted {
			if value("object_type") == "device" {
				deletedDevices++
				id, registration := value("id"), value("device_id")
				if id == "" || registration == "" || id == registration || liveDeviceIDs[id] || liveDeviceIDs[registration] {
					t.Error("deleted device did not retain separate historical object and registration IDs")
				}
			} else if a["device_id"] != nil {
				t.Error("non-device history gained a device registration ID")
			}
			continue
		}
		id, appID := value("id"), value("app_id")
		if raw, err := base64.RawStdEncoding.DecodeString(id); err != nil || len(raw) != 36 || seenRows[id] || entityIDs[id] || id == appID || id == value("key_id") || id == value("app_object_id") {
			t.Errorf("activity row id %q is not a distinct opaque report ID", id)
		}
		seenRows[id] = true
		for _, absent := range []string{"service_principal_object_id", "service_principal_id", "last_successful_sign_in_date_time", "last_non_interactive_sign_in_date_time"} {
			if a[absent] != nil {
				t.Errorf("unobserved activity attribute %q on native wire", absent)
			}
		}
		if a["key_id"] != nil {
			credentialRows++
			if appID == string(apps.Applications[2].App.AppID) {
				t.Errorf("federation-only build registration emitted %q credential activity", value("key_type"))
			}
			continue
		}
		if !known[appID] || seenPrincipals[appID] {
			outOfScopePrincipals++
		}
		seenPrincipals[appID] = true
		for _, absent := range []string{"app_object_id", "resource_id", "credential_origin", "key_type", "key_usage", "created_date_time", "expiration_date_time"} {
			if a[absent] != nil {
				t.Errorf("principal report gained credential field %q", absent)
			}
		}
	}
	for id := range known {
		if !seenPrincipals[id] {
			t.Errorf("no principal activity for shared logical app %s", id)
		}
	}
	if credentialRows != 0 || outOfScopePrincipals != 0 {
		t.Errorf("shared report contains %d unsupported credential rows and %d out-of-scope or duplicate principal rows", credentialRows, outOfScopePrincipals)
	}
	if deletedDevices == 0 {
		t.Error("missing historical device witness")
	}
	for _, record := range collect(t, family, world, now.Add(time.Hour)).logs[activity] {
		if id, _ := record.Attrs["id"].(string); !seenRows[id] {
			t.Errorf("activity row ID changed between snapshots: %q", id)
		}
	}
}

func TestDirectoryProjectionRejectsTenantSwitch(t *testing.T) {
	const users = 50
	first, sameTenant := sampleWorld(t, users), sampleWorld(t, users)
	second, err := common.NewWorld("other-directory-proof", common.TenantConfig{UserCount: new(users)})
	if err != nil {
		t.Fatal(err)
	}
	if first.TenantID == second.TenantID {
		t.Fatal("test requires distinct tenants")
	}
	apps, err := directoryfacts.NewApplicationInventory(first)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		apps *directoryfacts.ApplicationInventory
	}{
		{"local inventory", nil},
		{"supplied inventory", &apps},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := (Config{Enabled: true}).BuildWithApplications(tc.apps)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Date(2026, 1, 1, 3, 2, 0, 0, time.UTC)
			initial := collect(t, f, first, start)
			const registrations = "entra.user_registration"
			const activity = "entra.app_signin_activity"
			userIDs := func(c *capture) map[any]bool {
				ids := map[any]bool{}
				for _, record := range c.logs[registrations] {
					ids[record.Attrs["id"]] = true
				}
				return ids
			}
			wantUsers := userIDs(initial)
			if len(wantUsers) == 0 || !wantUsers[first.Users[0].ID] || len(initial.logs[activity]) == 0 {
				t.Fatal("first poll did not emit the original tenant's registrations and app activity")
			}
			if tc.apps != nil && initial.logs[activity][0].Attrs["app_id"] != string(apps.Applications[0].App.AppID) {
				t.Fatal("first poll did not use the supplied application inventory")
			}

			due := start.Add(6 * time.Hour) // Every collector is due on this boundary.
			rejected := &capture{metrics: map[string][]otlp.NumberPoint{}, logs: map[string][]otlp.LogRecord{}}
			err = f.Emit(context.Background(), &common.Tick{World: second, Now: due, Emitter: rejected})
			if err == nil || len(rejected.metrics)+len(rejected.logs)+len(rejected.intervals) != 0 {
				t.Errorf("tenant switch: err=%v, metric families=%d, log families=%d, intervals=%d, first-tenant registration=%t; want an error and no output",
					err, len(rejected.metrics), len(rejected.logs), len(rejected.intervals), userIDs(rejected)[first.Users[0].ID])
			}

			// The rejected tick must not spend any collector's due boundary.
			resumed := collect(t, f, sameTenant, due)
			if !reflect.DeepEqual(userIDs(resumed), wantUsers) {
				t.Error("same-tenant retry did not emit the original registrations")
			}
			for name := range initial.metrics {
				if len(resumed.metrics[name]) == 0 {
					t.Errorf("same-tenant retry missed due metric %s", name)
				}
			}
			for name := range initial.logs {
				if len(resumed.logs[name]) == 0 {
					t.Errorf("same-tenant retry missed due log %s", name)
				}
			}
		})
	}
}

func nativeIdentityLogs(t *testing.T, records []otlp.LogRecord) []*logspb.LogRecord {
	t.Helper()
	payload := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reader, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, "invalid gzip header", http.StatusBadRequest)
			return
		}
		defer reader.Close()
		body, err := io.ReadAll(reader)
		if err != nil {
			http.Error(w, "invalid gzip payload", http.StatusBadRequest)
			return
		}
		select {
		case payload <- body:
		default:
			http.Error(w, "duplicate payload", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := otlp.NewLogs(server.URL, "", "", false).Write(ctx, []otlp.LogResource{{Records: records}}); err != nil {
		t.Fatal(err)
	}
	var body []byte
	select {
	case body = <-payload:
	default:
		t.Fatal("no payload reached the local receiver")
	}
	num, typ, n := protowire.ConsumeTag(body)
	if num != 1 || typ != protowire.BytesType || n < 0 {
		t.Fatal("missing ResourceLogs envelope")
	}
	wire, size := protowire.ConsumeBytes(body[n:])
	if size < 0 || n+size != len(body) {
		t.Fatal("invalid ResourceLogs envelope")
	}
	var result logspb.ResourceLogs
	if err := proto.Unmarshal(wire, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.ScopeLogs) != 1 || len(result.ScopeLogs[0].LogRecords) != len(records) {
		t.Fatal("missing native log records")
	}
	return result.ScopeLogs[0].LogRecords
}

func TestDirectoryActivityReport(t *testing.T) {
	world := sampleWorld(t, 2000)
	apps, err := directoryfacts.NewApplicationInventory(world)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 3, 2, 0, 0, time.UTC)
	for _, empty := range []bool{false, true} {
		inventory := apps
		if empty {
			inventory.Applications = nil
		}
		f, err := (Config{Enabled: true}).BuildWithActivityReport(&inventory)
		if err != nil {
			t.Fatal(err)
		}
		got := collect(t, f, world, now)
		points := got.metrics["entra.app.credential.signin.stale.total"]
		if len(points) != 2 || points[0].Attrs["threshold_days"] != 30 || points[1].Attrs["threshold_days"] != 90 {
			t.Fatalf("missing stale buckets: %v", points)
		}
		var keys int
		for _, row := range got.logs["entra.app_signin_activity"] {
			if row.Attrs["key_id"] == nil {
				continue
			}
			keys++
			var joined bool
			for i, pair := range inventory.Applications {
				if row.Attrs["app_id"] == string(pair.App.AppID) && row.Attrs["app_object_id"] == string(pair.App.ObjectID) && i != 2 {
					joined = true
				}
			}
			if !joined || row.Attrs["resource_id"] != string(apps.Resource.AppID) {
				t.Fatal("credential activity did not join the application and resource census")
			}
		}
		if empty && (keys != 0 || points[0].Value != 0 || points[1].Value != 0) || !empty && (keys == 0 || points[1].Value == 0) {
			t.Errorf("empty=%v: credential rows=%d buckets=%v", empty, keys, points)
		}
	}
}
