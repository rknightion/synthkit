// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"context"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const deviceTenant = "dddddddd-dddd-8ddd-addd-dddddddddddd"

// The eight-user office cannot exercise the flagged app registration or
// all compliance and analytics cohorts. Use a separate tenant, keeping each
// catalogue union and dashboard expression within a single capture.
func captureDeviceInputs(t *testing.T, cat catalogue) capture {
	t.Helper()
	const declaration = `name: device-coverage
environments:
  - name: prod
integrations:
  graph2otel:
    selfobs_collectors: {enabled: true}
    tenant: {id: ` + deviceTenant + `, user_count: 200}
    intune_devices: {enabled: true}
    intune_config: {enabled: true}
    intune_analytics: {enabled: true}
    intune_updates: {enabled: true}
`
	reg := runner.Catalog()
	bp, err := blueprint.Load([]byte(declaration), reg)
	if err != nil {
		t.Fatal(err)
	}
	metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
	metrics.Capture, logs.Capture = true, true
	run := runner.New(runner.Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, runner.Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	// The first two polls follow a failed and a successful preparation in
	// the deployment report. Sample the existing phases without replaying
	// skipped windows or changing the frequency of events.
	for _, at := range []time.Time{
		time.Date(2026, 10, 21, 4, 0, 0, 0, time.UTC),
		time.Date(2026, 11, 25, 22, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 2, 8, 20, 0, 0, time.UTC), // enrolment
		time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC), // compliance alert and pilot pause
		time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC), // registration sync retry
	} {
		if err := run.RunOnce(t.Context(), at); err != nil {
			t.Fatalf("device poll %s: %v", at, err)
		}
	}
	got, err := observed(cat, deviceTenant, metrics.Captured(), logs.Captured())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func deviceWitness(cat catalogue, devices capture, other inputWitness) inputWitness {
	witness := devices.fixtureWitness(cat, deviceTenant)
	return func(r requirement) (bool, error) {
		switch r.signal.family {
		case "intune-devices", "intune-config", "intune-analytics", "intune-updates":
			// Keep dashboard inputs from the main fixture eligible too.
			// Evaluate the whole expression once per tenant, never a union.
			if r.expr != nil {
				if ok, err := other(r); ok || err != nil {
					return ok, err
				}
			}
			return witness(r)
		}
		return other(r)
	}
}

// Conditional fields at graph2otel 752c2ae. Keep these catalogue events
// pending until the entire key union is observed. checkDeviceInputs also
// requires every one of these events to exist with all its other keys.
var deviceCatalogueGaps = map[string][]string{
	// compliancealerts, deviceattestation, deviceencryption and hardwareinventory
	// omit absent source detail. The fictional workstations have no cellular
	// inventory or reported FileVault flags.
	"intune.compliance_alert":   {"device_net_bios_name", "scale_unit", "scenario_name"},
	"intune.device_attestation": {"attestation_status_detail", "tpm_manufacturer"},
	"intune.device_encryption":  {"file_vault_states"},
	"intune.device_hardware": {
		"battery_level_percentage", "cellular_technology", "device_guard_hardware_requirement_state", "device_licensing_status",
		"esim_identifier", "imei", "operating_system_edition", "operating_system_language", "phone_number", "subscriber_carrier",
		"system_management_bios_version", "tpm_manufacturer", "tpm_version", "wired_ipv4_addresses",
	},
	// enrollmentevents fails before registration, manageddevices/blob has
	// no partner or Wi-Fi facts, and noncompliantsettings has no error.
	"intune.enrollment_event":     {"device_id", "os_version"},
	"intune.managed_device":       {"partner_reported_threat_state", "wifi_mac_address"},
	"intune.noncompliant_setting": {"error_code"},
	// endpointanalytics.collectWorkFromAnywhere emits only failed checks.
	"intune.device_work_from_anywhere": {"processor_family_check_failed", "secure_boot_check_failed", "tpm_check_failed"},
	// Defender deviceinfo, devicelogon, devicenetwork and devicenetworkinfo
	// copy optional columns from the source record. No join, distribution,
	// adapter detail or additional payload is established for this cohort.
	"defender.device_info":         {"client_version", "is_azure_ad_joined", "join_type", "onboarding_status", "os_distribution", "registry_device_tag"},
	"defender.device_logon":        {"additional_fields"},
	"defender.device_network":      {"additional_fields"},
	"defender.device_network_info": {"network_adapter_name", "network_adapter_type"},
	// The pinned TVM key unions also include unrelated node and edge types,
	// verified publishers and optional bulletin details absent from this office.
	"defender.oauth_app":           {"verified_publisher_id", "verified_publisher_name"},
	"defender.vulnerability":       {"cvss_vector", "recommended_security_update"},
	"defender.exposure_graph_edge": {"delegated_permissions", "has_primary_refresh_token", "is_local_admin", "logon_methods", "role_permissions", "user_rights"},
	"defender.exposure_graph_node": {
		"account_domain", "account_upn", "agent_id", "agent_name",
		"agent_version", "alternative_names", "base_model_name", "base_model_version",
		"collection_type", "created_by", "created_date_time", "criticality_level",
		"criticality_rule_names", "deprecation_date", "email_address", "exposure_score",
		"has_ad_leaked_credentials", "has_leaked_credentials", "hierarchy_identifier", "hierarchy_type",
		"identity_type", "is_customer_facing", "is_excluded", "is_expired",
		"is_hybrid_azure_ad_joined", "model_name", "model_version", "os_version",
		"platform", "primary_provider", "published_agent_indicator", "published_status",
		"publisher_name", "recommendation_category", "risk_score", "rule_based_criticality_level",
		"saas_name", "security_issue", "severity", "subscription_name",
		"task_capabilities",
	},
}

