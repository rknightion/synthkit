// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"encoding/hex"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/failuremode"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
)

const (
	maxUsers        = 50000
	maxSites        = 256
	maxTrunks       = 1024
	maxSitePrefixes = 16
)

// TenantConfig declares fictional inventory shared by all graph2otel families.
type TenantConfig struct {
	// ID overrides the declaration-seeded tenant GUID. Use a synthetic UUID only.
	ID string `yaml:"id,omitempty"`
	// DisplayName is the fictional tenant name. Defaults to Example Tenant.
	DisplayName string `yaml:"display_name,omitempty"`
	// Domain overrides the synthetic verified domain with an example.com, example.net or example.org domain or subdomain.
	Domain string `yaml:"domain,omitempty"`
	// UserCount is the synthetic census size. Omitted models a small office with 25 people; zero is allowed.
	UserCount *int `yaml:"user_count,omitempty"`
	// Sites sets the offices used for geography, time zones and local network joins. Omitted models one UK office.
	Sites []SiteConfig `yaml:"sites,omitempty"`
	// Trunks declares calling routes by site. Omitted creates one synthetic trunk per site; an empty list creates none.
	Trunks []TrunkConfig `yaml:"trunks,omitempty"`
}

// SiteConfig describes one fictional office in the synthetic tenant.
type SiteConfig struct {
	// Name is a unique synthetic site key used by trunks. Use letters, digits, dots, underscores or hyphens.
	Name string `yaml:"name"`
	// Country is the two-letter country code.
	Country string `yaml:"country"`
	// TimeZone is the site's IANA time zone for business-hours arrivals.
	TimeZone string `yaml:"time_zone"`
	// Latitude is the office region's latitude in degrees.
	Latitude float64 `yaml:"latitude"`
	// Longitude is the office region's longitude in degrees.
	Longitude float64 `yaml:"longitude"`
	// Subnets are non-overlapping private or documentation CIDRs; omitted generates a private subnet.
	Subnets []string `yaml:"subnets,omitempty"`
	// PhoneCount reserves fictional numbers for this site. Sites share each pool within a tenant.
	PhoneCount int `yaml:"phone_count,omitempty"`
	// PhonePool selects a fictional range matching the site country (GB or DE, 1,000 each, or US, 100). Omitted uses GB at any site.
	PhonePool string `yaml:"phone_pool,omitempty" json:",omitempty"`
}

// TrunkConfig describes a fictional gateway attached to one declared site.
type TrunkConfig struct {
	// Name is the unique synthetic trunk name.
	Name string `yaml:"name"`
	// Site names the site attached to the trunk.
	Site string `yaml:"site"`
	// FQDN optionally overrides the generated hostname. It must be a subdomain of the tenant domain.
	FQDN string `yaml:"fqdn,omitempty"`
}

// CanonicalTenantID returns a lower-case hyphenated GUID, or empty if invalid.
func CanonicalTenantID(id string) string {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return ""
	}
	withoutHyphens := strings.ReplaceAll(id, "-", "")
	if len(withoutHyphens) != 32 || withoutHyphens == strings.Repeat("0", 32) {
		return ""
	}
	if _, err := hex.DecodeString(withoutHyphens); err != nil {
		return ""
	}
	return strings.ToLower(id)
}

