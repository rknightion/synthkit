// SPDX-License-Identifier: AGPL-3.0-only

package intuneplatform

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	managedElevation   = "ManagedElevation"
	unmanagedElevation = "UnmanagedElevation"
	fictionalPublisher = "Fictional Tools"
	fictionalFile      = "sample-maintenance.exe"
	// Fixed synthetic file fingerprints join reports for the same binary.
	maintenanceHash = "ABCDABCDABCDABCDABCDABCDABCDABCDABCDABCDABCDABCDABCDABCDABCDABCD"
	blockedHash     = "DCBADCBADCBADCBADCBADCBADCBADCBADCBADCBADCBADCBADCBADCBADCBADCBA"
)

func workday(t time.Time) bool { return t.Weekday() != time.Saturday && t.Weekday() != time.Sunday }

// Each supervised estate has occasional staff maintenance during working hours.
// Scale from roughly two elevations per weekday to eight, not per user or tick.
// All EPM reports are views of this same dated, passive source population.
func (p poll) elevations(from, to time.Time, visit func(time.Time, int, int)) {
	users := len(p.World.Users)
	if users == 0 {
		return
	}
	daily := min(8, 2+users/500)
	for date := from.UTC().Truncate(day); !date.After(to); date = date.Add(day) {
		if !workday(date) {
			continue
		}
		for i := range daily {
			ts := date.Add(9*time.Hour + 17*time.Minute + time.Duration(i)*45*time.Minute)
			if ts.After(from) && !ts.After(to) {
				index := int((p.World.Seed%uint64(users) + uint64(date.Unix()/86400)*3 + uint64(i)) % uint64(users))
				kind := 0
				if (int(date.Unix()/86400)+i)%5 == 0 {
					kind = 1
				}
				visit(ts, index, kind)
			}
		}
	}
}

func elevationType(kind int) string {
	if kind == 0 {
		return managedElevation
	}
	return unmanagedElevation
}

func (p poll) month(visit func(time.Time, int, int)) {
	p.elevations(p.slot.Add(-30*day), p.slot, visit)
}