func checkDeviceInputs(t *testing.T, cat catalogue, devices, office capture, pending fs.FS, reqs []requirement, baseline inputWitness) {
	t.Helper()
	for name, gaps := range deviceCatalogueGaps {
		rows := devices.catalogue.logs[name]
		if family := cat.logs[name].family; family == "defender-device-state" || family == "defender-tvm" {
			rows = office.catalogue.logs[name]
		}
		if len(rows) == 0 {
			t.Fatalf("no registered rows for %s", name)
		}
		var missing []string
		for _, key := range cat.logs[name].keys {
			if !slices.ContainsFunc(rows, func(row logSample) bool { return slices.Contains(row.keys, key) }) {
				missing = append(missing, key)
			}
		}
		if !slices.Equal(missing, gaps) {
			t.Errorf("%s: missing %v, expected only %v", name, missing, gaps)
		}
	}

	t.Run("actual_device_removals", func(t *testing.T) {
		// Remove one observed event per family from a copy of its catalogue
		// inventory. Dashboard inputs and other families stay intact.
		removed := map[string]string{
			"intune.device_boot_security": "intune-devices",
			"intune.app_registration":     "intune-config",
			"intune.autopilot_event":      "intune-updates",
			"intune.device_startup":       "intune-analytics",
			"intune.connector":            "intune-platform",
			"defender.device_file":        "defender-device-activity",
			"defender.device_event":       "defender-device-state",
			"defender.secure_config":      "defender-tvm",
		}
		office.catalogue.logs = maps.Clone(office.catalogue.logs)
		devices.catalogue.logs = maps.Clone(devices.catalogue.logs)
		for name := range removed {
			delete(office.catalogue.logs, name)
			delete(devices.catalogue.logs, name)
		}
		without := deviceWitness(cat, devices, office.witness)
		problems := checkPending(pending, reqs, func(r requirement) (bool, error) {
			if r.expr == nil && removed[r.signal.name] != "" {
				return without(r)
			}
			return baseline(r)
		})
		for _, err := range problems {
			name, _, _ := strings.Cut(strings.TrimPrefix(err.Error(), "catalogue/log/"), ":")
			if family := removed[name]; family == "" || err.Error() != "catalogue/log/"+name+": uncovered and not pending in "+family+".json" {
				t.Fatalf("unexpected removal diagnosis: %s", err)
			}
			delete(removed, name)
		}
		if len(removed) != 0 {
			t.Errorf("undetected removals: %v", removed)
		}
	})
}

func TestDeviceLogClocks(t *testing.T) {
	now := time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ name, route string }{
		{"defender.secure_config", "graph"}, {"defender.software", "graph"}, {"defender.vulnerability", "graph"},
		{"defender.exposure_graph_edge", "graph"}, {"defender.exposure_graph_node", "graph"}, {"defender.oauth_app", "graph"},
		{"intune.device_encryption", "graph"},
		{"intune.device_startup_process", "graph"},
		{"intune.device_certificate", "graph"},
		{"intune.device_certificate", "report_export"},
		{"intune.epm_elevations", "report_export"},
	} {
		row := otlp.LogRecord{EventName: tc.name, ObservedTime: now, Attrs: map[string]any{"ingest_transport": tc.route}}
		if at, clock, err := logObservationTime(row); err != nil || clock != "collection" || at != now {
			t.Errorf("%s/%s: expected collection clock, got %v/%s, %v", tc.name, tc.route, at, clock, err)
		}
		row.Time = now.Add(-time.Minute)
		if _, _, err := logObservationTime(row); err == nil || !strings.Contains(err.Error(), "invented source timestamp") {
			t.Errorf("%s: accepted fabricated source timestamp: %v", tc.name, err)
		}
		row.Time = time.Time{}
		row.Attrs["ingest_transport"] = "blob"
		if _, _, err := logObservationTime(row); err == nil || !strings.Contains(err.Error(), "transport") {
			t.Errorf("%s: accepted wrong snapshot route: %v", tc.name, err)
		}
	}
	// At 752c2ae logpipeline assigns the source time for enrolment, audit
	// and Autopilot events. The other mappers assign it directly.
	for _, name := range []string{
		"intune.enrollment_event", "intune.audit_event", "intune.autopilot_event", "intune.device_startup",
		"intune.cloud_pc_audit", "intune.compliance_alert", "intune.epm_elevation_events", "intune.managed_device",
		"defender.device_info", "defender.device_process", "intune.device_encryption.unlisted",
	} {
		row := otlp.LogRecord{EventName: name, ObservedTime: now}
		if _, _, err := logObservationTime(row); err == nil || !strings.Contains(err.Error(), "missing source timestamp") {
			t.Errorf("%s: missing event clock not rejected: %v", name, err)
		}
	}
}
