// SPDX-License-Identifier: AGPL-3.0-only

package entradirectory

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func (s snapshot) licensing() {
	// A synthetic Entra P1 subscription covers the enabled member cohort.
	// Procurement holds a small spare pool for hires, even before the first seat is used.
	const sku = "AAD_PREMIUM"
	seats := s.members + max(1, s.members/20)
	s.gauge("entra.license.consumed", "{unit}", "Consumed license units per Entra subscribed SKU.", point(s.members, attrs{"sku": sku}))
	s.gauge("entra.license.enabled", "{unit}", "Enabled (prepaid) license units per Entra subscribed SKU.", point(seats, attrs{"sku": sku}))
	s.gauge("entra.license.capability_status", "{sku}", "Current Graph capabilityStatus per Entra subscribed SKU (value is always 1; status is the label).",
		point(1, attrs{"sku": sku, "status": "enabled"}))
	var units []otlp.NumberPoint
	for _, state := range []string{"enabled", "suspended", "warning", "locked_out"} {
		n := 0
		if state == "enabled" {
			n = seats
		}
		units = append(units, point(n, attrs{"sku": sku, "state": state}))
	}
	s.gauge("entra.license.units", "{unit}", "Prepaid license units per Entra subscribed SKU, by unit state (enabled/suspended/warning/locked_out).", units...)
	// Group assignment conflicts are exceptional and do not imply that the
	// members lack their P1 seat (another assignment may already cover it).
	errors := s.members / 1000
	for i := range errors {
		name := fmt.Sprintf("Team Group %d", i+1)
		s.log("entra.license_group_error", fmt.Sprintf("group %s has members with license assignment errors", name), true,
			attrs{"id": s.id("m365", i), "display_name": name})
	}
	s.one("entra.license.groups_with_errors.total", "{group}", "Total Entra groups with at least one member whose license assignment failed.", errors)
}

var registrationStatuses = [...]string{"mfa_registered", "mfa_capable", "sspr_registered", "sspr_enabled", "sspr_capable", "passwordless_capable"}

func (s snapshot) mfa() {
	var seen [len(userTypes)]bool
	var statuses [len(userTypes)][len(registrationStatuses)]int
	var capable [2]int
	methods := map[string]int{}
	for i, u := range s.world.Users {
		typ, enabled, _ := s.userState(i)
		if !enabled { // The userRegistrationDetails report excludes disabled accounts.
			continue
		}
		seen[typ] = true
		admin := typ == 0 && i%199 == 0
		// An established estate has broad MFA adoption but some gaps; a
		// minority have enrolled stronger passwordless methods or a fallback.
		registered := i%13 != 12
		mfaCapable := registered && i%23 != 22
		ssprEnabled := typ == 0
		ssprRegistered := ssprEnabled && registered && i%7 != 6
		ssprCapable := ssprRegistered && i%11 != 10
		passwordless := mfaCapable && i%4 == 0
		flags := [...]bool{registered, mfaCapable, ssprRegistered, ssprEnabled, ssprCapable, passwordless}
		labels := attrs{"id": u.ID, "user_principal_name": u.UPN, "user_display_name": u.DisplayName,
			"user_type": userTypes[typ], "is_admin": strconv.FormatBool(admin),
			"system_preferred_auth_enabled": strconv.FormatBool(registered)}
		for j, status := range registrationStatuses {
			statuses[typ][j] += index(flags[j])
			labels[status] = strconv.FormatBool(flags[j])
		}
		if mfaCapable {
			capable[index(admin)]++
		}
		if registered {
			registeredMethods := []string{"microsoftAuthenticatorPush"}
			if i%5 == 0 {
				registeredMethods = append(registeredMethods, "mobilePhone")
			}
			if passwordless {
				registeredMethods = append(registeredMethods, "microsoftAuthenticatorPasswordless")
			}
			for _, method := range registeredMethods {
				methods[method]++
			}
			labels["last_updated"] = stamp(s.first.AddDate(0, 0, -1-i%180))
			labels["methods_registered"] = strings.Join(registeredMethods, ",")
			labels["system_preferred_auth_methods"] = "PhoneAppNotification"
			labels["user_preferred_secondary_method"] = "push"
		}
		s.log("entra.user_registration", fmt.Sprintf("user registration status: %s mfa_capable=%t mfa_registered=%t", u.UPN, mfaCapable, registered), admin && !mfaCapable, labels)
	}
	var statusPoints []otlp.NumberPoint
	for typ, label := range userTypes {
		if !seen[typ] {
			continue
		}
		for i, status := range registrationStatuses {
			statusPoints = append(statusPoints, point(statuses[typ][i], attrs{"status": status, "user_type": label}))
		}
	}
	s.gauge("entra.mfa.registration.users.total", "{user}", "Entra users by MFA/SSPR/passwordless registration and capability status.", statusPoints...)
	s.gauge("entra.mfa.registration.methods.total", "{user}", "Entra users registered for each authentication method (a user may count toward several methods).", labelled("method", methods)...)
	s.gauge("entra.mfa.registration.admin_mfa_capable.total", "{user}", "Entra users capable of MFA, split by admin role membership.",
		point(capable[0], attrs{"is_admin": false}), point(capable[1], attrs{"is_admin": true}))
}