func stableGUID(seed string, parts ...string) string {
	// The custom deterministic hash follows the RFC 9562 UUIDv8 encoding.
	value, _ := hex.DecodeString(fixture.HexID(seed, 32, parts...))
	value[6] = value[6]&0x0f | 0x80
	value[8] = value[8]&0x3f | 0x80
	h := hex.EncodeToString(value)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// TenantTopology is the validated, seed-resolved tenant before user allocation.
// Admission can inspect its effective identity without constructing a census.
type TenantTopology struct {
	world           World
	declarationSeed string
	userCount       int
}

// TenantID returns the effective substrate identity for set validation.
func (t *TenantTopology) TenantID() string { return t.world.TenantID }

// FailureTargets projects the admitted site and trunk identities without
// materialising users or exposing the mutable backing slices.
func (t *TenantTopology) FailureTargets() []failuremode.Target {
	targets := make([]failuremode.Target, 0, len(t.world.Sites)+len(t.world.Trunks))
	for _, site := range t.world.Sites {
		targets = append(targets, failuremode.Target{Name: failuremode.SiteScope(site.Name), Axis: failuremode.AxisSite})
	}
	for _, trunk := range t.world.Trunks {
		targets = append(targets, failuremode.Target{Name: failuremode.TrunkScope(trunk.FQDN), Axis: failuremode.AxisTrunk})
	}
	return targets
}

// ResolveTopology validates the declaration and resolves identities without
// allocating users. The seed belongs to the declaration, not a runtime tick.
func ResolveTopology(declarationSeed string, cfg TenantConfig) (*TenantTopology, error) {
	seed, err := strconv.ParseUint(fixture.HexID(declarationSeed, 16, "tenant-world"), 16, 64)
	if err != nil {
		return nil, err
	}
	gen := identity.New(seed)
	id := CanonicalTenantID(cfg.ID)
	if cfg.ID == "" {
		id = stableGUID(declarationSeed, "tenant")
	} else if id == "" {
		return nil, fmt.Errorf("tenant.id must be a non-zero hyphenated GUID")
	}
	domain := strings.ToLower(cfg.Domain)
	if domain == "" {
		domain = gen.Domain()
	}
	if !validDNSName(domain) || !exampleDomain(domain) {
		return nil, fmt.Errorf("tenant.domain must be under a reserved example domain")
	}
	name := strings.TrimSpace(cfg.DisplayName)
	if name == "" {
		name = "Example Tenant"
	}
	users := 25
	if cfg.UserCount != nil {
		users = *cfg.UserCount
	}
	if users < 0 || users > maxUsers {
		return nil, fmt.Errorf("tenant.user_count must be in [0,%d]", maxUsers)
	}
	siteConfigs := cfg.Sites
	if len(siteConfigs) == 0 {
		// A generic London-area office; the coordinates are for the region, not an address.
		siteConfigs = []SiteConfig{{Name: strings.ReplaceAll(gen.SiteName(0), " ", "-"), Country: "GB", TimeZone: "Europe/London", Latitude: 51.5, Longitude: -0.1, PhoneCount: 3}}
	}
	if len(siteConfigs) > maxSites {
		return nil, fmt.Errorf("tenant.sites exceeds %d sites", maxSites)
	}
	world := &World{Seed: seed, TenantID: id, Domain: domain, DisplayName: name}
	if err := world.buildSites(declarationSeed, gen, siteConfigs); err != nil {
		return nil, err
	}
	if err := world.buildTrunks(declarationSeed, cfg.Trunks); err != nil {
		return nil, err
	}
	return &TenantTopology{world: *world, declarationSeed: declarationSeed, userCount: users}, nil
}

// NewWorld materialises the census at Build without sharing mutable inventory
// with the admitted topology or another runtime world.
func (t *TenantTopology) NewWorld() *World {
	world := t.world
	world.Sites = slices.Clone(world.Sites)
	for i := range world.Sites {
		world.Sites[i].Subnets = slices.Clone(world.Sites[i].Subnets)
	}
	world.Trunks = slices.Clone(world.Trunks)
	world.PhoneRanges = slices.Clone(world.PhoneRanges)
	for i := range world.PhoneRanges {
		world.PhoneRanges[i].Numbers = slices.Clone(world.PhoneRanges[i].Numbers)
	}
	gen := identity.New(world.Seed)
	world.Users = make([]User, t.userCount)
	for i := range world.Users {
		p := gen.Person(uint64(i))
		local, _, _ := strings.Cut(p.UPN, "@")
		world.Users[i] = User{
			ID: stableGUID(t.declarationSeed, "user", strconv.Itoa(i)), DisplayName: p.DisplayName,
			UPN: local + "@" + world.Domain, SiteID: world.Sites[i%len(world.Sites)].ID,
		}
	}
	return &world
}

// NewWorld resolves the declaration and materialises its users in one call.
func NewWorld(declarationSeed string, cfg TenantConfig) (*World, error) {
	topology, err := ResolveTopology(declarationSeed, cfg)
	if err != nil {
		return nil, err
	}
	return topology.NewWorld(), nil
}

func (w *World) buildSites(seed string, gen identity.Generator, configs []SiteConfig) error {
	names := make(map[string]bool, len(configs))
	var allSubnets []netip.Prefix
	numberIndex := make(map[string]int)
	seenNumbers := map[string]bool{}
	for i, sc := range configs {
		name := sc.Name
		key := strings.ToLower(name)
		country := strings.ToUpper(sc.Country)
		if !validSiteName(name) || names[key] {
			return fmt.Errorf("tenant.sites[%d].name must be unique and use letters, digits, dots, underscores or hyphens", i)
		}
		names[key] = true
		if len(country) != 2 || country[0] < 'A' || country[0] > 'Z' || country[1] < 'A' || country[1] > 'Z' {
			return fmt.Errorf("tenant.sites[%d].country must be a two-letter code", i)
		}
		loc, err := time.LoadLocation(sc.TimeZone)
		if err != nil || sc.TimeZone == "" || sc.TimeZone == "Local" {
			return fmt.Errorf("tenant.sites[%d].time_zone must be an IANA time zone", i)
		}
		if math.IsNaN(sc.Latitude) || math.IsNaN(sc.Longitude) || math.Abs(sc.Latitude) > 90 || math.Abs(sc.Longitude) > 180 {
			return fmt.Errorf("tenant.sites[%d] coordinates must be finite and in range", i)
		}
		if len(sc.Subnets) > maxSitePrefixes {
			return fmt.Errorf("tenant.sites[%d].subnets exceeds %d CIDRs", i, maxSitePrefixes)
		}
		site := Site{ID: stableGUID(seed, "site", key), Name: name, Country: country, TimeZone: sc.TimeZone, Location: loc, Latitude: sc.Latitude, Longitude: sc.Longitude}
		if len(sc.Subnets) == 0 {
			site.Subnets = []netip.Prefix{gen.SiteSubnet(uint64(i))}
		} else {
			for _, raw := range sc.Subnets {
				prefix, err := netip.ParsePrefix(raw)
				if err != nil || prefix != prefix.Masked() || !reservedPrefix(prefix) {
					return fmt.Errorf("tenant.sites[%d].subnets must contain canonical private or documentation CIDRs", i)
				}
				site.Subnets = append(site.Subnets, prefix)
			}
		}
		for _, prefix := range site.Subnets {
			for _, previous := range allSubnets {
				if previous.Overlaps(prefix) {
					return fmt.Errorf("tenant.sites[%d].subnets overlaps a previously declared site subnet", i)
				}
			}
			allSubnets = append(allSubnets, prefix)
		}
		pool := sc.PhonePool
		if pool == "" {
			pool = "GB"
		} else if pool != country {
			return fmt.Errorf("tenant.sites[%d].phone_pool must match the site country", i)
		}
		numberAt, capacity := gen.PhonePool(pool)
		if capacity == 0 {
			return fmt.Errorf("tenant.sites[%d].phone_pool must be GB, DE or US", i)
		}
		first := numberIndex[pool]
		if first < 0 || sc.PhoneCount < 0 || sc.PhoneCount > capacity-first {
			return fmt.Errorf("tenant.sites[%d].phone_count exceeds tenant pool of %d or is negative", i, capacity)
		}
		if sc.PhoneCount != 0 {
			allocation := PhoneRange{SiteID: site.ID, Numbers: make([]string, 0, sc.PhoneCount)}
			next := uint64(first)
			for range sc.PhoneCount {
				number := numberAt(next)
				if seenNumbers[number] {
					return fmt.Errorf("tenant.sites[%d].phone_count exhausted the fictional number pool", i)
				}
				seenNumbers[number] = true
				allocation.Numbers = append(allocation.Numbers, number)
				next++
			}
			numberIndex[pool] = first + sc.PhoneCount
			w.PhoneRanges = append(w.PhoneRanges, allocation)
		}
		w.Sites = append(w.Sites, site)
	}
	return nil
}

func (w *World) buildTrunks(seed string, configs []TrunkConfig) error {
	if configs == nil {
		for _, site := range w.Sites {
			configs = append(configs, TrunkConfig{Name: site.Name + " Trunk", Site: site.Name})
		}
	}
	if len(configs) > maxTrunks {
		return fmt.Errorf("tenant.trunks exceeds %d trunks", maxTrunks)
	}
	siteIDs := make(map[string]string, len(w.Sites))
	for _, s := range w.Sites {
		siteIDs[strings.ToLower(s.Name)] = s.ID
	}
	names, fqdns := make(map[string]bool, len(configs)), make(map[string]bool, len(configs))
	for i, tc := range configs {
		name := strings.TrimSpace(tc.Name)
		key := strings.ToLower(name)
		if name == "" || names[key] {
			return fmt.Errorf("tenant.trunks[%d].name must be non-empty and unique", i)
		}
		site := siteIDs[strings.ToLower(strings.TrimSpace(tc.Site))]
		if site == "" {
			return fmt.Errorf("tenant.trunks[%d].site must name a declared site", i)
		}
		id := stableGUID(seed, "trunk", key)
		fqdn := strings.ToLower(tc.FQDN)
		if fqdn == "" {
			fqdn = "trunk-" + id[:13] + "." + w.Domain
		}
		if !validDNSName(fqdn) || !strings.HasSuffix(fqdn, "."+w.Domain) || fqdns[fqdn] {
			return fmt.Errorf("tenant.trunks[%d].fqdn must be a unique hostname under the tenant domain", i)
		}
		names[key], fqdns[fqdn] = true, true
		w.Trunks = append(w.Trunks, Trunk{ID: id, Name: name, SiteID: site, FQDN: fqdn})
	}
	return nil
}

func validSiteName(s string) bool {
	if s == "" || len(s) > 63 {
		return false
	}
	for _, c := range s {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func validDNSName(s string) bool {
	if len(s) > 253 {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !('a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func exampleDomain(domain string) bool {
	for _, reserved := range []string{"example.com", "example.net", "example.org"} {
		if domain == reserved || strings.HasSuffix(domain, "."+reserved) {
			return true
		}
	}
	return false
}

var reservedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("172.16.0.0/12"), netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("fc00::/7"), netip.MustParsePrefix("2001:db8::/32"),
}

func reservedPrefix(p netip.Prefix) bool {
	for _, allowed := range reservedPrefixes {
		if p.Bits() >= allowed.Bits() && allowed.Contains(p.Addr()) {
			return true
		}
	}
	return false
}
