// SPDX-License-Identifier: AGPL-3.0-only

package teamsnetwork

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	covered   = "covered"
	uncovered = "uncovered"
	noCSV     = "no_csv"
)

func coverageMetric(at time.Time, subnetCount int) otlp.Metric {
	return otlp.Metric{
		Name: "teams.network_subnet.csv_coverage", Unit: "{subnet}", Kind: otlp.MetricGauge,
		Description: "Teams tenant network subnets by sites CSV coverage: covered (one CSV prefix contains the whole subnet), uncovered (no such prefix) or no_csv (no teams.sites_file configured).",
		Numbers: []otlp.NumberPoint{
			{Time: at, Value: float64(subnetCount), Attrs: map[string]any{"coverage": covered}},
			{Time: at, Attrs: map[string]any{"coverage": uncovered}},
			{Time: at, Attrs: map[string]any{"coverage": noCSV}},
		},
	}
}

func gatewayMetric(at time.Time, trunkCount int) otlp.Metric {
	m := otlp.Metric{
		Name: "teams.pstn_gateway.count", Unit: "{gateway}", Kind: otlp.MetricGauge,
		Description: "Teams Direct Routing gateways by whether they are enabled (enabled=true or false; unknown when the wire carried no boolean). An empty snapshot means no gateway is configured.",
	}
	if trunkCount > 0 {
		m.Numbers = []otlp.NumberPoint{{Time: at, Value: float64(trunkCount), Attrs: map[string]any{"enabled": "true"}}}
	}
	return m
}

func regionAttrs(region, centralSite string) map[string]any {
	a := map[string]any{
		"network_region_identity":     region,
		"network_region_description":  "Office network region " + region,
		"network_region_central_site": centralSite,
		"network_region_authority":    "Tenant",
	}
	seal(a)
	return a
}

func siteAttrs(site, region string, managed bool) map[string]any {
	a := map[string]any{
		"network_site_identity":                      site,
		"network_site_network_region_id":             region,
		"network_site_description":                   "Office network for " + site,
		"network_site_enable_location_based_routing": "false",
		"network_site_authority":                     "Tenant",
	}
	if managed {
		a["network_site_enable_location_based_routing"] = "true"
		a["network_site_location_policy"] = "Office Location"
		a["network_site_emergency_call_routing_policy"] = "Office Emergency Routing"
		a["network_site_emergency_calling_policy"] = "Office Emergency Calling"
		a["network_site_network_roaming_policy"] = "Office Roaming"
		a["network_site_site_address"] = "100 Fictional Example Way"
	}
	seal(a)
	return a
}

func subnetAttrs(prefix netip.Prefix, site, csvSite string) map[string]any {
	ip := prefix.Addr().String()
	a := map[string]any{
		"network_subnet_identity":        ip,
		"network_subnet_subnet_id":       ip,
		"network_subnet_cidr":            prefix.String(),
		"network_subnet_mask_bits":       prefix.Bits(),
		"network_subnet_network_site_id": site,
		"network_subnet_description":     "Office network for " + site,
		"network_subnet_authority":       "Tenant",
	}
	seal(a)
	// The world models a complete sites CSV. CSV reconciliation reflects the
	// operator's mapping, not Teams configuration, and is outside the hash.
	a["network_subnet_csv_coverage"] = covered
	a["network_subnet_csv_site"] = csvSite
	return a
}

type gatewayOptions struct {
	locationBasedRouting bool
	proxyFQDN, relay     string
}