func (m *platform) epmEvents(p poll) {
	from, to := p.window(0, 30*day)
	previous := m.elevationTotals
	p.elevations(from, to, func(ts time.Time, i, kind int) {
		if m.elevationStart.IsZero() {
			m.elevationStart = from
		}
		m.elevationTotals[kind]++
		endpoint := p.unmanagedEndpoint(i)
		if kind == 0 {
			endpoint = m.managedEndpoint(p, i)
		}
		p.log("epm_elevation_events", "Intune EPM privilege elevation event", kind == 1, map[string]any{
			"elevation_id": ledger.NewEventGUID(), "device_id": endpoint.id, "device_name": endpoint.name, "elevation_type": elevationType(kind), "upn": p.World.Users[i].UPN,
			"file_hash": maintenanceHash, "parent_process_name": "powershell.exe",
			"file_path": `C:\Fictional Tools\` + fictionalFile, "user_type": "Unknown", "product_name": "Fictional Maintenance", "company_name": fictionalPublisher, "file_version": "1.0.0", "internal_name": fictionalFile, "file_description": "Fictional maintenance utility", "result": "0", "process_type": "Parent", "is_system_initiated": "False",
		}, ts)
	})
	var points []otlp.NumberPoint
	var observed []bool
	for i, n := range m.elevationTotals {
		if n == 0 {
			continue
		}
		observed = append(observed, n > previous[i])
		points = append(points, otlp.NumberPoint{Value: n, Attrs: map[string]any{"elevation_type": elevationType(i), "result": "0"}, Time: p.Now, Start: m.elevationStart})
	}
	if len(points) > 0 {
		p.EmitCumulative(otlp.Metric{Name: "intune.epm_elevation_events.count", Description: metricDescriptions["epm_elevation_events.count"], Unit: "{event}", Kind: otlp.MetricSum, Monotonic: true, Temporality: otlp.TemporalityCumulative, Numbers: points}, observed)
	}
}

func (*platform) epmDenied(p poll) {
	// One denied attempt per working week for a small maintenance team.
	// Multiple attempts by the same user/device coalesce into one report row.
	rows := map[int]int{}
	for date := p.slot.UTC().Truncate(day).Add(-30 * day); !date.After(p.slot); date = date.Add(day) {
		attempt := date.Add(11*time.Hour + 13*time.Minute)
		if date.Weekday() == time.Tuesday && attempt.After(p.slot.Add(-30*day)) && !attempt.After(p.slot) && len(p.World.Users) > 0 {
			i := int((uint64(date.Unix()/86400) + p.World.Seed) % uint64(len(p.World.Users)))
			rows[i]++
		}
	}
	for _, i := range slices.Sorted(maps.Keys(rows)) {
		endpoint := p.unmanagedEndpoint(i)
		p.log("epm_denied", "Intune EPM denied elevation", true, map[string]any{
			"device_id": endpoint.id, "device_name": endpoint.name, "user_name": p.World.Users[i].UPN, "hash": blockedHash, "file_name": "sample-blocked.exe", "file_description": "Fictional blocked utility", "publisher": fictionalPublisher, "elevation_type": unmanagedElevation, "month_elevation_count": strconv.Itoa(rows[i]),
		}, time.Time{})
	}
	if len(rows) > 0 {
		p.gauge("epm_denied.denials", "{denial}", point(float64(len(rows)), map[string]any{"elevation_type": unmanagedElevation}))
	}
}

func (*platform) epmApps(p poll) {
	p.epmSummary("epm_elevations", "Intune EPM application elevation", map[string]any{
		"file_hash": maintenanceHash, "file_name": fictionalFile, "internal_name": fictionalFile, "file_version": "1.0.0", "is_background_process": "False",
	})
}

func (*platform) epmPublishers(p poll) {
	p.epmSummary("epm_elevations_by_publisher", "Intune EPM elevations by publisher", nil)
}

func (p poll) epmSummary(name, body string, extra map[string]any) {
	var totals [2]int
	p.month(func(_ time.Time, _, kind int) { totals[kind]++ })
	var points []otlp.NumberPoint
	for kind, n := range totals {
		if n == 0 {
			continue
		}
		label := elevationType(kind)
		if name == "epm_elevations_by_publisher" {
			p.ReportRow([]string{"CompanyName", "ElevationType", "ElevationCount"}, fictionalPublisher, label, strconv.Itoa(n))
		} else {
			p.ReportRow([]string{"CompanyName", "ElevationType", "FileVersion", "Hash", "InternalName", "ElevationCount", "FileName", "IsBackgroundProcess"},
				fictionalPublisher, label, "1.0.0", maintenanceHash, fictionalFile, strconv.Itoa(n), fictionalFile, "False")
		}
		attrs := map[string]any{"company_name": fictionalPublisher, "elevation_count": strconv.Itoa(n), "elevation_type": label}
		maps.Copy(attrs, extra)
		p.log(name, body, kind == 1, attrs, time.Time{})
		points = append(points, point(float64(n), map[string]any{"elevation_type": label}))
	}
	p.gauge(name+".count", "{elevation}", points...)
}

func (*platform) epmUsers(p poll) {
	rows := map[int][2]int{}
	p.month(func(_ time.Time, i, kind int) { row := rows[i]; row[kind]++; rows[i] = row })
	var managed, unmanaged int
	for _, i := range slices.Sorted(maps.Keys(rows)) {
		row := rows[i]
		managed += row[0]
		unmanaged += row[1]
		p.ReportRow([]string{"ManagedCount", "UnmanagedCount", "TotalCount", "Upn"},
			strconv.Itoa(row[0]), strconv.Itoa(row[1]), strconv.Itoa(row[0]+row[1]), p.World.Users[i].UPN)
		p.log("epm_elevations_by_user", "Intune EPM elevations by user", row[1] > 0, map[string]any{
			"upn": p.World.Users[i].UPN, "managed_count": strconv.Itoa(row[0]), "unmanaged_count": strconv.Itoa(row[1]), "total_count": strconv.Itoa(row[0] + row[1]),
		}, time.Time{})
	}
	p.gauge("epm_elevations_by_user.count", "{elevation}",
		point(float64(managed), map[string]any{"elevation_governance": "managed"}),
		point(float64(unmanaged), map[string]any{"elevation_governance": "unmanaged"}),
	)
}

func (*platform) rbac(p poll) {
	// One built-in read-only role and one assignment for the tenant operator.
	const definitionType = "deviceAndAppManagementRoleDefinition"
	const roleName = "Read Only Operator"
	const scope = "allDevicesAndLicensedUsers"
	roleID := p.localID("role", 0)
	assignments := min(1, len(p.World.Users))
	if assignments > 0 {
		p.gauge("rbac.role_assignments", "{assignment}", point(1, map[string]any{"is_built_in": "true", "scope_type": scope}))
		p.log("role_assignment", fmt.Sprintf("intune role assignment Fleet Read Operators: role=%s scope_type=%s members=1", roleName, scope), false, map[string]any{
			"description": "Read fleet inventory", "role_scope_tag_ids": "0",
			"scope_members": p.localID("fleet-group", 0), "resource_scopes": p.localID("fleet-group", 0),
			"role_assignment_id": p.localID("role-assignment", 0), "display_name": "Fleet Read Operators", "scope_type": scope, "is_built_in": "true", "role_id": roleID, "role_name": roleName, "members": p.World.Users[0].ID, "members_count": 1,
		}, time.Time{})
	}
	p.gauge("rbac.role_definitions", "{role}", point(1, map[string]any{"is_built_in": "true", "is_built_in_role_definition": "true", "role_definition_type": definitionType}))
	p.log("role_definition", fmt.Sprintf("intune role definition %s: is_built_in=true assignment_count=%d actions=1", roleName, assignments), false, map[string]any{
		"actions": "Microsoft.Intune_ManagedDevices_Read", "not_allowed_actions": "Microsoft.Intune_ManagedDevices_Delete",
		"description": "Read managed devices", "role_scope_tag_ids": "0",
		"role_id": roleID, "role_name": roleName, "display_name": roleName, "is_built_in": "true", "is_built_in_role_definition": "true", "role_definition_type": definitionType, "assignment_count": assignments,
	}, time.Time{})
}

func (*platform) audit(p poll) {
	// One policy audit entry per weekday for a small estate, up to four for
	// larger estates with several admins. A 15 minute source lag matches Graph.
	if len(p.World.Users) == 0 {
		return
	}
	lookback := day
	if p.previous.IsZero() {
		lookback = time.Hour
	}
	from, end := p.window(15*time.Minute, lookback)
	for date := from.UTC().Truncate(day); !date.After(end); date = date.Add(day) {
		if !workday(date) {
			continue
		}
		for i := range min(4, 1+len(p.World.Users)/1000) {
			ts := date.Add(9*time.Hour + 7*time.Minute + time.Duration(2*i)*time.Hour)
			if !ts.After(from) || ts.After(end) {
				continue
			}
			actor := p.World.Users[i%len(p.World.Users)]
			const activity = "Create DeviceManagementConfigurationPolicyAssignment"
			const category = "DeviceConfiguration"
			const display = "Create device configuration assignment 2.0 (beta)"
			result := "Success"
			if (date.Unix()/86400+int64(i))%19 == 0 {
				result = "failure"
			}
			p.log("audit_event", fmt.Sprintf("%s: %s (%s)", category, display, result), result == "failure", map[string]any{
				"activity": "Create", "actor_application_id": p.localID("admin-app", 0), "actor_application_display_name": "Fictional Admin Portal",
				"id": ledger.NewEventGUID(), "correlation_id": ledger.NewEventGUID(), "category": category, "component_name": category, "activity_type": activity, "activity_operation_type": "Create", "display_name": display, "activity_result": result, "actor_type": "ItPro", "actor_user_id": actor.ID, "actor_user_principal_name": actor.UPN, "resource_types": "DeviceManagementConfigurationPolicyAssignment", "resource_display_names": "Fictional Endpoint Policy Assignment", "modified_property_names": "Target.Type",
			}, ts)
		}
	}
}

func (*platform) cloudPCAudit(p poll) {
	// One Cloud PC settings audit entry per working week. Blob collection can
	// observe it later than the event time without changing that source time.
	if len(p.World.Users) == 0 {
		return
	}
	from, end := p.window(15*time.Minute, day)
	for date := from.UTC().Truncate(day); !date.After(end); date = date.Add(day) {
		ts := date.Add(10*time.Hour + 7*time.Minute)
		if ts.Weekday() != time.Monday || !ts.After(from) || ts.After(end) {
			continue
		}
		actor := p.World.Users[0]
		p.log("cloud_pc_audit", "Create CloudPcUserSetting (Success)", false, map[string]any{
			"actor_application_id": p.localID("admin-app", 0), "modified_property_names": "DisplayName,ResetEnabled",
			"id": ledger.NewEventGUID(), "correlation_id": ledger.NewEventGUID(), "activity": "Create CloudPcUserSetting", "activity_operation_type": "Create", "activity_result": "Success", "category": "CloudPC", "component_name": "UserSettingControllerV1", "actor_user_id": actor.ID, "actor_user_principal_name": actor.UPN, "resource_types": "CloudPcUserSetting", "resource_display_names": "Fictional Cloud PC Settings", "resource_ids": p.localID("cloud-pc-setting", 0),
		}, ts)
	}
}
