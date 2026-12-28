// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func TestRuntimeWorldDoesNotChangeAdmittedTopology(t *testing.T) {
	topology, err := ResolveTopology("fixture-declaration", TenantConfig{})
	if err != nil {
		t.Fatal(err)
	}
	first := topology.NewWorld()
	siteID, prefix := first.Sites[0].ID, first.Sites[0].Subnets[0]
	trunk, number := first.Trunks[0], first.PhoneRanges[0].Numbers[0]
	first.Sites[0].ID = "changed-site"
	first.Sites[0].Subnets[0] = netip.Prefix{}
	first.Trunks[0].SiteID = "changed-trunk"
	first.PhoneRanges[0].SiteID = "changed-range"
	first.PhoneRanges[0].Numbers[0] = "changed-number"
	first.Users[0].SiteID = "changed-user"

	second := topology.NewWorld()
	if second.Sites[0].ID != siteID || second.Sites[0].Subnets[0] != prefix {
		t.Error("rebuilding from the admitted topology inherited a runtime site change")
	}
	if second.Trunks[0] != trunk || second.PhoneRanges[0].SiteID != siteID || second.PhoneRanges[0].Numbers[0] != number {
		t.Error("rebuilding from the admitted topology inherited a runtime trunk or phone change")
	}
	if second.Users[0].SiteID != siteID {
		t.Error("rebuilt user no longer joins the admitted site")
	}
}

func TestWorldResolvesFictionalJoinsAndStableTenant(t *testing.T) {
	const seed = "fixture-declaration"
	users := 4
	cfg := TenantConfig{
		Domain: "Example.NET", DisplayName: "Example Offices", UserCount: &users,
		Sites: []SiteConfig{
			{Name: "West", Country: "gb", TimeZone: "Europe/London", Latitude: 51.5, Longitude: -0.1, PhoneCount: 2},
			{Name: "East", Country: "jp", TimeZone: "Asia/Tokyo", Latitude: 35.7, Longitude: 139.7, Subnets: []string{"192.0.2.0/24"}, PhoneCount: 1},
		},
		Trunks: []TrunkConfig{{Name: "Example Route", Site: "East", FQDN: "Voice.Example.NET"}},
	}
	a, err := NewWorld(seed, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewWorld(seed, cfg)
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatalf("same seed and declaration changed world: %v", err)
	}
	other, err := NewWorld(seed+"2", cfg)
	if err != nil || a.TenantID == other.TenantID || CanonicalTenantID(a.TenantID) != a.TenantID {
		t.Fatalf("tenant GUID did not derive from the declaration seed: %v", err)
	}
	if a.Domain != "example.net" || a.DisplayName != cfg.DisplayName || len(a.Sites) != 2 || len(a.Users) != users || len(a.Trunks) != 1 || len(a.PhoneRanges) != 2 {
		t.Fatalf("declared tenant inventory lost: %+v", a)
	}
	west, east := a.Sites[0], a.Sites[1]
	if west.Country != "GB" || west.Location.String() != "Europe/London" || west.Latitude != 51.5 || west.Longitude != -0.1 || len(west.Subnets) != 1 || !west.Subnets[0].Addr().IsPrivate() {
		t.Fatalf("wrong western site: %+v", west)
	}
	if east.Country != "JP" || east.Location.String() != "Asia/Tokyo" || len(east.Subnets) != 1 || east.Subnets[0] != netip.MustParsePrefix("192.0.2.0/24") || a.Trunks[0].SiteID != east.ID || a.Trunks[0].FQDN != "voice.example.net" {
		t.Fatalf("wrong eastern site or trunk join: %+v %+v", east, a.Trunks)
	}
	ids, upns, phones := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, u := range a.Users {
		if ids[u.ID] || upns[u.UPN] || !strings.HasSuffix(u.UPN, "@example.net") || u.DisplayName == "" || (u.SiteID != west.ID && u.SiteID != east.ID) {
			t.Fatalf("non-unique or unlinked user: %+v", u)
		}
		ids[u.ID], upns[u.UPN] = true, true
	}
	for i, pr := range a.PhoneRanges {
		if pr.SiteID != a.Sites[i].ID || len(pr.Numbers) != cfg.Sites[i].PhoneCount {
			t.Fatalf("wrong site phone allocation: %+v", pr)
		}
		for _, number := range pr.Numbers {
			if phones[number] || !strings.HasPrefix(number, "+441632960") {
				t.Fatalf("not a unique fictional number: %q", number)
			}
			phones[number] = true
		}
	}
	cfg.ID = "AAAAAAAA-AAAA-8AAA-AAAA-AAAAAAAAAAAA"
	explicit, err := NewWorld(seed, cfg)
	if err != nil || explicit.TenantID != strings.ToLower(cfg.ID) {
		t.Fatalf("explicit tenant id not honoured: %v", err)
	}
	cfg.Sites[1].Subnets = []string{"192.0.0.0/8"} // Supernet of a documentation range is not reserved.
	if _, err := NewWorld(seed, cfg); err == nil || !strings.Contains(err.Error(), "CIDRs") {
		t.Fatalf("accepted a subnet escaping the documentation range: %v", err)
	}
}

