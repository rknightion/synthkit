// SPDX-License-Identifier: AGPL-3.0-only

package teamsnetwork

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestSnapshotGaugesDistinguishZeroCoverageFromAbsentGateway(t *testing.T) {
	at := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	coverage := coverageMetric(at, 2)
	gateways := gatewayMetric(at, 1)
	for _, tt := range []struct {
		m               otlp.Metric
		name, unit, key string
		values          map[string]float64
	}{
		{coverage, "teams.network_subnet.csv_coverage", "{subnet}", "coverage", map[string]float64{"covered": 2, "uncovered": 0, "no_csv": 0}},
		{gateways, "teams.pstn_gateway.count", "{gateway}", "enabled", map[string]float64{"true": 1}},
	} {
		if tt.m.Name != tt.name || tt.m.Unit != tt.unit || tt.m.Kind != otlp.MetricGauge {
			t.Errorf("bad instrument: %#v", tt.m)
		}
		points := make(map[string]float64)
		for _, p := range tt.m.Numbers {
			if !p.Time.Equal(at) || !p.Start.IsZero() || len(p.Attrs) != 1 {
				t.Fatalf("unexpected point: %#v", p)
			}
			points[p.Attrs[tt.key].(string)] = p.Value
		}
		if !reflect.DeepEqual(points, tt.values) || len(tt.m.Numbers) != len(points) {
			t.Errorf("%s points = %#v, want %#v", tt.name, tt.m.Numbers, tt.values)
		}
	}
	if m := gatewayMetric(at, 0); len(m.Numbers) != 0 {
		t.Errorf("no gateways should yield no series, got %#v", m.Numbers)
	}
}

func TestSubnetTwinUsesAddressIdentityAndExcludesCoverageFromHash(t *testing.T) {
	p := netip.MustParsePrefix("10.23.4.0/24")
	covered := subnetAttrs(p, "Office A", "Office A")
	renamedCSV := subnetAttrs(p, "Office A", "North Office")
	want := map[string]any{
		"network_subnet_identity":        "10.23.4.0",
		"network_subnet_subnet_id":       "10.23.4.0",
		"network_subnet_cidr":            "10.23.4.0/24",
		"network_subnet_mask_bits":       24,
		"network_subnet_network_site_id": "Office A",
		"network_subnet_description":     "Office network for Office A",
		"network_subnet_authority":       "Tenant",
		"network_subnet_csv_coverage":    "covered",
		"network_subnet_csv_site":        "Office A",
		"config_hash_version":            1,
		"config_sha256":                  "3a75b92429d86a54082e271cac2f26eceb1b5439e9426be8791d53419f5ec5f2",
	}
	if !reflect.DeepEqual(covered, want) {
		t.Fatalf("covered subnet: got %#v, want %#v", covered, want)
	}
	if renamedCSV["config_sha256"] != covered["config_sha256"] || renamedCSV["network_subnet_csv_site"] != "North Office" {
		t.Fatalf("CSV name changed the Teams configuration hash or was lost: %#v", renamedCSV)
	}
}

func TestPolicyTwinRetainsNativeValueSpellingsAndTypes(t *testing.T) {
	want := map[string]any{
		"sip_devices_identity":                                "Global",
		"sip_devices_authority":                               "Host",
		"sip_devices_bulk_sign_in":                            "Disabled",
		"ip_phone_policy_identity":                            "Global",
		"ip_phone_policy_authority":                           "Host",
		"ip_phone_policy_sign_in_mode":                        "UserSignIn",
		"ip_phone_policy_search_on_common_area_phone_mode":    "Enabled",
		"ip_phone_policy_allow_home_screen":                   "EnabledUserOverride",
		"ip_phone_policy_allow_better_together":               "Enabled",
		"ip_phone_policy_allow_hot_desking":                   "true",
		"ip_phone_policy_hot_desking_idle_timeout_in_minutes": 120,
	}
	for _, attrs := range []map[string]any{sipDevicesAttrs(), ipPhoneAttrs(false)} {
		for k, got := range attrs {
			if k == "config_sha256" || k == "config_hash_version" {
				continue
			}
			if want[k] != got {
				t.Errorf("unexpected policy attr %s = %#v, want %#v", k, got, want[k])
			}
			delete(want, k)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing policy fields: %#v", want)
	}
}

func TestGatewayUsesTrunkFQDNAndPinnedTranslationRuleSpelling(t *testing.T) {
	const fqdn = "gateway.example.net"
	a := gatewayAttrs(fqdn, "Office B", gatewayOptions{})
	want := map[string]any{
		"pstn_gateway_identity":                                     fqdn,
		"pstn_gateway_fqdn":                                         fqdn,
		"pstn_gateway_enabled":                                      "true",
		"pstn_gateway_gateway_site_id":                              "Office B",
		"pstn_gateway_sip_signaling_port":                           5061,
		"pstn_gateway_outbund_teams_number_translation_rules":       "Normalize Dialled Number",
		"pstn_gateway_outbund_teams_number_translation_rules_count": 1,
		"pstn_gateway_inbound_teams_number_translation_rules_count": 0,
	}
	for k, v := range want {
		if a[k] != v {
			t.Errorf("%s = %#v, want %#v", k, a[k], v)
		}
	}
	for k := range a {
		if strings.Contains(k, "outbound_teams") || k == "pstn_gateway_inbound_teams_number_translation_rules" || k == "pstn_gateway_proxy_sbc" || k == "pstn_gateway_media_relay_routing_location_override" {
			t.Errorf("unexpected gateway attribute %s", k)
		}
	}
}
