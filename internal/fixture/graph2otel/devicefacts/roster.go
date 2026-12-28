// SPDX-License-Identifier: AGPL-3.0-only

// Package devicefacts models a passive, fictional endpoint cohort for graph2otel.
package devicefacts

import (
	"crypto/sha256"
	"fmt"

	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
)

// MaxDevices bounds the optional cohort to the tenant census ceiling. It is
// an allocation bound, not a default, observed fleet size or telemetry budget.
const MaxDevices = 50_000

// IntuneManagedDeviceID is the managedDevice object's synthetic ID.
type IntuneManagedDeviceID string

// EntraRegistrationID is the synthetic Entra device registration (deviceId),
// not the directory object's id.
type EntraRegistrationID string

// DefenderMachineID is the synthetic Defender endpoint's hunting DeviceId.
type DefenderMachineID string

// Device ties three separate product identifiers to one synthetic endpoint.
// UserID and SiteID reference the same World. They do not establish ownership,
// current location or actor identity in a product record. Name is a fictional
// hostname label, not a globally unique key. No field is a wire contract.
type Device struct {
	IntuneID   IntuneManagedDeviceID
	EntraID    EntraRegistrationID
	DefenderID DefenderMachineID
	Name       string
	UserID     string
	SiteID     string
}

// NewRoster builds an independent slice from an admitted world. The explicit
// count selects one endpoint for each of the first count users, in census order.
// The shared prefix stays the same for a larger or smaller count. Zero selects
// no endpoints; counts above MaxDevices or the world user count are rejected.
func NewRoster(world *common.World, count int) ([]Device, error) {
	tenant, err := rosterTenant(world, count)
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, nil
	}
	names := identity.New(world.Seed)
	rows := make([]Device, count)
	for i, user := range world.Users[:count] {
		rows[i] = deviceAt(tenant, names, uint64(i), user)
	}
	return rows, nil
}

// ValidateRoster checks every product key and census position before a roster
// is shared across families, without allocating another fleet.
func ValidateRoster(world *common.World, rows []Device) error {
	tenant, err := rosterTenant(world, len(rows))
	if err != nil {
		return err
	}
	names := identity.New(world.Seed)
	for i, row := range rows {
		if row != deviceAt(tenant, names, uint64(i), world.Users[i]) {
			return fmt.Errorf("device roster row %d does not match the tenant census", i)
		}
	}
	return nil
}

func rosterTenant(world *common.World, count int) (string, error) {
	if world == nil {
		return "", fmt.Errorf("device roster requires a tenant world")
	}
	tenant := common.CanonicalTenantID(world.TenantID)
	if tenant == "" {
		return "", fmt.Errorf("device roster requires a valid tenant ID")
	}
	if count < 0 || count > min(MaxDevices, len(world.Users)) {
		return "", fmt.Errorf("device roster count must be in [0,%d]", min(MaxDevices, len(world.Users)))
	}
	return tenant, nil
}

func deviceAt(tenant string, names identity.Generator, i uint64, user common.User) Device {
	// Preserve the matching recipes already used by the Intune and Defender
	// candidates. The namespaces remain distinct even for the same user.
	return Device{
		IntuneID:   IntuneManagedDeviceID(uuid("intune-managed-device\x00" + tenant + "\x00" + user.ID)),
		EntraID:    EntraRegistrationID(uuid(tenant + ":aad-device:" + user.ID)),
		DefenderID: DefenderMachineID(fixture.HexID(tenant, 40, "defender-device", user.ID)),
		Name:       names.DeviceName(i),
		UserID:     user.ID,
		SiteID:     user.SiteID,
	}
}

func uuid(frame string) string {
	b := sha256.Sum256([]byte(frame))
	b[6] = b[6]&0x0f | 0x80 // RFC 9562 UUIDv8, as in the tenant foundation.
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
