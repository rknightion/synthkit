// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/graph2otel"
	devicestate "github.com/rknightion/synthkit/internal/construct/graph2otel/defender-device-state"
	tvm "github.com/rknightion/synthkit/internal/construct/graph2otel/defender-tvm"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	logspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"
)

func TestGraph2otelDefenderDeviceStateOptionalNative(t *testing.T) {
	type tenantFacts struct {
		topology *common.TenantTopology
		tenant   string
		rows     []devicefacts.Device
	}
	newFacts := func(id string) tenantFacts {
		t.Helper()
		users := 5 // Select only two of the five seats.
		topology, err := common.ResolveTopology("fictional-shared-device", common.TenantConfig{
			ID: id, UserCount: &users, Sites: []common.SiteConfig{
				{Name: "Office-A", Country: "GB", TimeZone: "UTC", Subnets: []string{"10.42.0.0/24"}},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		world := topology.NewWorld()
		census, err := devicefacts.NewRoster(world, users)
		if err != nil {
			t.Fatal(err)
		}
		var rows []devicefacts.Device
		for i, row := range census {
			// Select outside the Intune families' macOS cohort.
			if (37*i+int(world.Seed%100))%100%5 != 4 && len(rows) < 2 {
				rows = append(rows, row)
			}
		}
		rows[1].EntraID = "" // The second source row has no registration reference.
		return tenantFacts{topology, world.TenantID, rows}
	}
	one := newFacts("aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa")
	two := newFacts("bbbbbbbb-bbbb-8bbb-abbb-bbbbbbbbbbbb")
	for i, row := range one.rows {
		other := two.rows[i]
		if row.Name != other.Name || row.UserID != other.UserID || row.SiteID != other.SiteID || row.DefenderID == other.DefenderID {
			t.Fatal("test needs equal placement and different Defender identities across tenants")
		}
	}
	if one.rows[0].EntraID == "" || two.rows[0].EntraID == "" || one.rows[0].EntraID == two.rows[0].EntraID {
		t.Fatal("test needs separate known registrations in both tenants")
	}

	post, sink := deviceStateNativeSink(t)
	cfg := devicestate.Config{Enabled: true}
	build := func(f tenantFacts, family common.Family) core.Construct {
		t.Helper()
		x, err := graph2otel.BuildWithTopology(f.topology, []common.Family{family}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	withRoster := func(f tenantFacts, rows []devicefacts.Device) common.Family {
		t.Helper()
		family, err := cfg.BuildWithRoster(f.tenant, rows)
		if err != nil {
			t.Fatal(err)
		}
		return family
	}
	start := time.Date(2030, 1, 7, 8, 17, 0, 0, time.UTC) // Monday, after the blob publication lag.
	events := []string{"defender.device_info", "defender.device_network_info", "defender.device_network", "defender.device_logon", "defender.device_event"}
	for _, f := range []tenantFacts{one, two} {
		x := build(f, withRoster(f, f.rows))
		rows := map[string]devicefacts.Device{}
		for _, row := range f.rows {
			rows[row.Name] = row // Witness lookup only; assert the actual machine key below.
		}
		seen := map[string]map[string]bool{}
		for _, at := range []time.Time{start, start.Add(3 * time.Hour)} {
			if err := x.Tick(t.Context(), at, sink); err != nil {
				t.Fatal(err)
			}
			var req *logspb.ExportLogsServiceRequest
			select {
			case req = <-post:
			default:
				t.Fatal("missing native Defender log export")
			}
			for _, r := range req.GetResourceLogs() {
				resource := deviceStateNativeAttrs(r.GetResource().GetAttributes())
				if resource["service.name"].GetStringValue() != "graph2otel" || resource["graph2otel.event_domain"].GetStringValue() != "defender" {
					t.Fatal("wrong native resource")
				}
				for _, s := range r.GetScopeLogs() {
					if s.GetScope().GetName() != "github.com/rknightion/graph2otel" {
						t.Fatal("wrong native scope")
					}
					for _, record := range s.GetLogRecords() {
						event, a := record.GetEventName(), deviceStateNativeAttrs(record.GetAttributes())
						if a["tenant_id"].GetStringValue() != f.tenant || a["ingest_transport"].GetStringValue() != "blob" || record.GetObservedTimeUnixNano() != uint64(at.UnixNano()) || record.GetTimeUnixNano() == 0 || record.GetTimeUnixNano() >= record.GetObservedTimeUnixNano() {
							t.Fatalf("%s: wrong tenant, transport or time", event)
						}
						name := a["device_name"].GetStringValue()
						row, selected := rows[name]
						if !selected || a["device_id"].GetStringValue() != string(row.DefenderID) {
							t.Fatalf("%s: wrong machine key or unselected device %q", event, name)
						}
						switch event {
						case "defender.device_info":
							if _, present := a["os_distribution"]; present {
								t.Error("DeviceInfo asserted an unsupported Windows distribution")
							}
							if a["os_platform"].GetStringValue() != "Windows11" || a["os_version"].GetStringValue() != "10.0.26100" {
								t.Fatal("DeviceInfo lost the Windows platform or build")
							}
						case "defender.device_network_info":
							for _, key := range []string{"network_adapter_name", "network_adapter_type"} {
								if _, present := a[key]; present {
									t.Errorf("DeviceNetworkInfo asserted unsupported Windows %s", key)
								}
							}
							mac := a["mac_address"].GetStringValue()
							if mac == "" || a["network_adapter_status"].GetStringValue() != "Up" || a["tunnel_type"].GetStringValue() != "None" || a["ip_addresses"].GetStringValue() == "" {
								t.Fatal("DeviceNetworkInfo lost the adapter state or address")
							}
							if record.GetBody().GetStringValue() != name+" network info: "+mac+" ()" {
								t.Error("DeviceNetworkInfo body did not render the absent adapter name as the pinned mapper does")
							}
						}
						wantRegistration := ""
						if event == "defender.device_info" {
							wantRegistration = string(row.EntraID)
						}
						registration, present := a["aad_device_id"]
						if present != (wantRegistration != "") || registration.GetStringValue() != wantRegistration || (present && (wantRegistration == string(row.IntuneID) || wantRegistration == string(row.DefenderID) || wantRegistration == a["hardware_uuid"].GetStringValue())) {
							t.Fatalf("%s: wrong optional registration for %q", event, name)
						}
						for _, key := range []string{"join_type", "is_azure_ad_joined", "onboarding_status"} {
							if _, present := a[key]; present {
								t.Fatalf("%s inferred setup field %s for %q", event, key, name)
							}
						}
						if seen[event] == nil {
							seen[event] = map[string]bool{}
						}
						seen[event][name] = true
					}
				}
			}
		}
		for _, event := range events {
			if !seen[event][f.rows[0].Name] {
				t.Fatalf("registered device missing %s witness", event)
			}
		}
		if len(seen) != len(events) || !seen["defender.device_info"][f.rows[1].Name] {
			t.Fatal("unexpected event name or no DeviceInfo witness without registration")
		}
	}

	if err := build(one, withRoster(two, two.rows)).Tick(t.Context(), start, sink); err == nil || len(post) != 0 {
		t.Fatalf("foreign roster must fail without a native export: %v", err)
	}
	legacy, err := cfg.Build()
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []common.Family{withRoster(one, nil), legacy} {
		if err := build(one, model).Tick(t.Context(), start, sink); err != nil || len(post) != 0 {
			t.Fatalf("empty cohort or legacy interval stub produced a native log export: %v", err)
		}
	}
	t.Log("decoded five Defender blob event names; verified machine and optional registration keys, tenant scope and no legacy native logs")
}

func TestGraph2otelDefenderTVMWindowsNative(t *testing.T) {
	topology, err := common.ResolveTopology("fictional-defender-tvm", common.TenantConfig{})
	if err != nil {
		t.Fatal(err)
	}
	world := topology.NewWorld()
	roster, err := devicefacts.NewRoster(world, 5)
	if err != nil {
		t.Fatal(err)
	}
	family, err := (tvm.Config{Enabled: true}).BuildWithFacts(world.TenantID, roster, nil)
	if err != nil {
		t.Fatal(err)
	}
	x, err := graph2otel.BuildWithTopology(topology, []common.Family{family}, nil)
	if err != nil {
		t.Fatal(err)
	}
	post, sink := deviceStateNativeSink(t)
	if err := x.Tick(t.Context(), time.Date(2030, 1, 7, 8, 17, 0, 0, time.UTC), sink); err != nil {
		t.Fatal(err)
	}
	var req *logspb.ExportLogsServiceRequest
	select {
	case req = <-post:
	default:
		t.Fatal("missing native TVM log export")
	}
	nodes, software := 0, 0
	for _, r := range req.GetResourceLogs() {
		for _, s := range r.GetScopeLogs() {
			for _, record := range s.GetLogRecords() {
				a := deviceStateNativeAttrs(record.GetAttributes())
				switch record.GetEventName() {
				case "defender.exposure_graph_node":
					if a["node_label"].GetStringValue() != "device" {
						continue
					}
					nodes++
					if _, present := a["os_version"]; present {
						t.Error("device graph node asserted an unsupported OS version")
					}
					if a["os_platform"].GetStringValue() != "Windows11" || a["os_version_friendly_name"].GetStringValue() != "24H2" || a["entity_id_types"].GetStringValue() != "DeviceInventoryId" || a["entity_ids"].GetStringValue() == "" {
						t.Fatal("device graph node lost existing platform, release label or inventory identity")
					}
				case "defender.software":
					software++
					if a["os_platform"].GetStringValue() != "Windows11" || a["os_version"].GetStringValue() != "10.0.26100" || a["device_id"].GetStringValue() == "" {
						t.Fatal("software inventory lost the Windows platform, build or hunting identity")
					}
				}
			}
		}
	}
	if nodes == 0 || software == 0 {
		t.Fatalf("missing native graph or software witness: nodes=%d software=%d", nodes, software)
	}
}

func deviceStateNativeAttrs(items []*commonpb.KeyValue) map[string]*commonpb.AnyValue {
	out := make(map[string]*commonpb.AnyValue, len(items))
	for _, item := range items {
		out[item.GetKey()] = item.GetValue()
	}
	return out
}

func deviceStateNativeSink(t *testing.T) (<-chan *logspb.ExportLogsServiceRequest, *core.World) {
	t.Helper()
	post := make(chan *logspb.ExportLogsServiceRequest, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/logs" || r.Header.Get("Content-Encoding") != "gzip" {
			http.Error(w, "not a native gzip OTLP logs post", http.StatusBadRequest)
			return
		}
		z, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, "bad gzip", http.StatusBadRequest)
			return
		}
		defer z.Close()
		payload, err := io.ReadAll(z)
		var req logspb.ExportLogsServiceRequest
		if err != nil || proto.Unmarshal(payload, &req) != nil {
			http.Error(w, "bad OTLP payload", http.StatusBadRequest)
			return
		}
		select {
		case post <- &req:
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "unexpected additional logs post", http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	return post, &core.World{OTLPLogs: otlp.NewLogs(srv.URL, "", "", false)}
}
