// SPDX-License-Identifier: AGPL-3.0-only

// Package identity generates fictional identities for synthetic tenant worlds.
package identity

import (
	"fmt"
	"math/rand/v2"
	"net/netip"
	"strconv"
	"strings"
)

// Generator is an immutable, indexed vocabulary. Lookups can be made in any
// order, including concurrently. The seed scopes a tenant's vocabulary, not
// event IDs, and the zero value is equivalent to New(0).
type Generator struct{ seed uint64 }

// Person holds a generic directory display name and its synthetic sign-in name.
type Person struct{ DisplayName, UPN string }

// New returns the vocabulary for a tenant seed.
func New(seed uint64) Generator { return Generator{seed: seed} }

// Domain returns a seed-specific subdomain of example.com, reserved for
// examples by RFC 2606: https://www.rfc-editor.org/rfc/rfc2606.html#section-3.
func (g Generator) Domain() string {
	return "tenant-" + strconv.FormatUint(g.seed, 16) + ".example.com"
}

const (
	personKind = iota
	deviceKind
	roomKind
	siteKind
)

// The vocabulary uses ordinary adjectives and objects, not names of people,
// organisations, products or cities. The ordinal disambiguates reused stems.
var adjectives = [...]string{"Striped", "Matte", "Dotted", "Woven", "Tinted", "Frosted", "Ribbed", "Brushed"}
var objects = [...]string{"Pebble", "Lantern", "Pencil", "Tile", "Leaf", "Ribbon", "Basket", "Shell"}

func (g Generator) name(kind uint64, index uint64, role, separator string) string {
	r := rand.NewPCG(g.seed^kind, index).Uint64()
	return role + separator + adjectives[r%uint64(len(adjectives))] + separator +
		objects[(r/uint64(len(adjectives)))%uint64(len(objects))] + separator + strconv.FormatUint(index, 10)
}

// Person returns a fictional directory member at index, with a unique UPN
// within the tenant and no personal name components.
func (g Generator) Person(index uint64) Person {
	return Person{
		DisplayName: g.name(personKind, index, "Fictional Member", " "),
		UPN:         "member-" + strconv.FormatUint(index, 10) + "@" + g.Domain(),
	}
}

// DeviceName returns a synthetic device hostname label at index.
func (g Generator) DeviceName(index uint64) string {
	return strings.ToLower(g.name(deviceKind, index, "device", "-"))
}

// RoomName returns a fictional meeting-room name at index.
func (g Generator) RoomName(index uint64) string {
	return g.name(roomKind, index, "Room", " ")
}

// SiteName returns a fictional office-site name at index.
func (g Generator) SiteName(index uint64) string {
	return g.name(siteKind, index, "Site", " ")
}

// PhoneNumber returns an E.164 string from the UK no-area drama range
// (01632 960000 through 01632 960999). It repeats every 1,000 indices;
// callers must not use it as a unique person or device key.
// https://www.ofcom.org.uk/phones-and-broadband/phone-numbers/numbers-for-drama
func (g Generator) PhoneNumber(index uint64) string {
	return fmt.Sprintf("+441632960%03d", g.slot(index, 1_000))
}

// SiteSubnet returns a /24 from the RFC 1918 private 10/8 block, unique for
// the first 65,536 indices: https://www.rfc-editor.org/rfc/rfc1918.html#section-3.
func (g Generator) SiteSubnet(index uint64) netip.Prefix {
	slot := g.slot(index, 1<<16)
	return netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(slot >> 8), byte(slot), 0}), 24)
}

const hostsPerSubnet = 254

// PrivateIPv4 walks usable hosts in site-subnet order. Host index i belongs
// to SiteSubnet(i/254). It repeats when the RFC 1918 site pool wraps.
func (g Generator) PrivateIPv4(index uint64) netip.Addr {
	octets := g.SiteSubnet(index / hostsPerSubnet).Addr().As4()
	octets[3] = byte(index%hostsPerSubnet + 1)
	return netip.AddrFrom4(octets)
}

// DocumentationIPv4 returns a usable host from the three RFC 5737 TEST-NET
// blocks. It repeats every 762 indices and must not be used as a unique key.
// https://www.rfc-editor.org/rfc/rfc5737.html#section-3
func (g Generator) DocumentationIPv4(index uint64) netip.Addr {
	blocks := [...][3]byte{{192, 0, 2}, {198, 51, 100}, {203, 0, 113}}
	slot := g.slot(index, uint64(len(blocks))*hostsPerSubnet)
	p := blocks[slot/hostsPerSubnet]
	return netip.AddrFrom4([4]byte{p[0], p[1], p[2], byte(slot%hostsPerSubnet + 1)})
}

// Rotate a finite pool without an overflowing addition at large indices.
func (g Generator) slot(index, size uint64) uint64 {
	return (g.seed%size + index%size) % size
}
