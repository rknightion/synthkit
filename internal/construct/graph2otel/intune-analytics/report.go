// SPDX-License-Identifier: AGPL-3.0-only

package intuneanalytics

import (
	"fmt"
	"math/rand/v2"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
)

const (
	manufacturer = "Fictional Hardware"
	model        = "Office laptop"
	osVersion    = "10.0.26100.3000"
	// Large tenants model a bounded Endpoint Analytics enrolment ring, not a
	// census of all managed endpoints. This is a synthetic pilot size, not a
	// Graph reporting or licensing limit.
	pilotLimit = 1024
	reportDays = 7
)

type reportSnapshot struct {
	cutoff  time.Time
	devices []deviceReport
}

type reportDevice struct {
	id, name, serial string
	ordinal          uint64
	assessed         bool
}

type deviceReport struct {
	reportDevice
	boots         []startup
	apps          [len(apps)]usage
	cpu, ram      int
	batteryAge    int
	capacity      int
	drains        int
	processImpact int
}

type startup struct {
	at                               time.Time
	category, raw, stopCode, fault   string
	coreBoot, policyBoot, updateBoot int
	coreLogin, policyLogin, desktop  int
	loginMeasured                    bool
}

func (s startup) bootMS() int  { return s.coreBoot + s.policyBoot + s.updateBoot }
func (s startup) loginMS() int { return s.coreLogin + s.policyLogin + s.desktop }

var apps = [...]struct{ exe, display string }{
	{"Notes.exe", "Fictional Notes"},
	{"Workspace.exe", "Fictional Workspace"},
	{"Viewer.exe", "Fictional Viewer"},
}

const publisher = "Fictional Software"

type usage struct{ minutes, crashes, hangs, active int }

func (u *usage) add(v usage) {
	u.minutes += v.minutes
	u.crashes += v.crashes
	u.hangs += v.hangs
	u.active += v.active
}

func (u usage) failures() int { return u.crashes + u.hangs }
func (u usage) score() int    { return max(0, 100-10*u.failures()/max(1, u.active)) }

func selectDevices(w *common.World, roster []devicefacts.Device) ([]reportDevice, error) {
	if w == nil || w.TenantID == "" || common.CanonicalTenantID(w.TenantID) != w.TenantID {
		return nil, fmt.Errorf("intune analytics require an admitted tenant world")
	}
	if len(roster) > min(devicefacts.MaxDevices, len(w.Users)) {
		return nil, fmt.Errorf("intune analytics roster exceeds tenant capacity")
	}
	if len(roster) == 0 {
		return nil, nil
	}
	byUser := make(map[string]devicefacts.Device, len(roster))
	ids := make(map[devicefacts.IntuneManagedDeviceID]bool, len(roster))
	for i, device := range roster {
		id := string(device.IntuneID)
		if id == "" || common.CanonicalTenantID(id) != id || id == string(device.EntraID) || id == string(device.DefenderID) || device.Name == "" {
			return nil, fmt.Errorf("intune analytics roster row %d lacks a distinct managed-device identity", i)
		}
		if _, exists := byUser[device.UserID]; exists || ids[device.IntuneID] {
			return nil, fmt.Errorf("intune analytics roster row %d repeats a managed device or user", i)
		}
		byUser[device.UserID], ids[device.IntuneID] = device, true
	}
	// Placement can coincide across tenants. Check the supplied managed key
	// against the shared census before filtering out any device.
	canonical, err := devicefacts.NewRoster(w, min(devicefacts.MaxDevices, len(w.Users)))
	if err != nil {
		return nil, err
	}
	devices := make([]reportDevice, 0, min(pilotLimit, len(roster)))
	for i, expected := range canonical {
		device, ok := byUser[expected.UserID]
		if !ok {
			continue
		}
		if device.SiteID != expected.SiteID {
			return nil, fmt.Errorf("intune analytics roster does not match a tenant site")
		}
		if device.IntuneID != expected.IntuneID {
			return nil, fmt.Errorf("intune analytics roster managed-device identity does not match the admitted tenant")
		}
		delete(byUser, expected.UserID)
		// Preserve the managed estate's Windows partition and this report's
		// profile seed and pilot boundary, regardless of roster order or ID.
		cohort := (37*i + int(w.Seed%100)) % 100
		if cohort%5 == 4 || len(devices) == pilotLimit {
			continue
		}
		devices = append(devices, reportDevice{
			id: string(device.IntuneID), name: device.Name,
			serial: fmt.Sprintf("FICTIONAL-%06d", i+1), ordinal: uint64(i), assessed: cohort >= 5,
		})
	}
	if len(byUser) != 0 {
		return nil, fmt.Errorf("intune analytics roster contains users outside the tenant census")
	}
	return devices, nil
}

