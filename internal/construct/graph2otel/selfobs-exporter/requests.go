// SPDX-License-Identifier: AGPL-3.0-only

package selfobsexporter

import (
	"cmp"
	"maps"
	"slices"
	"sort"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Names passed to exportjob.Export by the corresponding Intune collectors.
var reports = map[string]string{
	"intune.device_boot_security":              "WindowsDeviceHealthAttestationReport",
	"intune.device_attestation":                "TpmAttestationStatus",
	"intune.devices_without_compliance_policy": "DevicesWithoutCompliancePolicy",
	"intune.noncompliant_settings":             "NoncompliantDevicesAndSettings",
	"intune.firewall_status":                   "FirewallStatus",
	"intune.defender_agents":                   "DefenderAgents",
	"intune.app_install_status":                "AppInstallStatusAggregate",
	"intune.config_assignment_status":          "DeviceAssignmentStatusByConfigurationPolicy",
	"intune.config_profile_device_status":      "DeviceStatusesByConfigurationProfile",
	"intune.config_setting_status":             "PerSettingDeviceSummaryByConfigurationPolicy",
	"intune.autopilot_deployment":              "AutopilotV2DeploymentStatus",
	"intune.autopilot_deployment_apps":         "AutopilotV2DeploymentStatusDetailedAppInfo",
	"intune.autopilot_deployment_scripts":      "AutopilotV2DeploymentStatusDetailedScriptInfo",
	"intune.driver_update_summary":             "DriverUpdatePolicyStatusSummary",
	"intune.feature_update_devices":            "FeatureUpdateDeviceState",
	"intune.feature_update_summary":            "FeatureUpdatePolicyStatusSummary",
	"intune.quality_update_summary":            "QualityUpdatePolicyStatusSummary",
	"intune.cert_inventory":                    "AllDeviceCertificates",
	"intune.epm_denied":                        "EpmDeniedReport",
	"intune.epm_elevation_events":              "EpmElevationReportElevationEvent",
	"intune.epm_elevations":                    "EpmAggregationReportByApplication",
	"intune.epm_elevations_by_publisher":       "EpmAggregationReportByPublisher",
	"intune.epm_elevations_by_user":            "EpmAggregationReportByUser",
}

var commands = map[string][]string{
	"m365.exchange_accepted_domains":  {"Get-AcceptedDomain"},
	"m365.exchange_dkim":              {"Get-DkimSigningConfig"},
	"m365.exchange_audit_config":      {"Get-AdminAuditLogConfig"},
	"m365.exchange_org_config":        {"Get-OrganizationConfig"},
	"m365.exchange_connectors":        {"Get-InboundConnector", "Get-OutboundConnector"},
	"m365.exchange_mailboxes":         {"Get-Mailbox"},
	"m365.exchange_transport_rules":   {"Get-TransportRule"},
	"m365.exchange_audit_bypass":      {"Get-MailboxAuditBypassAssociation"},
	"m365.exchange_connection_filter": {"Get-HostedConnectionFilterPolicy"},
	"m365.exchange_outbound_spam":     {"Get-HostedOutboundSpamFilterPolicy"},
	"m365.exchange_remote_domains":    {"Get-RemoteDomain"},
	"m365.inbox_rules":                {"Get-InboxRule"},
	"m365.mailbox_delegation":         {"Get-MailboxPermission", "Get-RecipientPermission"},
	"m365.message_trace":              {"Get-MessageTraceV2"},
	"defender.quarantine":             {"Get-QuarantineMessage"},
	"defender.allow_block_list":       {"Get-TenantAllowBlockListItems", "Get-TenantAllowBlockListSpoofItems"},
	"defender.mdo_policies":           {"Get-HostedContentFilterPolicy", "Get-MalwareFilterPolicy", "Get-AntiPhishPolicy", "Get-SafeLinksPolicy", "Get-SafeAttachmentPolicy", "Get-AtpPolicyForO365", "Get-TeamsProtectionPolicy"},
	"defender.mdo_rules":              {"Get-ATPProtectionPolicyRule", "Get-EOPProtectionPolicyRule", "Get-ATPBuiltInProtectionRule", "Get-HostedContentFilterRule", "Get-MalwareFilterRule", "Get-AntiPhishRule", "Get-SafeLinksRule", "Get-SafeAttachmentRule", "Get-TeamsProtectionPolicyRule", "Get-HostedOutboundSpamFilterRule"},
}
var admin = map[string][]string{
	"teams.network_topology":  {"TenantNetworkRegion", "TenantNetworkSite", "TenantNetworkSubnet"},
	"teams.pstn_gateways":     {"OnlinePSTNGateway"},
	"teams.sip_device_policy": {"TeamsSipDevicesConfiguration", "TeamsIPPhonePolicy"},
	"teams.auto_attendants":   {"auto-attendants"},
	"teams.call_queues":       {"callqueues"},
}
var queries = map[string][]string{
	"defender.exposure_graph":     {"eg_node_census", "eg_edge_census"},
	"defender.oauth_app":          {"oauth_summary"},
	"defender.secure_config":      {"secureconfig_assessments", "secureconfig_risk"},
	"defender.software_inventory": {"software_summary"},
	"defender.vulnerabilities":    {"vuln_summary"},
}

type request struct{ client, method, label string }

// Fixed single-page reads in the modelled inventory at graph2otel a9f64b76.
// Count each selected list, report, count query or overview separately.
// The matching internal/collectors subpackages own the source operations.
// A plain list takes one GET. The source records data-dependent lookups,
// batch POSTs and hunting queries on the same read as its source rows.
var snapshotGETs = map[string]uint64{
	"entra.agent_governance":        4,
	"entra.agreements":              2,
	"entra.app_ownership":           3,
	"entra.conditional_access":      2,
	"entra.consent":                 2,
	"entra.credential_expiry":       2,
	"entra.cross_tenant_access":     3,
	"entra.deleted_items":           5,
	"entra.devices":                 15,
	"entra.directory_counts":        5,
	"entra.directory_recovery":      2,
	"entra.groups":                  11,
	"entra.gsa":                     6,
	"entra.licensing":               2,
	"entra.pim_alerts":              3,
	"entra.pim_role_policies":       2,
	"entra.related_tenants":         2,
	"entra.risk":                    2,
	"entra.roles":                   7,
	"entra.secure_score":            2,
	"entra.service_activity":        19,
	"entra.signin_activity":         3,
	"entra.tenant_policy":           6,
	"entra.users":                   12,
	"intune.app_protection":         6,
	"intune.apple_tokens":           3,
	"intune.autopilot":              4,
	"intune.certificates":           3,
	"intune.cloud_pki":              3,
	"intune.compliance":             5,
	"intune.config_profiles":        3,
	"intune.connectors":             4,
	"intune.devices":                2,
	"intune.endpoint_analytics":     11,
	"intune.gpo_analytics":          2,
	"intune.mobile_apps":            3,
	"intune.rbac":                   3,
	"intune.remediation_run_states": 2,
	"intune.scripts":                4,
	"intune.settings_catalog":       6,
	"intune.updates":                7,
	"intune.windows_updates":        2,
	"m365.collaboration_activity":   3,
	"m365.storage":                  4,
	"m365.teams_usage":              3,
	"mdca.cloud_discovery":          2,
	"purview.retention_labels":      2,
}

type reportJob struct {
	count uint64
	size  int
}

func observeRequests(c common.Collector, requests map[request]uint64, jobs map[string]reportJob, size int, h *common.Handoff) {
	add := func(client, method string, labels ...string) {
		for _, label := range labels {
			requests[request{client, method, label}]++
		}
	}
	switch c.Transport {
	case common.TransportGraph:
		if labels := queries[c.Name]; len(labels) > 0 {
			add("hunt", "POST", labels...)
			add("hunt", "POST", h.HuntQueries...)
		} else {
			requests[request{"", "GET", ""}] += max(1, snapshotGETs[c.Name]) + h.ExtraGraphGETs
			if h.GraphBatches > 0 {
				requests[request{"", "POST", ""}] += h.GraphBatches
			}
		}
	case common.TransportAuditQuery:
		add("", "POST", "")
		add("", "GET", "")
	case common.TransportReportExport:
		if name := reports[c.Name]; name != "" {
			jobs[name] = reportJob{count: jobs[name].count + 1, size: size}
			add("", "POST", "")
			add("", "GET", "")
		}
	case common.TransportTeamsAdmin:
		add("teams_admin", "GET", admin[c.Name]...)
	case common.TransportExchangeOnline:
		add("exo", "POST", commands[c.Name]...)
		switch c.Name {
		case "defender.mdo_rules":
			// mdorules fetches the policies independently for its join.
			add("exo", "POST", commands["defender.mdo_policies"]...)
		case "defender.allow_block_list":
			// allowblocklist issues the same cmdlet for Sender, Url,
			// FileHash and IP. One invocation is in commands above.
			requests[request{"exo", "POST", "Get-TenantAllowBlockListItems"}] += 3
		}
	case common.TransportMDCA:
		add("mdca", "POST", "governance")
	case common.TransportO365Activity:
		add("o365activity", "GET", "subscriptions/content")
	}
}

// Model a small, single-page response per logical read. List requests are
// subsecond, Teams admin lists take one second and server-side hunting
// takes several seconds. Bucket boundaries are the pinned transport defaults.
func publishRequests(t *common.Tick, requests map[request]uint64, jobs map[string]reportJob) {
	for _, r := range slices.SortedFunc(maps.Keys(requests), func(a, b request) int {
		return cmp.Or(cmp.Compare(a.client, b.client), cmp.Compare(a.method, b.method), cmp.Compare(a.label, b.label))
	}) {
		host, attr, seconds := "graph.microsoft.com", "", 0.25
		bounds := []float64{.05, .1, .25, .5, 1, 2.5, 5, 10, 30}
		switch r.client {
		case "exo":
			host, attr, seconds = "outlook.office365.com", "exo.cmdlet", 1
			bounds = []float64{.1, .25, .5, 1, 2.5, 5, 10, 30, 60}
		case "teams_admin":
			host, attr, seconds = "api.interfaces.records.teams.microsoft.com", "teams_admin.resource", 1
			bounds = []float64{.1, .25, .5, 1, 2.5, 5, 10, 30}
		case "hunt":
			attr, seconds = "hunt.query", 5
			bounds = []float64{.25, .5, 1, 2.5, 5, 10, 30, 60, 120}
		case "mdca":
			host, attr = "discovery.example.com", "mdca.operation"
		case "o365activity":
			host, attr = "manage.office.com", "o365.operation"
		}
		attrs := map[string]any{"http.request.method": r.method, "http.response.status_code": 200, "server.address": host}
		prefix := "graph2otel."
		if attr != "" {
			attrs[attr] = r.label
			prefix += r.client + "."
		}
		n := requests[r]
		buckets := make([]uint64, len(bounds)+1)
		buckets[sort.SearchFloat64s(bounds, seconds)] = n
		t.Emitter.Metric(otlp.Metric{Name: prefix + "http.client.request.duration", Unit: "s", Kind: otlp.MetricHistogram, Histograms: []otlp.HistogramPoint{{
			Time: t.Now, Start: t.Process.Started, Attrs: attrs, Bounds: bounds, BucketCounts: buckets, Count: n, Sum: float64(n) * seconds, Min: seconds, Max: seconds, HasMinMax: true,
		}}})
	}
	// A small export completes on the first status check after the pinned
	// three-second initial delay. Include create and status request times.
	for _, name := range slices.Sorted(maps.Keys(jobs)) {
		for _, d := range []struct {
			suffix, unit string
			value        float64
		}{
			// exportjob.baselineThrottleExhausted adds zero on entry for this report.
			{"throttle_exhausted", "{job}", 0},
			{"bytes", "By", float64(jobs[name].size)},
			{"jobs", "{job}", float64(jobs[name].count)}, {"poll_count", "{poll}", 1}, {"duration", "s", 3.5},
		} {
			if d.suffix == "bytes" && jobs[name].size == 0 {
				continue
			}
			m := otlp.Metric{Name: "graph2otel.report_job." + d.suffix, Unit: d.unit, Kind: otlp.MetricGauge}
			p := otlp.NumberPoint{Time: t.Now, Value: d.value, Attrs: map[string]any{"report_name": name}}
			if d.suffix == "jobs" || d.suffix == "throttle_exhausted" {
				m.Kind, m.Monotonic, p.Start = otlp.MetricSum, true, t.Process.Started
			}
			if d.suffix == "jobs" {
				p.Attrs["result"] = "completed"
			}
			m.Numbers = []otlp.NumberPoint{p}
			t.Emitter.Metric(m)
		}
	}
}
