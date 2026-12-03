// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"net/netip"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
)

type Site = callfacts.Site
type Network = callfacts.Network

func TestBrowserProjectionUsesOnlyOwnedReflexiveSite(t *testing.T) {
	p := population{seed: 41, sites: []sitePopulation{
		{Site: Site{ID: "a", Name: "Private", Country: "GB", Subnets: []netip.Prefix{netip.MustParsePrefix("10.32.0.0/24")}}},
		{Site: Site{ID: "b", Name: "Doc v4", Country: "US", Subnets: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}},
		{Site: Site{ID: "c", Name: "Doc v6", Country: "CA", Subnets: []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/64")}}},
	}}
	s := newScheduler(p, testMint())
	start := time.Date(2026, 2, 2, 9, 0, 0, 0, time.UTC)
	for i, site := range p.sites {
		t.Run(site.Name, func(t *testing.T) {
			var mapped int
			for range 40 {
				network := s.network(member{site: i}, "web")
				media := Media{Label: "main-audio", CallerNetwork: network, Streams: []Stream{{ID: "browser", Start: start}}}
				call := &Call{ID: "browser-call", Start: start, Sessions: []Session{{Segments: []Segment{{Media: []Media{media}}}}}}
				v := callfacts.Version{Call: call, Number: 1, Record: s.assess.Assess(call)}
				for name, log := range ProjectLogs("tenant-fixture", v) {
					if name != "teams.call_stream" {
						continue
					}
					a := log.Attrs
					if a["caller_ip_address"] != nil || a["caller_subnet"] != nil {
						t.Fatal("browser log invented endpoint network evidence")
					}
					addr, _ := a["caller_reflexive_ip_address"].(string)
					if i == 0 && addr != "" {
						t.Fatalf("private-only browser got unowned reflexive address %q and site %v", addr, a["caller_site"])
					}
					if addr == "" {
						if a["caller_site"] != "unmapped" || a["caller_site_country"] != nil || a["caller_site_match"] != nil || a["caller_site_latitude"] != nil {
							t.Fatalf("browser without an address claimed location: %v", a)
						}
						continue
					}
					if ip, err := netip.ParseAddr(addr); err != nil || !site.Subnets[0].Contains(ip) || a["caller_site"] != site.Name || a["caller_site_country"] != site.Country || a["caller_site_match"] != "reflexive_ip_address" {
						t.Fatalf("browser at %s did not map via its own declared prefix: %q, site=%v, match=%v", site.Name, addr, a["caller_site"], a["caller_site_match"])
					}
					mapped++
				}
			}
			if i != 0 && mapped == 0 {
				t.Fatal("declared documentation prefix never yielded a mapped browser stream")
			}
		})
	}
}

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