func gatewayAttrs(fqdn, site string, opts gatewayOptions) map[string]any {
	// One configured Direct Routing gateway per world trunk. The measured
	// OnlinePSTNGateway example uses a small ten-session admission limit and
	// TLS signalling on port 5061; neither value is a traffic volume.
	a := map[string]any{
		"pstn_gateway_identity":                                     fqdn,
		"pstn_gateway_fqdn":                                         fqdn,
		"pstn_gateway_description":                                  "Direct Routing for " + site,
		"pstn_gateway_gateway_site_id":                              site,
		"pstn_gateway_sip_signaling_port":                           5061,
		"pstn_gateway_failover_time_seconds":                        10,
		"pstn_gateway_forward_call_history":                         "true",
		"pstn_gateway_forward_pai":                                  "true",
		"pstn_gateway_send_sip_options":                             "true",
		"pstn_gateway_max_concurrent_sessions":                      10,
		"pstn_gateway_enabled":                                      "true",
		"pstn_gateway_media_bypass":                                 "false",
		"pstn_gateway_gateway_site_lbr_enabled":                     "false",
		"pstn_gateway_gateway_lbr_enabled_user_override":            "false",
		"pstn_gateway_failover_response_codes":                      "408,503,504",
		"pstn_gateway_pidf_lo_supported":                            "false",
		"pstn_gateway_bypass_mode":                                  "None",
		"pstn_gateway_ip_address_version":                           "IPv4",
		"pstn_gateway_invite_with_replaces":                         "OptimisticallySupported",
		"pstn_gateway_authority":                                    "Tenant",
		"pstn_gateway_inbound_teams_number_translation_rules_count": 0,
		"pstn_gateway_inbound_pstn_number_translation_rules_count":  0,
		"pstn_gateway_outbound_pstn_number_translation_rules_count": 0,
	}
	if opts.locationBasedRouting {
		a["pstn_gateway_gateway_site_lbr_enabled"] = "true"
	}
	if opts.proxyFQDN != "" {
		a["pstn_gateway_proxy_sbc"] = opts.proxyFQDN
	}
	if opts.relay != "" {
		a["pstn_gateway_media_relay_routing_location_override"] = opts.relay
	}
	// Normalise office dial strings outbound to Teams. The misspelling is the
	// source key. The hash uses the ordered string list; the log uses CSV text.
	const outbound = "pstn_gateway_outbund_teams_number_translation_rules"
	rules := []string{"Normalize Dialled Number"}
	a[outbound] = rules
	a[outbound+"_count"] = len(rules)
	seal(a)
	a[outbound] = strings.Join(rules, ",")
	return a
}

// A tenant has one global SIP setting and one built-in IP phone policy. The
// encodings below are enum strings except for the idle timeout (minutes),
// and the built-in policies are host-authoritative, not tenant overrides.
func sipDevicesAttrs() map[string]any {
	a := map[string]any{
		"sip_devices_identity":     "Global",
		"sip_devices_bulk_sign_in": "Disabled",
		"sip_devices_authority":    "Host",
	}
	seal(a)
	return a
}

func ipPhoneAttrs(commonArea bool) map[string]any {
	a := map[string]any{
		"ip_phone_policy_identity":                            "Global",
		"ip_phone_policy_authority":                           "Host",
		"ip_phone_policy_sign_in_mode":                        "UserSignIn",
		"ip_phone_policy_search_on_common_area_phone_mode":    "Enabled",
		"ip_phone_policy_allow_home_screen":                   "EnabledUserOverride",
		"ip_phone_policy_allow_better_together":               "Enabled",
		"ip_phone_policy_allow_hot_desking":                   "true",
		"ip_phone_policy_hot_desking_idle_timeout_in_minutes": 120,
	}
	if commonArea {
		a["ip_phone_policy_identity"] = "Tag:LobbyPhones"
		a["ip_phone_policy_authority"] = "Tenant"
		a["ip_phone_policy_description"] = "Shared lobby phones"
		a["ip_phone_policy_sign_in_mode"] = "CommonAreaPhoneSignIn"
		a["ip_phone_policy_allow_hot_desking"] = "false"
	}
	seal(a)
	return a
}

// seal implements graph2otel's adminmap.Hash v1 for the scalar and string-list
// types used by these twins, before the transport adds tenant and ingest stamps.
func seal(a map[string]any) {
	h := sha256.New()
	for _, key := range slices.Sorted(maps.Keys(a)) {
		// The synthetic fields have only JSON-encodable types.
		value, _ := json.Marshal(a[key])
		h.Write([]byte(key))
		h.Write([]byte{0})
		h.Write(value)
		h.Write([]byte{'\n'})
	}
	a["config_sha256"] = hex.EncodeToString(h.Sum(nil))
	a["config_hash_version"] = 1
}
