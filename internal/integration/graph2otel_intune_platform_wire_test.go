// SPDX-License-Identifier: AGPL-3.0-only

package integration

import (
	"compress/gzip"
	"io"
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
	now := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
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
		switch r.EventName {
		case "intune.device_certificate":
			omit("thumbprint serial_number")
			switch a["source"] {
			case "managed_device", "user_pfx":
				seen[a["source"]] = true
				omit("device_id device_name")
				if a["source"] == "user_pfx" {
					omit("device_display_name")
				}
				if a["ingest_transport"] != "graph" || a["id"] == "" || managedIDs[a["id"]] {
					t.Error("Graph certificate must keep a separate record ID")
				}
				if a["issuance_state"] == "issuePending" {
					seen["pending Graph certificate"] = true
					omit("expiration_date_time issuance_date_time")
				}
			case "":
				if d, ok := byUPN[a["upn"]]; ok {
					joined("selected certificate report", "report_export", d)
				}
				if a["state_bucket"] == "pending" {
					seen["pending report certificate"] = true
					omit("valid_from valid_to subject_name")
				}
			default:
				t.Errorf("unknown certificate source %q", a["source"])
			}
		case "intune.cloud_pki_authority":
			seen[r.EventName] = true
			omit("thumbprint serial_number certificate_revocation_list_url scep_server_url certification_authority_issuer_uri ocsp_responder_uri declared_valid_to device_id device_name")
			if a["expiry_source"] != "declared" || a["valid_to"] == "" || a["certification_authority_id"] == "" {
				t.Error("authority must keep its declared validity and record identity")
			}
		case "intune.cloud_pki_leaf_certificate":
			omit("thumbprint serial_number crl_distribution_point_url certification_authority_issuer_uri ocsp_responder_uri")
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
			omit("file_hash rule_id policy_id policy_name justification parent_process_name")
			if r.TimeUnixNano == 0 || r.TimeUnixNano >= r.ObservedTimeUnixNano || a["elevation_id"] == "" || a["elevation_id"] == a["device_id"] {
				t.Error("EPM event lost its independent ID or source time")
			}
			if a["elevation_type"] == "UnmanagedElevation" {
				unmanaged(a["upn"])
			} else if d, ok := byUPN[a["upn"]]; ok && a["elevation_type"] == "ManagedElevation" {
				joined("selected managed elevation", "report_export", d)
			}
		case "intune.epm_denied":
			omit("hash elevation_id rule_id policy_id policy_name")
			unmanaged(a["user_name"])
		case "intune.epm_elevations", "intune.epm_elevations_by_publisher", "intune.epm_elevations_by_user":
			seen[r.EventName] = true
			omit("device_id device_name elevation_id file_hash hash rule_id policy_id policy_name")
		}
	}
	for _, name := range []string{
		"managed_device", "user_pfx", "pending Graph certificate", "pending report certificate", "selected certificate report",
		"intune.cloud_pki_authority", "selected PKI leaf", "unmatched PKI leaf", "selected managed elevation",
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