func TestTenantPhonePools(t *testing.T) {
	site := func(name, country, pool string, count int) SiteConfig {
		return SiteConfig{Name: name, Country: country, TimeZone: "UTC", PhonePool: pool, PhoneCount: count}
	}
	cfg := TenantConfig{Sites: []SiteConfig{
		site("East", "US", "US", 60), site("Central", "DE", "DE", 1000),
		site("West", "US", "US", 40), site("Legacy", "US", "", 1000),
	}}
	w, err := NewWorld("regional", cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, allocation := range w.PhoneRanges {
		for _, n := range allocation.Numbers {
			if got[n] {
				t.Fatal("duplicate reservation across sites")
			}
			got[n] = true
		}
	}
	for _, pool := range []struct {
		prefix      string
		first, last int
	}{
		{"+441632960", 0, 999}, {"+496990009", 0, 999}, {"+12125550", 100, 199},
	} {
		for suffix := pool.first; suffix <= pool.last; suffix++ {
			if !got[fmt.Sprintf("%s%03d", pool.prefix, suffix)] {
				t.Fatalf("missing reserved suffix %d in %s", suffix, pool.prefix)
			}
		}
	}
	for _, extra := range []SiteConfig{
		site("Overflow", "US", "US", 1), site("Overflow", "DE", "DE", 1),
		site("Overflow", "GB", "GB", 1),
	} {
		if _, err := NewWorld("regional", TenantConfig{Sites: append(cfg.Sites, extra)}); err == nil {
			t.Fatalf("accepted exhausted %s pool", extra.PhonePool)
		}
	}
	for _, invalid := range []SiteConfig{site("Wrong", "DE", "US", 1), site("Unknown", "JP", "JP", 1)} {
		if _, err := NewWorld("regional", TenantConfig{Sites: []SiteConfig{invalid}}); err == nil {
			t.Fatal("accepted mismatched or unsupported phone pool")
		}
	}
}

// The runner hashes the JSON declaration for graph2otel.startup. Adding an
// optional pool must preserve the fingerprint of existing declarations.
func TestPhonePoolStartupDeclaration(t *testing.T) {
	site := SiteConfig{Name: "East", Country: "US", TimeZone: "America/New_York", PhoneCount: 2}
	legacy, err := json.Marshal(site)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(legacy), `"PhonePool"`) {
		t.Fatal("omitted phone pool changed the startup declaration")
	}
	site.PhonePool = "US"
	regional, err := json.Marshal(site)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(regional), `"PhonePool":"US"`) {
		t.Fatal("explicit phone pool missing from the startup declaration")
	}
}
