// SPDX-License-Identifier: AGPL-3.0-only

package teamsphone

import (
	"reflect"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestNumberSnapshot(t *testing.T) {
	now := time.Unix(3600, 0)
	const id = "0123456789abcdef0123456789abcdef"
	got := projectNumbers(now, id, []numberRow{
		{id: "line-a", telephone: "+12025550140", status: "unassigned", activation: "activated", numberType: "callingPlan", capabilities: []string{"userAssignment", "conferenceAssignment", "userAssignment"}},
		{id: "line-b", telephone: "+12025550141", status: "unassigned", activation: "activated", numberType: "example-type", capabilities: []string{"example-a", "example-b"}},
		{id: "line-c", telephone: "+12025550142", status: "userAssigned", activation: "activated", numberType: "directRouting", category: "primary", target: "user-a"},
	})
	wantLogs := []twin{
		{"m365.teams.phone_number", "Teams Phone number assignment", map[string]any{"id": "line-a", "snapshot_id": id, "telephone_number": "+12025550140", "assignment_status": "unassigned", "activation_state": "activated", "number_type": "callingPlan", "capabilities": "userAssignment,conferenceAssignment,userAssignment"}},
		{"m365.teams.phone_number", "Teams Phone number assignment", map[string]any{"id": "line-b", "snapshot_id": id, "telephone_number": "+12025550141", "assignment_status": "unassigned", "activation_state": "activated", "number_type": "example-type", "capabilities": "example-a,example-b"}},
		{"m365.teams.phone_number", "Teams Phone number assignment", map[string]any{"id": "line-c", "snapshot_id": id, "telephone_number": "+12025550142", "assignment_status": "userAssigned", "activation_state": "activated", "number_type": "directRouting", "assignment_category": "primary", "assignment_target_id": "user-a"}},
		{"m365.teams.phone_inventory_snapshot", "Teams Phone inventory poll complete", map[string]any{"collector": "teams.phone_numbers", "snapshot_id": id, "entity_count": "3"}},
	}
	if !reflect.DeepEqual(got.logs, wantLogs) {
		t.Fatalf("number logs: got %#v, want %#v", got.logs, wantLogs)
	}
	if len(got.metrics) != 2 {
		t.Fatalf("number metrics: got %v, want total and unassigned gauges", got.metrics)
	}
	attrs := func(numberType, status, capability string) map[string]any {
		return map[string]any{"number_type": numberType, "assignment_status": status, "activation_state": "activated", "capability": capability}
	}
	assertGauge(t, got.metrics[0], "m365.teams.phone_numbers.total", "{number_capability}", []otlp.NumberPoint{
		{Time: now, Value: 1, Attrs: attrs("callingPlan", "unassigned", "conferenceAssignment")},
		{Time: now, Value: 1, Attrs: attrs("callingPlan", "unassigned", "userAssignment")},
		{Time: now, Value: 1, Attrs: attrs("directRouting", "userAssigned", "none")},
		{Time: now, Value: 1, Attrs: attrs("unknown", "unassigned", "unknown")},
	})
	assertGauge(t, got.metrics[1], "m365.teams.phone_numbers.unassigned", "{number}", []otlp.NumberPoint{{Time: now, Value: 2}})
}

func TestUserConfigurationSnapshot(t *testing.T) {
	now := time.Unix(3600, 0)
	const id = "fedcba9876543210fedcba9876543210"
	got := projectUsers(now, id, []userRow{
		{id: "subscriber", upn: "subscriber@example.com", accountType: "user", voice: new(false)},
		{id: "queue-account", upn: "queue@example.com", accountType: "resourceAccount", voice: new(true),
			policies: []effectivePolicy{
				{PolicyType: "TeamsCallingPolicy"},
				{PolicyType: "TeamsCallingPolicy", PolicyAssignment: &policyAssignment{}},
				{PolicyType: "OnlineVoiceRoutingPolicy", PolicyAssignment: &policyAssignment{AssignmentType: "direct", DisplayName: "Example Routing"}},
				{PolicyType: "examplePolicy", PolicyAssignment: &policyAssignment{AssignmentType: "direct"}},
			},
			telephoneNumbers: []telephoneAssignment{{Category: "primary", Telephone: "+12025550146"}}},
		{id: "guest", accountType: "guest"},
	})
	want := []twin{
		{"m365.teams.user_configuration", "Teams Phone user configuration", map[string]any{"id": "subscriber", "user_principal_name": "subscriber@example.com", "account_type": "user", "enterprise_voice_enabled": "false", "snapshot_id": id}},
		{"m365.teams.user_configuration", "Teams Phone user configuration", map[string]any{
			"id": "queue-account", "user_principal_name": "queue@example.com", "account_type": "resourceAccount", "enterprise_voice_enabled": "true", "snapshot_id": id,
			"telephone_numbers":            `[{"assignmentCategory":"primary","telephoneNumber":"+12025550146"}]`,
			"effective_policy_assignments": `[{"policyType":"TeamsCallingPolicy"},{"policyType":"TeamsCallingPolicy","policyAssignment":{}},{"policyType":"OnlineVoiceRoutingPolicy","policyAssignment":{"assignmentType":"direct","displayName":"Example Routing"}},{"policyType":"examplePolicy","policyAssignment":{"assignmentType":"direct"}}]`,
		}},
		{"m365.teams.user_configuration", "Teams Phone user configuration", map[string]any{"id": "guest", "account_type": "guest", "snapshot_id": id}},
		{"m365.teams.phone_inventory_snapshot", "Teams Phone inventory poll complete", map[string]any{"collector": "teams.user_configuration", "snapshot_id": id, "entity_count": "3"}},
	}
	if !reflect.DeepEqual(got.logs, want) {
		t.Fatalf("user configuration logs: got %#v, want %#v", got.logs, want)
	}
	if len(got.metrics) != 2 {
		t.Fatalf("user metrics: got %v, want users and policies gauges", got.metrics)
	}
	assertGauge(t, got.metrics[0], "m365.teams.user_configuration.users", "{user}", []otlp.NumberPoint{
		{Time: now, Value: 1, Attrs: map[string]any{"account_type": "guest", "enterprise_voice_enabled": "unknown"}},
		{Time: now, Value: 1, Attrs: map[string]any{"account_type": "resourceAccount", "enterprise_voice_enabled": "true"}},
		{Time: now, Value: 1, Attrs: map[string]any{"account_type": "user", "enterprise_voice_enabled": "false"}},
	})
	assertGauge(t, got.metrics[1], "m365.teams.user_configuration.effective_policy_assignments", "{policy}", []otlp.NumberPoint{
		{Time: now, Value: 1, Attrs: map[string]any{"policy_type": "OnlineVoiceRoutingPolicy"}},
		{Time: now, Value: 0, Attrs: map[string]any{"policy_type": "TeamsCallingPolicy"}},
		{Time: now, Value: 1, Attrs: map[string]any{"policy_type": "unknown"}},
	})
}

func TestSIPDeviceSnapshot(t *testing.T) {
	got := projectDevices([]deviceRow{
		{id: "desk-a", manufacturer: "Example Devices", model: "Desk Phone", modified: "2025-01-10T09:00:00Z",
			health: "healthy", connection: "connected", connectionModified: "2025-02-10T09:00:00Z"},
		{id: "desk-b", softwareUpdateReported: true},
	})
	want := []twin{
		{"m365.teams.sip_device", "Teams SIP device snapshot", map[string]any{
			"device_id": "desk-a", "device_type": "sip", "manufacturer": "Example Devices", "model": "Desk Phone",
			"last_modified_date_time": "2025-01-10T09:00:00Z", "health_status": "healthy", "connection_status": "connected",
			"connection_last_modified_date_time": "2025-02-10T09:00:00Z", "software_update_readout": "not_reported",
		}},
		{"m365.teams.sip_device", "Teams SIP device snapshot", map[string]any{
			"device_id": "desk-b", "device_type": "sip", "software_update_readout": "reported",
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("SIP observations: got %#v, want %#v", got, want)
	}
}

func assertGauge(t *testing.T, got otlp.Metric, name, unit string, points []otlp.NumberPoint) {
	t.Helper()
	if got.Name != name || got.Unit != unit || got.Kind != otlp.MetricGauge || got.Monotonic || !reflect.DeepEqual(got.Numbers, points) {
		t.Fatalf("gauge %s: got %#v, want unit %q and points %#v", name, got, unit, points)
	}
}
