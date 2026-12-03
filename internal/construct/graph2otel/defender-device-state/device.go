// SPDX-License-Identifier: AGPL-3.0-only

package defenderdevicestate

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net/netip"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
)

type device struct {
	id, name, group           string
	aadID                     devicefacts.EntraRegistrationID
	hardwareID, mac           string
	account, domain, upn, sid string
	sensorSID                 string
	localIP, addresses        string
	publicIP, remoteIP        string
	zone                      *time.Location
	ordinal                   int
}

func devicesFor(world *common.World, roster map[string]devicefacts.Device) ([]device, error) {
	gen := identity.New(world.Seed)
	bySite := make(map[string]int, len(world.Sites))
	for i, site := range world.Sites {
		bySite[site.ID] = i
	}
	ordinals := make([]uint64, len(world.Sites))
	domainSID := sha256.Sum256([]byte(world.TenantID))
	sidBase := fmt.Sprintf("S-1-5-21-%d-%d-%d-", binary.BigEndian.Uint32(domainSID[:4]), binary.BigEndian.Uint32(domainSID[4:8]), binary.BigEndian.Uint32(domainSID[8:12]))
	devices := make([]device, 0, len(roster))
	matched := 0
	if len(roster) == 0 {
		return devices, nil
	}
	// Preserve census ordinals for address allocation and poll phase, even
	// when composition selects a sparse endpoint cohort.
	for i, user := range world.Users {
		siteIndex := bySite[user.SiteID] // Validated by the tenant world.
		siteOrdinal := ordinals[siteIndex]
		ordinals[siteIndex]++
		row, selected := roster[user.ID]
		if !selected {
			continue
		}
		if row.SiteID != user.SiteID {
			return nil, fmt.Errorf("defender device-state roster site does not match the tenant census")
		}
		matched++
		if !windowsEndpoint(world.Seed, i) {
			continue
		}
		site := world.Sites[siteIndex]
		account, _, _ := strings.Cut(user.UPN, "@")
		mac := world.Seed + uint64(i)
		d := device{
			id: string(row.DefenderID), name: row.Name, group: site.Name, ordinal: i,
			aadID: row.EntraID, hardwareID: deviceUUID(world.TenantID, user.ID, "hardware"),
			mac:     fmt.Sprintf("02-%02X-%02X-%02X-%02X-%02X", byte(mac>>32), byte(mac>>24), byte(mac>>16), byte(mac>>8), byte(mac)),
			account: account, domain: world.Domain, upn: user.UPN,
			sid: fmt.Sprintf("%s%d", sidBase, 1000+2*i), sensorSID: fmt.Sprintf("%s%d", sidBase, 1001+2*i),
			publicIP: gen.DocumentationIPv4(uint64(siteIndex)).String(), remoteIP: gen.DocumentationIPv4(256).String(), zone: site.Location,
		}
		if addr, bits := siteAddress(site.Subnets, siteOrdinal); addr.IsValid() {
			d.localIP = addr.String()
			// Address lists are JSON *strings* on the wire, not OTLP arrays.
			d.addresses = fmt.Sprintf(`[{"IPAddress":%q,"SubnetPrefix":%d,"AddressType":"Private"}]`, d.localIP, bits)
		}
		devices = append(devices, d)
	}
	if matched != len(roster) {
		return nil, fmt.Errorf("defender device-state roster contains a user outside the tenant census")
	}
	return devices, nil
}

func deviceUUID(tenant, user, namespace string) string {
	b := sha256.Sum256([]byte(tenant + ":" + namespace + ":" + user))
	b[6] = b[6]&0x0f | 0x80
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Allocate within the declared site's subnets. Do not reuse an address or
// invent an unbound subnet if the declared pools run out. The tenant user
// ceiling is below 2^32, so a wider IPv6 pool never needs its full capacity.
func siteAddress(prefixes []netip.Prefix, index uint64) (netip.Addr, int) {
	for _, p := range prefixes {
		capacity := uint64(1) << min(32, p.Addr().BitLen()-p.Bits())
		var first uint64
		if p.Addr().Is4() && p.Bits() < 31 {
			capacity -= 2 // Network and broadcast addresses.
			first = 1
		} else if p.Addr().Is6() && p.Bits() < 128 {
			capacity-- // Subnet-router anycast address.
			first = 1
		}
		if index >= capacity {
			index -= capacity
			continue
		}
		offset := index + first
		if p.Addr().Is4() {
			b := p.Addr().As4()
			binary.BigEndian.PutUint32(b[:], binary.BigEndian.Uint32(b[:])+uint32(offset))
			return netip.AddrFrom4(b), p.Bits()
		}
		b := p.Addr().As16()
		binary.BigEndian.PutUint64(b[8:], binary.BigEndian.Uint64(b[8:])+offset)
		return netip.AddrFrom16(b), p.Bits()
	}
	return netip.Addr{}, 0
}

// windowsEndpoint is the platform rule of the Intune families: devicefacts
// declares no operating system, so one census-ordinal cohort in five is macOS.
// This Defender projection models the Windows endpoints only.
func windowsEndpoint(seed uint64, ordinal int) bool {
	return (37*ordinal+int(seed%100))%100%5 != 4
}
