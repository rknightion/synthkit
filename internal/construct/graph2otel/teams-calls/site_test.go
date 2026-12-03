// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"net/netip"
	"testing"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
)

type Site = callfacts.Site
type Network = callfacts.Network

func TestSiteMatchGraphPriority(t *testing.T) {
	sites := []Site{
		{Name: "Campus", Subnets: []netip.Prefix{netip.MustParsePrefix("10.10.0.0/16")}},
		{Name: "Building", Subnets: []netip.Prefix{netip.MustParsePrefix("10.10.2.0/24")}},
		{Name: "Egress", Subnets: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("100.64.0.0/10")}},
	}
	for _, tc := range []struct {
		name         string
		n            Network
		site, source string
	}{
		{"longest whole prefix", Network{Subnet: "10.10.2.17/24", IP: "10.10.3.5"}, "Building", "subnet"},
		{"whole subnet not single host", Network{Subnet: "10.10.2.17/23", IP: "10.10.2.17"}, "Campus", "subnet"},
		{"source priority", Network{Subnet: "10.10.1.0/24", IP: "10.10.2.17", ReflexiveIP: "192.0.2.1"}, "Campus", "subnet"},
		{"host fallback", Network{Subnet: "invalid", IP: "::ffff:10.10.2.17", ReflexiveIP: "192.0.2.1"}, "Building", "ip_address"},
		{"masked reflexive fallback", Network{ReflexiveIP: "192.0.2.x"}, "Egress", "reflexive_ip_address"},
		{"CGNAT is not reflexive evidence", Network{ReflexiveIP: "100.64.0.1"}, "unmapped", ""},
		{"private reflexive and relay ignored", Network{ReflexiveIP: "10.10.2.17", RelayIP: "192.0.2.1"}, "unmapped", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, how := LookupSite(sites, tc.n)
			if got.Name != tc.site || how != tc.source {
				t.Errorf("got %q via %q, want %q via %q", got.Name, how, tc.site, tc.source)
			}
		})
	}
}
