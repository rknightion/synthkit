// SPDX-License-Identifier: AGPL-3.0-only

package identity_test

import (
	"net/mail"
	"net/netip"
	"regexp"
	"strings"
	"testing"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
)

const tenantSize = 22_000

func TestFictionalTenantVocabulary(t *testing.T) {
	documentation := []netip.Prefix{
		netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("198.51.100.0/24"),
		netip.MustParsePrefix("203.0.113.0/24"),
	}
	phone := regexp.MustCompile(`^\+441632960[0-9]{3}$`)
	g, same, other := identity.New(42), identity.New(42), identity.New(43)
	if g.Domain() != same.Domain() || g.Domain() == other.Domain() || !strings.HasSuffix(g.Domain(), ".example.com") {
		t.Fatal("domain must be stable, seed-dependent and reserved")
	}

	seen := make([]map[string]bool, 8)
	patterns := make([]map[string]bool, 4)
	changes := make([]int, len(seen))
	for i := range seen {
		seen[i] = make(map[string]bool)
	}
	for i := range patterns {
		patterns[i] = make(map[string]bool)
	}
	first := identityRow(g, 0)
	for i := range uint64(tenantSize) {
		got, repeated, alternate := identityRow(g, i), identityRow(same, i), identityRow(other, i)
		if got != repeated {
			t.Fatalf("identity at index %d is not reproducible", i)
		}
		p := g.Person(i)
		upn, err := mail.ParseAddress(p.UPN)
		if err != nil || upn.Address != p.UPN || !strings.HasSuffix(p.UPN, "@"+g.Domain()) {
			t.Fatalf("UPN at index %d is not a mailbox at the tenant domain", i)
		}
		if !phone.MatchString(g.PhoneNumber(i)) {
			t.Fatalf("phone at index %d is outside the Ofcom fictional range", i)
		}
		addr, subnet := g.PrivateIPv4(i), g.SiteSubnet(i/254)
		if !addr.Is4() || !addr.IsPrivate() || subnet.Bits() != 24 || subnet != subnet.Masked() || !subnet.Contains(addr) {
			t.Fatalf("address at index %d is not in its private site subnet", i)
		}
		if host := addr.As4()[3]; host == 0 || host == 255 {
			t.Fatalf("address at index %d is not a usable private host", i)
		}
		doc := g.DocumentationIPv4(i)
		allowed := false
		for _, block := range documentation {
			allowed = allowed || block.Contains(doc)
		}
		if !allowed || doc.As4()[3] == 0 || doc.As4()[3] == 255 {
			t.Fatalf("documentation address at index %d is not a usable RFC 5737 host", i)
		}
		for j, value := range got {
			seen[j][value] = true
			if value != alternate[j] {
				changes[j]++
			}
		}
		for j, name := range [...]string{p.DisplayName, g.DeviceName(i), g.RoomName(i), g.SiteName(i)} {
			// Ignore the ordinal so a counter alone cannot satisfy the diversity check.
			patterns[j][strings.TrimRight(name, "0123456789")] = true
		}
	}
	for j, min := range [...]int{tenantSize, tenantSize, tenantSize, tenantSize, tenantSize, 1_000, tenantSize, 762} {
		if len(seen[j]) < min || changes[j] < tenantSize/2 {
			t.Errorf("field %d: got %d distinct values and %d changes across seeds; need at least %d and %d", j, len(seen[j]), changes[j], min, tenantSize/2)
		}
	}
	for j, names := range patterns {
		if len(names) < 16 {
			t.Errorf("name kind %d has only %d stems", j, len(names))
		}
	}
	const last = ^uint64(0)
	end := identityRow(g, last)
	if end != identityRow(same, last) || end == identityRow(g, 0) {
		t.Fatal("maximum ordinal must be reproducible and independently addressable")
	}
	if got := identityRow(g, 0); got != first {
		t.Fatal("out-of-order lookup changed an identity")
	}
}

func TestNamesUseOnlyGenericVocabulary(t *testing.T) {
	// Reviewable common-word allowlist, not a deny-list of real identities.
	// Apply it to every emitted name stem, not merely to the first generated name.
	words := ` (striped|matte|dotted|woven|tinted|frosted|ribbed|brushed) (pebble|lantern|pencil|tile|leaf|ribbon|basket|shell) [0-9]+$`
	name := regexp.MustCompile(`^(fictional member|device|room|site)` + words)
	for _, seed := range [...]uint64{0, 42, ^uint64(0)} {
		g := identity.New(seed)
		for i := range uint64(tenantSize) {
			names := [...]string{g.Person(i).DisplayName, g.DeviceName(i), g.RoomName(i), g.SiteName(i)}
			for j, value := range names {
				if !name.MatchString(strings.ToLower(strings.ReplaceAll(value, "-", " "))) {
					t.Fatalf("name kind %d at index %d is not built solely from the approved generic vocabulary", j, i)
				}
			}
		}
	}
}

func identityRow(g identity.Generator, i uint64) [8]string {
	p := g.Person(i)
	return [8]string{p.DisplayName, p.UPN, g.DeviceName(i), g.RoomName(i), g.SiteName(i), g.PhoneNumber(i), g.PrivateIPv4(i).String(), g.DocumentationIPv4(i).String()}
}
