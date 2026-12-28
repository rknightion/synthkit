// SPDX-License-Identifier: AGPL-3.0-only

package integration

import (
	"compress/gzip"
	"encoding/hex"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	g2o "github.com/rknightion/synthkit/internal/construct/graph2otel"
	intuneplatform "github.com/rknightion/synthkit/internal/construct/graph2otel/intune-platform"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

func TestGraph2otelIntunePlatformNativeOmissions(t *testing.T) {
	const tenant = "10000000-0000-8000-8000-000000000001"
	users := 50 // Includes one pending certificate and leaves outside the selected prefix.
	topology, err := common.ResolveTopology("platform-proof", common.TenantConfig{ID: tenant, Domain: "tenant.example.com", UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	world := topology.NewWorld()
	roster, err := devicefacts.NewRoster(world, 40)
	if err != nil {
		t.Fatal(err)
	}
	family, err := (intuneplatform.Config{Enabled: true}).BuildWithRoster(world, roster)
	if err != nil {
		t.Fatal(err)
	}
	exporter, err := g2o.BuildWithTopology(topology, []common.Family{family}, nil)
	if err != nil {
		t.Fatal(err)
	}
	type packet struct {
		path string
		body []byte
	}
	packets := make(chan packet, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		z, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, "invalid gzip", http.StatusBadRequest)
			return
		}
		defer z.Close()
		body, err := io.ReadAll(z)
		if err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		select {
		case packets <- packet{r.URL.Path, body}:
		default:
			http.Error(w, "extra request", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	// Tuesday's first policy edit and Monday's Cloud PC change are both in the cold windows.
	now := time.Date(2026, 1, 6, 9, 30, 0, 0, time.UTC)
	if err := exporter.Tick(t.Context(), now, &core.World{OTLPLogs: otlp.NewLogs(server.URL, "", "", false), OTLPMetrics: otlp.NewMetrics(server.URL, "", "", false)}); err != nil {
		t.Fatal(err)
	}
	wire := map[string][]byte{}
	for len(packets) > 0 {
		p := <-packets
		wire[p.path] = p.body
	}
	var logs logspb.LogsData
	if err := proto.Unmarshal(wire["/v1/logs"], &logs); err != nil {
		t.Fatal(err)
	}
	resources := logs.GetResourceLogs()
	if len(resources) != 1 || len(resources[0].GetScopeLogs()) != 1 {
		t.Fatal("expected one Intune log resource and scope")
	}
	var domain string
	for _, a := range resources[0].GetResource().GetAttributes() {
		if a.Key == "graph2otel.event_domain" {
			domain = a.GetValue().GetStringValue()
		}
	}
	if domain != "intune" || resources[0].ScopeLogs[0].GetScope().GetName() != "github.com/rknightion/graph2otel" {
		t.Fatal("wrong native Intune log envelope")
	}

	byUPN := map[string]devicefacts.Device{}
	managedIDs, managedNames, otherIDs := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for i, d := range roster {
		byUPN[world.Users[i].UPN] = d
		managedIDs[string(d.IntuneID)], managedNames[d.Name] = true, true
		otherIDs[string(d.EntraID)], otherIDs[string(d.DefenderID)] = true, true
	}
	seen := map[string]bool{}
	// graph2otel 752c2ae joins issued certificates by serial and thumbprint.
	// Compare all three views independently of collection order.
	type certificate struct{ serial, thumbprint string }
	graphCerts, reports, leaves := map[string]certificate{}, map[string]certificate{}, map[string]certificate{}
	var root, issuer, assignment, definition, audit, cloud map[string]string
	leafIssuers := map[string]bool{}
	checkHex := func(key, value string, size int) {
		t.Helper()
		if _, err := hex.DecodeString(value); err != nil || len(value) != size {
			t.Errorf("%s: expected %d hexadecimal characters", key, size)
		}
	}
	for _, r := range resources[0].ScopeLogs[0].LogRecords {
		a := map[string]string{}
		for _, kv := range r.GetAttributes() {
			a[kv.Key] = kv.GetValue().GetStringValue()
			if otherIDs[a[kv.Key]] {
				t.Errorf("%s: another product's endpoint ID escaped through %s", r.EventName, kv.Key)
			}
		}
		if a["tenant_id"] != tenant || r.ObservedTimeUnixNano != uint64(now.UnixNano()) {
			t.Fatalf("%s: wrong tenant or observation time", r.EventName)
		}
		// Test key presence, not the value: even an empty or non-string value
		// would be a false wire claim. Each absence has an emitted row witness.
		omit := func(keys string) {
			for key := range strings.FieldsSeq(keys) {
				if _, exists := a[key]; exists {
					t.Errorf("%s: unexpected key %s", r.EventName, key)
				}
			}
		}
		joined := func(witness, transport string, d devicefacts.Device) {
			seen[witness] = true
			if a["device_id"] != string(d.IntuneID) || a["device_name"] != d.Name || a["ingest_transport"] != transport {
				t.Errorf("%s: wrong Intune endpoint or transport", witness)
			}
		}
		unmanaged := func(upn string) {
			if _, selected := byUPN[upn]; selected {
				seen[r.EventName+" (same user, unmanaged endpoint)"] = true
			}
			if a["elevation_type"] != "UnmanagedElevation" || a["ingest_transport"] != "report_export" || a["device_id"] == "" || a["device_name"] == "" || managedIDs[a["device_id"]] || managedNames[a["device_name"]] {
				t.Errorf("%s: unmanaged reference is missing or claims a managed endpoint", r.EventName)
			}
		}
		omit("aad_device_id managed_device_id")
		identity := func() certificate {
			checkHex("serial_number", a["serial_number"], 16)
			checkHex("thumbprint", a["thumbprint"], 40)
			return certificate{a["serial_number"], a["thumbprint"]}
		}
		// Only the individual event and application report carry the maintenance
		// file's Hash. The denial mapper uses HashValue for a different binary.
		if r.EventName == "intune.epm_elevation_events" || r.EventName == "intune.epm_elevations" {
			if a["file_hash"] != strings.Repeat("ABCD", 16) || a["internal_name"] != "sample-maintenance.exe" {
				t.Error("event and application report must identify the same maintenance file")
			}
		} else {
			omit("file_hash")
		}
		if r.EventName != "intune.epm_denied" {
			omit("hash")
		}
		if r.EventName != "intune.epm_elevation_events" {
			omit("parent_process_name")
		}
		switch r.EventName {
		case "intune.device_certificate":
			switch a["source"] {
			case "managed_device", "user_pfx":
				seen[a["source"]] = true
				omit("device_id device_name enhanced_key_usage key_usage")
				if a["source"] == "user_pfx" {
					omit("device_display_name thumbprint serial_number")
				}
				if a["ingest_transport"] != "graph" || a["id"] == "" || managedIDs[a["id"]] {
					t.Error("Graph certificate must keep a separate record ID")
				}
				if a["issuance_state"] == "issuePending" {
					seen["pending Graph certificate"] = true
					omit("expiration_date_time issuance_date_time thumbprint serial_number")
				} else if a["source"] == "managed_device" {
					graphCerts[a["device_display_name"]] = identity()
				}
			case "":
				if d, ok := byUPN[a["upn"]]; ok {
					joined("selected certificate report", "report_export", d)
				}
				if a["state_bucket"] == "pending" {
					seen["pending report certificate"] = true
					omit("valid_from valid_to subject_name thumbprint serial_number enhanced_key_usage key_usage")
				} else {
					reports[a["device_name"]] = identity()
					if a["enhanced_key_usage"] != "Client Authentication" || a["key_usage"] != "Digital Signature, Key Encipherment" {
						t.Error("issued certificate report lost its usage fields")
					}
				}
			default:
				t.Errorf("unknown certificate source %q", a["source"])
			}
		case "intune.cloud_pki_authority":
			seen[r.EventName] = true
			omit("ocsp_responder_uri device_id device_name revocation_date_time crl_distribution_point_url")
			identity()
			if a["valid_to"] == "" || a["certification_authority_id"] == "" || a["certificate_key_size"] != "rsa4096" ||
				a["hashing_algorithm"] != "sha512" || a["key_platform"] != "hardwareSecurityModule" || a["extended_key_usages"] != "Client auth" ||
				a["geographic_region"] != "Europe" || a["country_name"] != "GB" || a["state_name"] != "England" || a["locality_name"] != "London" ||
				a["organization_name"] != "Fictional Fleet" || a["organization_unit"] != "Device Services" || a["role_scope_tag_ids"] != "0" ||
				a["valid_from"] == "" || a["created_date_time"] != a["valid_from"] || a["last_modified_date_time"] != a["valid_from"] {
				t.Error("authority lost its identity, validity or issuance settings")
			}
			switch a["certification_authority_type"] {
			case "rootCertificationAuthority":
				root = a
				omit("scep_server_url certification_authority_issuer_uri certification_authority_issuer_id declared_valid_to")
				if a["expiry_source"] != "declared" || a["certificate_revocation_list_url"] != "https://pki.example.com/root.crl" {
					t.Error("root lost its declared validity or revocation list")
				}
			case "issuingCertificationAuthority":
				issuer = a
				end, err := time.Parse(time.RFC3339, a["valid_to"])
				if err != nil || a["expiry_source"] != "certificate" || a["declared_valid_to"] != end.Add(24*time.Hour).Format(time.RFC3339) ||
					r.GetSeverityNumber() != logspb.SeverityNumber_SEVERITY_NUMBER_WARN || a["scep_server_url"] != "https://pki.example.com/scep" ||
					a["certification_authority_issuer_uri"] != "https://pki.example.com/root.cer" || a["certificate_revocation_list_url"] != "https://pki.example.com/issuing.crl" {
					t.Error("issuer lost its endpoints or certificate validity discrepancy")
				}
			default:
				t.Error("unexpected authority type")
			}
		case "intune.cloud_pki_leaf_certificate":
			omit("ocsp_responder_uri declared_valid_to scep_server_url certificate_revocation_list_url")
			leaves[a["device_name"]] = identity()
			leafIssuers[a["certification_authority_id"]] = true
			if a["crl_distribution_point_url"] != "https://pki.example.com/issuing.crl" || a["certification_authority_issuer_uri"] != "https://pki.example.com/issuing.cer" ||
				a["key_usages"] != "KeyEncipherment,DigitalSignature" || a["extended_key_usages"] != "1.3.6.1.5.5.7.3.2" {
				t.Error("leaf lost its issuing authority endpoints or usages")
			}
			if a["certificate_status"] == "revoked" {
				seen["revoked leaf"] = true
				if a["revocation_date_time"] != now.Add(-24*time.Hour).Format(time.RFC3339) || a["user_id"] != world.Users[2].ID {
					t.Error("wrong revocation time or user")
				}
			} else {
				omit("revocation_date_time")
			}
			if a["leaf_certificate_id"] == "" || managedIDs[a["leaf_certificate_id"]] || a["valid_from"] == "" || a["valid_to"] == "" || a["device_name"] == "" {
				t.Error("leaf lost independent record identity, name or validity")
			}
			if d, ok := byUPN[a["user_principal_name"]]; ok {
				joined("selected PKI leaf", "graph", d)
			} else {
				seen["unmatched PKI leaf"] = true
				omit("device_id")
			}
		case "intune.epm_elevation_events":
			omit("rule_id policy_id policy_name justification")
			if a["parent_process_name"] != "powershell.exe" {
				t.Error("missing EPM parent process")
			}
			if r.TimeUnixNano == 0 || r.TimeUnixNano >= r.ObservedTimeUnixNano || a["elevation_id"] == "" || a["elevation_id"] == a["device_id"] {
				t.Error("EPM event lost its independent ID or source time")
			}
			if a["elevation_type"] == "UnmanagedElevation" {
				unmanaged(a["upn"])
			} else if d, ok := byUPN[a["upn"]]; ok && a["elevation_type"] == "ManagedElevation" {
				joined("selected managed elevation", "report_export", d)
			}
		case "intune.epm_denied":
			omit("elevation_id rule_id policy_id policy_name")
			if a["hash"] != strings.Repeat("DCBA", 16) || a["file_name"] != "sample-blocked.exe" {
				t.Error("wrong denied binary or fingerprint")
			}
			unmanaged(a["user_name"])
		case "intune.epm_elevations", "intune.epm_elevations_by_publisher", "intune.epm_elevations_by_user":
			seen[r.EventName] = true
			omit("device_id device_name elevation_id rule_id policy_id policy_name")
		case "intune.role_definition":
			definition = a
			omit("scope_members resource_scopes")
		case "intune.role_assignment":
			assignment = a
			omit("actions not_allowed_actions")
		case "intune.audit_event":
			audit = a
		case "intune.cloud_pc_audit":
			cloud = a
			omit("actor_application_display_name")
		}
	}
	if len(graphCerts) != users-1 || !maps.Equal(graphCerts, reports) || !maps.Equal(graphCerts, leaves) {
		t.Error("issued certificate identities must join across Graph, report and PKI")
	}
	if root == nil || issuer == nil || root["thumbprint"] == issuer["thumbprint"] || root["serial_number"] == issuer["serial_number"] ||
		issuer["certification_authority_issuer_id"] != root["certification_authority_id"] || len(leafIssuers) != 1 || !leafIssuers[issuer["certification_authority_id"]] {
		t.Error("broken root, issuing authority or leaf join")
	}
	if definition["role_id"] == "" || definition["role_id"] != assignment["role_id"] || definition["role_scope_tag_ids"] != "0" || assignment["role_scope_tag_ids"] != "0" ||
		definition["actions"] != "Microsoft.Intune_ManagedDevices_Read" || definition["not_allowed_actions"] != "Microsoft.Intune_ManagedDevices_Delete" ||
		definition["description"] != "Read managed devices" || assignment["description"] != "Read fleet inventory" || assignment["members"] != world.Users[0].ID ||
		assignment["scope_members"] == "" || assignment["scope_members"] != assignment["resource_scopes"] {
		t.Error("wrong RBAC assignment, action list or scope")
	}
	if audit["activity"] != "Create" || audit["actor_application_display_name"] != "Fictional Admin Portal" || audit["actor_application_id"] == "" ||
		audit["actor_application_id"] != cloud["actor_application_id"] || cloud["modified_property_names"] != "DisplayName,ResetEnabled" {
		t.Error("audit records lost the admin application or changed property names")
	}
	for _, name := range []string{
		"managed_device", "user_pfx", "pending Graph certificate", "pending report certificate", "selected certificate report",
		"intune.cloud_pki_authority", "selected PKI leaf", "unmatched PKI leaf", "revoked leaf", "selected managed elevation",
		"intune.epm_elevation_events (same user, unmanaged endpoint)", "intune.epm_denied (same user, unmanaged endpoint)",
		"intune.epm_elevations", "intune.epm_elevations_by_publisher", "intune.epm_elevations_by_user",
	} {
		if !seen[name] {
			t.Errorf("no native row witnessed %s", name)
		}
	}

	var metrics metricspb.MetricsData
	if err := proto.Unmarshal(wire["/v1/metrics"], &metrics); err != nil {
		t.Fatal(err)
	}
	var product []string
	for _, resource := range metrics.ResourceMetrics {
		for _, scope := range resource.ScopeMetrics {
			for _, m := range scope.Metrics {
				points := append(m.GetGauge().GetDataPoints(), m.GetSum().GetDataPoints()...)
				if strings.HasPrefix(m.Name, "intune.") && len(points) != 0 {
					product = append(product, m.Name)
				}
				for _, p := range points {
					for _, a := range p.Attributes {
						value := a.GetValue().GetStringValue()
						if slices.Contains([]string{"device_id", "device_name", "aad_device_id", "managed_device_id"}, a.Key) || managedIDs[value] || managedNames[value] || otherIDs[value] {
							t.Errorf("%s leaks an endpoint metric dimension: %s", m.Name, a.Key)
						}
					}
				}
			}
		}
	}
	for _, signal := range []string{"intune.cert_inventory.state", "intune.cloud_pki.leaf_certificates", "intune.epm_elevation_events.count", "intune.epm_denied.denials"} {
		if !slices.Contains(product, signal) {
			t.Errorf("missing metric witness for %s", signal)
		}
	}
}
