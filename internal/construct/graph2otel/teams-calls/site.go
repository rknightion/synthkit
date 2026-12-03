// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"net/netip"
	"strings"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
)

// LookupSite tries the reported subnet, endpoint host, then public reflexive
// address. Within each candidate, the longest site prefix covering it wins.
func LookupSite(sites []callfacts.Site, n callfacts.Network) (callfacts.Site, string) {
	for _, candidate := range [...]struct {
		prefix netip.Prefix
		source string
	}{
		{parseSubnet(n.Subnet), "subnet"},
		{hostPrefix(parseIP(n.IP)), "ip_address"},
		{reflexivePrefix(n.ReflexiveIP), "reflexive_ip_address"},
	} {
		if !candidate.prefix.IsValid() {
			continue
		}
		best := -1
		var matched callfacts.Site
		for _, site := range sites {
			for _, prefix := range site.Subnets {
				prefix = unmapPrefix(prefix)
				if prefix.Bits() > best && prefix.Bits() <= candidate.prefix.Bits() && prefix.Contains(candidate.prefix.Addr()) {
					best, matched = prefix.Bits(), site
				}
			}
		}
		if best >= 0 {
			return matched, candidate.source
		}
	}
	return callfacts.Site{Name: "unmapped"}, ""
}

// F3 validates the tenant prefixes as private or documentation ranges. Use a
// host only when the reflexive matcher considers it public and resolves that
// exact host back to its owning site. Private-only sites have no such evidence.
func ownedReflexiveIP(site callfacts.Site, sites []callfacts.Site) string {
	for _, prefix := range site.Subnets {
		addr := subnetHost(unmapPrefix(prefix), 1)
		if ipClass(addr) != "public" {
			continue
		}
		ip := addr.String()
		if match, source := LookupSite(sites, callfacts.Network{ReflexiveIP: ip}); source != "" && match.ID == site.ID {
			return ip
		}
	}
	return ""
}

func parseSubnet(s string) netip.Prefix {
	if prefix, err := netip.ParsePrefix(strings.TrimSpace(s)); err == nil {
		return unmapPrefix(prefix)
	}
	return hostPrefix(parseIP(s))
}

func hostPrefix(addr netip.Addr) netip.Prefix { return netip.PrefixFrom(addr, addr.BitLen()) }

func unmapPrefix(prefix netip.Prefix) netip.Prefix {
	if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
		prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
	}
	return prefix.Masked()
}

func reflexivePrefix(s string) netip.Prefix {
	s = strings.TrimSpace(s)
	if head, masked := strings.CutSuffix(s, ".x"); masked {
		addr, err := netip.ParseAddr(head + ".0")
		if err != nil || !addr.Is4() || ipClass(addr) != "public" {
			return netip.Prefix{}
		}
		return netip.PrefixFrom(addr, 24)
	}
	if addr := parseIP(s); ipClass(addr) == "public" {
		return hostPrefix(addr)
	}
	return netip.Prefix{}
}

func parseIP(s string) netip.Addr {
	addr, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return netip.Addr{}
	}
	return addr.WithZone("").Unmap()
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func ipClass(addr netip.Addr) string {
	switch {
	case !addr.IsGlobalUnicast():
		return ""
	case cgnat.Contains(addr):
		return "cgnat"
	case addr.IsPrivate():
		return "private"
	default:
		return "public"
	}
}