func (s snapshot) syncErrors() {
	if !s.hybrid {
		return
	}
	s.tick.GraphLookups(1)
	var n int
	for i, u := range s.world.Users {
		_, _, synced := s.userState(i)
		// A rare stale proxy address on a synced account can block provisioning.
		if !synced || i%997 != 996 {
			continue
		}
		n++
		s.log("entra.directory_sync_error", fmt.Sprintf("directory sync error: user %s — PropertyConflict conflict on ProxyAddress", u.UPN), true,
			attrs{"id": u.ID, "object_type": "user", "user_principal_name": u.UPN, "category": "PropertyConflict", "property_causing_error": "ProxyAddress",
				"occurred_date_time": stamp(s.first.Add(-2 * time.Hour)), "conflicting_value": "smtp:retired-" + u.UPN})
	}
	category, property := "PropertyConflict", "ProxyAddress"
	if n == 0 {
		category, property = "none", "none" // A successful empty sweep differs from a skipped cloud-only one.
	}
	s.gauge("entra.directory.sync.errors.total", "{object}", "Directory-sync provisioning errors, counted by object type, error category, and the conflicting property. An explicit zero means the sweep ran and found none.",
		point(n, attrs{"object_type": "user", "category": category, "property_causing_error": property}))
}

func (s snapshot) deletedItems() {
	// The recoverable bin contains a previous month of ordinary leavers,
	// retired equipment and occasionally removed test groups or applications.
	// These are historical objects, not IDs belonging to today's live census.
	kinds := []struct {
		name  string
		count int
	}{
		{"user", len(s.world.Users) / 100}, {"group", s.members / 250}, {"device", s.members / 120},
		{"application", s.members / 1000}, {"servicePrincipal", s.members / 1000},
	}
	var points []otlp.NumberPoint
	for _, k := range kinds {
		var counts [2]int
		for i := range k.count {
			deleted := s.first.AddDate(0, 0, -1-(i+25)%29)
			age := s.now.Sub(deleted)
			if age >= 30*24*time.Hour {
				continue
			}
			near := age >= 25*24*time.Hour
			counts[index(near)]++
			name := fmt.Sprintf("Retired %s %d", k.name, i+1)
			labels := attrs{"object_type": k.name, "near_purge": near, "id": s.id("deleted-"+k.name, i), "display_name": name, "deleted_date_time": stamp(deleted)}
			switch k.name {
			case "user":
				labels["user_principal_name"] = fmt.Sprintf("retired-user-%d@%s", i+1, s.world.Domain)
			case "device":
				labels["device_id"] = s.id("deleted-device-registration", i)
			case "application", "servicePrincipal":
				labels["app_id"] = s.id("deleted-app-id", i)
			}
			s.log("entra.deleted_item", fmt.Sprintf("recoverable deleted %s %s (deleted %s)", k.name, name, stamp(deleted)), false, labels)
		}
		for near, n := range counts {
			if n > 0 {
				points = append(points, point(n, attrs{"object_type": k.name, "near_purge": strconv.FormatBool(near == 1)}))
			}
		}
	}
	s.gauge("entra.deleted_items.count", "{object}", "Current count of recoverable soft-deleted directory objects, by type and near-purge state (#191).", points...)
}

func stamp(t time.Time) string { return t.Format(time.RFC3339) }
