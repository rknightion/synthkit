// SPDX-License-Identifier: AGPL-3.0-only

package entrapolicy

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	inventoryCreated   = "2020-02-03T09:00:00Z"
	inventoryModified  = "2020-02-10T09:00:00Z"
	customStrengthName = "Office authentication strength"
	reportOnly         = "enabledForReportingButNotEnforced"
)

func conditionalAccess(s snapshot) {
	var locations, pilotUsers []string
	var ipCount int
	var countries []string
	for _, site := range s.World.Sites {
		if !slices.Contains(countries, site.Country) {
			countries = append(countries, site.Country)
		}
		if len(site.Subnets) == 0 {
			continue
		}
		id := s.id("site-location/"+site.ID, 0)
		locations = append(locations, id)
		var v4, v6 []string
		for _, prefix := range site.Subnets {
			if prefix.Addr().Is4() {
				v4 = append(v4, prefix.String())
			} else {
				v6 = append(v6, prefix.String())
			}
		}
		a := locationAttrs(id, site.Name, "ip")
		a["is_trusted"] = true
		truncated4 := cappedList(a, "ipv4_cidr_ranges", v4, 50)
		truncated6 := cappedList(a, "ipv6_cidr_ranges", v6, 50)
		if truncated4 || truncated6 {
			a["arrays_truncated"] = true
		}
		s.log("entra.named_location", fmt.Sprintf("named location %s: type=ip", site.Name), a)
		ipCount++
	}
	countryCount := 0
	if len(countries) > 0 {
		const name = "Office countries"
		id := s.id("country-location", 0)
		locations = append(locations, id)
		a := locationAttrs(id, name, "country")
		if cappedList(a, "countries", countries, 50) {
			a["arrays_truncated"] = true
		}
		a["country_lookup_method"] = "clientIpAddress"
		a["include_unknown_countries_and_regions"] = false
		s.log("entra.named_location", "named location Office countries: type=country", a)
		countryCount = 1
	}

	// A live baseline, an evaluation scoped to an office pilot, and a retired
	// policy give a small estate representative inventory without scaling the
	// policy count with employee headcount.
	if len(s.World.Sites) > 0 {
		for _, user := range s.World.Users {
			if user.SiteID == s.World.Sites[0].ID {
				pilotUsers = []string{user.ID}
				break
			}
		}
	}
	policies := []attrs{
		{"display_name": "Employee authentication", "state": "enabled", "include_users": "All", "client_app_types": "all", "has_grant_controls": true, "has_session_controls": false, "grant_controls_operator": "OR", "authentication_strength_display_name": customStrengthName},
		{"display_name": "Office access pilot", "state": reportOnly, "client_app_types": "browser", "has_grant_controls": true, "has_session_controls": false, "grant_controls_operator": "OR", "built_in_controls": "mfa", "sign_in_risk_levels": "high"},
		{"display_name": "Retired session policy", "state": "disabled", "include_users": "All", "has_grant_controls": false, "has_session_controls": true},
	}
	cappedList(policies[1], "include_users", pilotUsers, 50)
	if cappedList(policies[1], "include_locations", locations, 50) {
		policies[1]["arrays_truncated"] = true
	}
	counts := make(map[string]int)
	for i, a := range policies {
		a["id"] = s.id("conditional-access", i)
		a["created_date_time"] = inventoryCreated
		a["last_modified_date_time"] = inventoryModified
		state := a["state"].(string)
		counts[state]++
		s.log("entra.conditional_access_policy", fmt.Sprintf("conditional access policy %s: state=%s", a["display_name"], state), a)
	}
	s.gauge("entra.ca.policies.total", "{policy}",
		point(float64(counts["enabled"]), attrs{"state": "enabled"}),
		point(float64(counts["disabled"]), attrs{"state": "disabled"}),
		point(float64(counts[reportOnly]), attrs{"state": "enabled_for_reporting_but_not_enforced"}))
	s.gauge("entra.named_locations.total", "{location}",
		point(float64(ipCount), attrs{"type": "ip", "is_trusted": true}),
		point(0, attrs{"type": "ip", "is_trusted": false}),
		point(float64(countryCount), attrs{"type": "country", "is_trusted": false}),
		point(0, attrs{"type": "country", "is_trusted": true}))
}

func locationAttrs(id, name, typ string) attrs {
	return attrs{"id": id, "display_name": name, "type": typ, "created_date_time": inventoryCreated, "last_modified_date_time": inventoryModified}
}

func authenticationStrength(s snapshot) {
	// Three built-in tiers and one local office policy. The comma inside a
	// combination is part of the upstream value (two factors), not a split.
	resistant := []string{"windowsHelloForBusiness", "fido2", "x509CertificateMultiFactor"}
	passwordless := append(slices.Clone(resistant), "deviceBasedPush")
	multifactor := append(slices.Clone(passwordless), "temporaryAccessPassOneTime", "temporaryAccessPassMultiUse",
		"password,microsoftAuthenticatorPush", "password,softwareOath", "password,hardwareOath",
		"password,x509CertificateSingleFactor", "password,x509CertificateMultiFactor", "password,sms", "password,voice",
		"federatedMultiFactor", "microsoftAuthenticatorPush,federatedSingleFactor", "softwareOath,federatedSingleFactor",
		"hardwareOath,federatedSingleFactor", "sms,federatedSingleFactor", "voice,federatedSingleFactor")
	counts := make(map[string]int)
	for _, row := range []struct {
		kind, name   string
		combinations []string
	}{
		{"builtIn", "Multifactor authentication", multifactor},
		{"builtIn", "Passwordless MFA", passwordless},
		{"builtIn", "Phishing-resistant MFA", resistant},
		{"custom", customStrengthName, []string{"fido2", "windowsHelloForBusiness"}},
	} {
		id := s.id("auth-strength/"+row.name, 0)
		a := attrs{"id": id, "display_name": row.name, "description": "Multifactor strength profile", "policy_type": row.kind, "requirements_satisfied": "mfa", "created_date_time": inventoryCreated, "modified_date_time": inventoryModified,
			"allowed_combination_count": float64(len(row.combinations)), "combination_configuration_count": float64(0)}
		a["allowed_combinations_truncated"] = strconv.FormatBool(cappedList(a, "allowed_combinations", row.combinations, 100))
		s.log("entra.auth_strength_policy", fmt.Sprintf("authentication strength policy %s (%s): requirementsSatisfied=mfa, %d allowed combinations", id, row.kind, len(row.combinations)), a)
		counts[row.kind]++
	}
	var points []otlp.NumberPoint
	for _, kind := range []string{"builtIn", "custom"} {
		points = append(points, point(float64(counts[kind]), attrs{"policy_type": kind, "requirements_satisfied": "mfa"}))
	}
	s.gauge("entra.auth_strength.policies", "{policy}", points...)
}
