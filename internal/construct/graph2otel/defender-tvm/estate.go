// SPDX-License-Identifier: AGPL-3.0-only

package defendertvm

import (
	"crypto/sha256"
	"fmt"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
)

type estate struct {
	world   *common.World
	asOf    time.Time
	devices []device
	apps    []app
}

type device struct {
	id, inventoryID, aadID, name, os, version string
	slot                                      int
}

const maxDevices = 512

func newEstate(w *common.World, now time.Time, roster []devicefacts.Device, apps *directoryfacts.ApplicationInventory) (*estate, error) {
	e := &estate{world: w, asOf: now.UTC()}
	if len(roster) > 0 {
		users := make(map[string]int, len(w.Users))
		for i, u := range w.Users {
			users[u.ID] = i
		}
		for _, d := range roster {
			if len(e.devices) == maxDevices {
				break
			}
			slot, ok := users[d.UserID]
			if !ok || d.DefenderID == "" || d.Name == "" {
				return nil, fmt.Errorf("defender-tvm device fact lacks a hunting identity or tenant user")
			}
			if !windowsEndpoint(w.Seed, slot) {
				continue
			}
			h := e.digest("device-inventory", d.UserID)
			e.devices = append(e.devices, device{
				id: string(d.DefenderID), inventoryID: fmt.Sprintf("%x", h[:20]), aadID: string(d.EntraID), name: d.Name,
				slot: slot, os: "Windows11", version: "10.0.26100",
			})
		}
	}
	e.addApps(apps)
	return e, nil
}

func (e *estate) digest(kind, key string) [sha256.Size]byte {
	return sha256.Sum256([]byte(e.world.TenantID + "\x00defender-tvm\x00" + kind + "\x00" + key))
}

func (e *estate) keyedID(kind, key string) string {
	h := e.digest(kind, key)
	// A UUIDv8 namespace for durable fictional inventory IDs, not event IDs.
	h[6] = h[6]&0x0f | 0x80
	h[8] = h[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func (e *estate) aadObjectID(id string) string {
	return "tenantid=" + e.world.TenantID + ";objectid=" + id
}

func (d device) attributes() attrs {
	return attrs{"device_id": d.id, "device_name": d.name, "os_platform": d.os, "os_version": d.version}
}

func (e *estate) daysAgo(days int) string {
	return e.asOf.AddDate(0, 0, -days).Format(time.RFC3339)
}

// windowsEndpoint is the platform rule of the Intune families: devicefacts
// declares no operating system, so one census-ordinal cohort in five is macOS.
// This Defender projection models the Windows endpoints only.
func windowsEndpoint(seed uint64, ordinal int) bool {
	return (37*ordinal+int(seed%100))%100%5 != 4
}