func makeReport(devices []reportDevice, seed uint64, cutoff time.Time) reportSnapshot {
	r := reportSnapshot{cutoff: cutoff, devices: make([]deviceReport, 0, len(devices))}
	for _, device := range devices {
		d := deviceReport{reportDevice: device}
		if d.assessed {
			d.sample(seed, d.ordinal, cutoff)
		}
		r.devices = append(r.devices, d)
	}
	return r
}

func (d *deviceReport) sample(seed, ordinal uint64, cutoff time.Time) {
	profile := rand.New(rand.NewPCG(seed^0x91bf3041, ordinal))
	// A mixed-age office laptop fleet has roughly a six-month to three-year
	// battery age spread. Individual pack ageing is slow, not hourly noise.
	d.batteryAge = 180 + profile.IntN(900)
	d.capacity = 100 - d.batteryAge/40 - profile.IntN(8)
	d.drains = d.batteryAge / (20 + profile.IntN(55))
	d.processImpact = 700 + profile.IntN(1500)
	cpuBase, ramBase := profile.IntN(9), profile.IntN(17)
	if profile.IntN(12) == 0 {
		// A small group of busy laptops experiences sustained resource spikes.
		cpuBase += 18
		ramBase += 22
	}
	totalCPU, totalRAM, workdays := 0, 0, 0
	for day := cutoff.AddDate(0, 0, -reportDays); day.Before(cutoff); day = day.AddDate(0, 0, 1) {
		rng := rand.New(rand.NewPCG(seed^ordinal, uint64(day.Unix()/86400)))
		if weekday := day.Weekday(); weekday >= time.Monday && weekday <= time.Friday {
			workdays++
			totalCPU += max(0, cpuBase+rng.IntN(9)-4)
			totalRAM += max(0, ramBase+rng.IntN(13)-6)
			// A primary app accounts for a few hours of an office day, plus
			// a lighter second app. Most device/app days have no crashes or hangs.
			for j, app := range [...]int{int(ordinal % uint64(len(apps))), int((ordinal + 1) % uint64(len(apps)))} {
				u := &d.apps[app]
				u.active = 1
				u.minutes += (150 + rng.IntN(121)) / (j + 1)
				if rng.IntN(80) == 0 {
					u.crashes++
				}
				if rng.IntN(110) == 0 {
					u.hangs++
				}
			}
		}
		// Roughly two office reboots per device-week: staggered between
		// Monday/Thursday and Tuesday/Friday, with rare failed restarts.
		phase := time.Weekday(ordinal % 2)
		if day.Weekday() == time.Monday+phase || day.Weekday() == time.Thursday+phase {
			d.boots = append(d.boots, newStartup(day, rng, cpuBase))
		}
	}
	d.cpu, d.ram = totalCPU/workdays, totalRAM/workdays
}

func newStartup(day time.Time, rng *rand.Rand, load int) startup {
	s := startup{
		at:       day.Add(8*time.Hour + time.Duration(rng.IntN(120))*time.Minute + time.Duration(rng.IntN(60))*time.Second),
		category: "restart_without_update", raw: "restartWithoutUpdate", stopCode: "0",
		coreBoot: 8500 + load*350 + rng.IntN(9500), policyBoot: 1500 + rng.IntN(5000),
		coreLogin: 3200 + rng.IntN(4500), policyLogin: 1400 + rng.IntN(5500),
		desktop: 1400 + load*260 + rng.IntN(5100), loginMeasured: true,
	}
	switch roll := rng.IntN(160); {
	case roll == 0:
		s.category, s.raw = "blue_screen", "blueScreen"
		s.stopCode, s.fault = "0x0000009F", "SYNTHETIC_POWER_TRANSITION"
		s.loginMeasured = false // failed restart: no login observation
	case roll < 5:
		s.category, s.raw = "restart_with_update", "restartWithUpdate"
		s.updateBoot = 27000 + rng.IntN(54000)
	}
	return s
}
