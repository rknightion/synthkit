// SPDX-License-Identifier: AGPL-3.0-only

package entrasignin

import (
	"math/rand/v2"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func (s *streams) audit(user common.User, at time.Time) otlp.LogRecord {
	return s.auditRecord(at, "Device", "Update device", s.devices[user.ID].Name, 1, "Included Updated Properties,IsCompliant,TargetId.DeviceId,TargetId.DeviceOSType")
}

func (s *streams) roleAssignment(at time.Time) otlp.LogRecord {
	// The role itself is the second target with no display name.
	rec := s.auditRecord(at, "RoleManagement", "Add member to role", s.worker.name, 2, "Role.DisplayName,Role.ObjectID,Role.TemplateId,Role.WellKnownObjectName,TargetId.ServicePrincipalNames")
	rec.Attrs["role_name"] = "Purview Workload Content Writer"
	return rec
}

func (s *streams) appAssignment(at time.Time) otlp.LogRecord {
	rec := s.auditRecord(at, "ApplicationManagement", "Add app role assignment to service principal", s.directory.name, 1, "AppRole.DisplayName,AppRole.Id,AppRole.Value,AppRoleAssignment.CreatedDateTime,ServicePrincipal.AppId,ServicePrincipal.DisplayName")
	rec.Attrs["granted_scope"] = "TeamSettings.Read.All"
	return rec
}

func (s *streams) auditRecord(at time.Time, category, action, target string, count int64, properties string) otlp.LogRecord {
	return eventLog("entra.directory_audit", category+": "+action+" (success)", otlp.SeverityInfo, at, map[string]any{
		"id": ledger.NewEventGUID(), "correlation_id": ledger.NewEventGUID(),
		"category": category, "activity_display_name": action, "result": "success", "logged_by_service": "Core Directory",
		"initiator_app_display_name": s.managed.name, "initiator_service_principal_id": s.managed.objectID,
		"target_resource_count": count, "target_display_names": target, "modified_property_names": properties,
	})
}

func (s *streams) provision(user common.User, at time.Time) otlp.LogRecord {
	return eventLog("entra.provisioning", "provisioning update: success", otlp.SeverityInfo, at, map[string]any{
		"id": ledger.NewEventGUID(), "change_id": ledger.NewEventGUID(), "cycle_id": ledger.NewEventGUID(),
		"job_id":              objectID(s.tenantID, "sync-job", s.worker.objectID),
		"provisioning_action": "update", "status": "success",
		"source_identity_id": user.ID, "source_identity_display_name": user.DisplayName,
		"target_identity_id": objectID(s.tenantID, "sync-target", user.ID), "target_identity_display_name": user.DisplayName,
		"service_principal_id": s.worker.objectID, "service_principal_name": s.worker.name,
	})
}

func (s *streams) notification(rng *rand.Rand, user common.User, at time.Time) otlp.LogRecord {
	const op = "NotificationPublisherWorker"
	const result = "200 OK: Successfully published notifications to the event hub."
	return eventLog("entra.graph_notifications", op+": "+result, otlp.SeverityInfo, at, map[string]any{
		"application_id": s.worker.appID, "subscription_id": objectID(s.tenantID, "subscription", s.worker.appID),
		"workload_namespace": "Microsoft.DirectoryServices", "operation_type": op,
		"correlation_id": ledger.NewEventGUID(), "context_id": user.ID, "account_type": "AAD", "location": "North Europe",
		"result_status_code": int64(200), "result_description": result, "duration_ms": 10 + rng.Int64N(40), "is_replay": false,
	})
}

func (s *streams) traffic(rng *rand.Rand, office office, user common.User, at time.Time) otlp.LogRecord {
	destination := "workspace." + s.domain
	// The GSA mapper retains JSON numbers as doubles, including ports and bytes.
	attrs := map[string]any{
		"transaction_id": ledger.NewEventGUID(), "connection_id": activityID() + ".0",
		"device_operating_system": "Windows 11 Enterprise Evaluation", "device_operating_system_version": "10.0.26200",
		"agent_version": "2.31.125", "initiating_process_name": "FileSyncHelper.exe",
		"pop_processing_region": "UKSouth",
		"traffic_type":          "internet", "device_category": "client", "action": "allow",
		"source_ip": office.ip, "source_port": float64(49152 + rng.IntN(16384)), "destination_port": float64(443),
		"device_id": string(s.devices[user.ID].EntraID), "user_id": user.ID, "user_principal_name": user.UPN,
		"transport_protocol": "tcp", "network_protocol": "ipv4", "operation_status": "success", "is_agentic": false,
		"sent_bytes": float64(200 + rng.IntN(1500)), "received_bytes": float64(1024 + rng.IntN(64000)),
		"policy_id": objectID(s.tenantID, "filter-policy", "workspace"), "policy_name": "Workspace sites",
		"policy_rule_id": objectID(s.tenantID, "filter-rule", "workspace"), "policy_rule_name": "*",
		"tls_action": "bypassed", "tls_status": "success",
		"tls_policy_id": objectID(s.tenantID, "tls-policy", "baseline"), "tls_policy_name": "Example TLS Inspection",
		"tls_rule_id": objectID(s.tenantID, "tls-rule", "bypass"), "tls_rule_name": "System Bypass TLS inspection rule",
		"response_code":            float64(0), // The source reports an explicit zero for a connection without HTTP status.
		"destination_web_category": "ComputersAndTechnology,Business",
		"filtering_profile_id":     objectID(s.tenantID, "filter-profile", "baseline"), "filtering_profile_name": "Baseline profile",
	}
	verb, severity := "allowed", otlp.SeverityInfo
	// A small policy-denied tail never reaches the destination.
	if rng.IntN(100) < 2 {
		destination = "restricted." + s.domain
		attrs["action"], verb, severity = "block", "blocked", otlp.SeverityWarn
		attrs["policy_id"], attrs["policy_name"] = objectID(s.tenantID, "filter-policy", "restricted"), "Restricted sites"
		attrs["policy_rule_id"] = objectID(s.tenantID, "filter-rule", "restricted")
		attrs["sent_bytes"], attrs["received_bytes"] = float64(0), float64(0)
		attrs["destination_port"] = float64(0)
	} else {
		attrs["threat_type"] = "NoneFound"
		attrs["destination_ip_address"] = identity.New(s.seed).DocumentationIPv4(uint64(len(s.offices))).String()
	}
	attrs["destination_fqdn"] = destination
	return eventLog("entra.network_access_traffic", "GSA internet "+verb+" "+destination, severity, at, attrs)
}
