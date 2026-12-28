// SPDX-License-Identifier: AGPL-3.0-only

package intunedevices

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strconv"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type device struct {
	user                                  common.User
	ordinal                               int
	id, name, serial                      string
	os, platform, version, kind           string
	compliance                            string
	encrypted, signatureOverdue, detected bool
	firstObserved                         time.Time
	syncPhase                             time.Duration
	eventPhase                            uint64
}

const (
	baselinePolicy    = "Workstation encryption baseline"
	encryptionSetting = "Require device encryption"
	manufacturer      = "Fictional Hardware"
	model             = "Office laptop"
	tpmSpec           = "2.0, 0, 1.64"
)

func tenantDevices(world *common.World, roster []devicefacts.Device) ([]device, error) {
	if world == nil || world.TenantID == "" || common.CanonicalTenantID(world.TenantID) != world.TenantID {
		return nil, fmt.Errorf("intune devices require an admitted tenant world")
	}
	if len(roster) > min(devicefacts.MaxDevices, len(world.Users)) {
		return nil, fmt.Errorf("intune device roster exceeds tenant capacity")
	}
	if len(roster) == 0 {
		return nil, nil
	}
	// Placement can coincide across tenants. Compare each row with the shared
	// roster's row for the same census user.
	canonical, err := devicefacts.NewRoster(world, min(devicefacts.MaxDevices, len(world.Users)))
	if err != nil {
		return nil, err
	}
	ordinals := make(map[string]int, len(world.Users))
	for i, user := range world.Users {
		ordinals[user.ID] = i
	}
	ids := make(map[string]bool, len(roster))
	users := make(map[string]bool, len(roster))
	rows := make([]device, 0, len(roster))
	for pos, binding := range roster {
		i, ok := ordinals[binding.UserID]
		if !ok || i >= len(canonical) || binding.SiteID != world.Users[i].SiteID {
			return nil, fmt.Errorf("intune device roster row %d does not match a tenant user and site", pos)
		}
		id := string(binding.IntuneID)
		if id == "" || common.CanonicalTenantID(id) != id || id == string(binding.EntraID) || id == string(binding.DefenderID) || binding.Name == "" {
			return nil, fmt.Errorf("intune device roster row %d lacks a distinct managed-device identity", pos)
		}
		if binding != canonical[i] {
			return nil, fmt.Errorf("intune device roster row %d does not match the admitted tenant roster", pos)
		}
		if ids[id] || users[binding.UserID] {
			return nil, fmt.Errorf("intune device roster row %d repeats a managed device or user", pos)
		}
		ids[id], users[binding.UserID] = true, true

		// Use the census ordinal, not the device ID or position in a selection.
		// Model a mainly Windows estate with a macOS minority and a small
		// staged rollout with encryption and compliance exceptions.
		user := world.Users[i]
		cohort := devicefacts.CohortAt(world.Seed, i)
		d := device{
			user: user, ordinal: i, id: id, name: binding.Name,
			serial: fmt.Sprintf("FICTIONAL-%06d", i+1),
			os:     "Windows", platform: "windows", version: "10.0.26100.3000", kind: "windowsRT",
			compliance: "compliant", encrypted: true,
			syncPhase: time.Duration(i%8) * time.Hour, eventPhase: rand.NewPCG(world.Seed, uint64(i)).Uint64(),
		}
		if !cohort.IsWindows() {
			d.os, d.platform, d.version, d.kind = "macOS", "macos", "15.6.1", "macMDM"
		}
		switch {
		case cohort < 2:
			d.compliance = "unknown"
		case cohort < 5:
			d.compliance, d.encrypted = "noncompliant", false
		case cohort < 7:
			d.compliance, d.encrypted = "inGracePeriod", false
		}
		// A small Windows exception cohort models signatures behind the update
		// schedule; a smaller subset has a historical quarantined detection.
		d.signatureOverdue = cohort == 7 || cohort == 8
		d.detected = cohort == 8
		rows = append(rows, d)
	}
	return rows, nil
}

func (d device) lastSync(at time.Time) time.Time {
	if d.compliance == "unknown" {
		return time.Time{} // enrolling and never checked in
	}
	return at.Add(-d.syncPhase).Truncate(8 * time.Hour).Add(d.syncPhase)
}

func (d device) staleness(at time.Time) string {
	if d.lastSync(at).IsZero() {
		return "unknown"
	}
	return "under_1d"
}

func (d device) graceExpiry() time.Time { return d.firstObserved.Add(48 * time.Hour) }

func (d device) complianceAt(at time.Time) string {
	if d.compliance == "inGracePeriod" && !at.Before(d.graceExpiry()) {
		return "noncompliant"
	}
	return d.compliance
}

func (d device) complianceBucket(at time.Time) string {
	if state := d.complianceAt(at); state != "inGracePeriod" {
		return state
	}
	return "in_grace_period"
}

func (d device) identity() map[string]any {
	return map[string]any{"device_id": d.id, "device_name": d.name, "upn": d.user.UPN}
}

func managedTwins(t *common.Tick, at time.Time, devices []device) {
	for _, d := range devices {
		state := d.complianceAt(at)
		attrs := map[string]any{
			"id": d.id, "device_name": d.name, "serial_number": d.serial, "user_principal_name": d.user.UPN,
			"operating_system": d.os, "os_version": d.version, "compliance_state": state,
			"is_encrypted": strconv.FormatBool(d.encrypted), "staleness_bucket": d.staleness(at),
			"manufacturer": manufacturer, "model": model,
		}
		if sync := d.lastSync(at); !sync.IsZero() {
			attrs["last_sync_date_time"] = sync.Format(time.RFC3339)
		}
		if state == "inGracePeriod" {
			attrs["compliance_grace_period_expiration"] = d.graceExpiry().Format(time.RFC3339)
		}
		body := fmt.Sprintf("managed device %s: compliance_state=%s operating_system=%s is_encrypted=%t", d.name, state, d.os, d.encrypted)
		t.Rows(1)
		t.Emitter.Log(common.TransportBlob, otlp.LogRecord{EventName: "intune.managed_device", Time: at, Severity: severity(!d.encrypted), Body: body, Attrs: attrs})
	}
}

func managedDevices(t *common.Tick, _ common.Transport, devices []device) {
	t.Rows(len(devices))
	var states, encrypted, versions, staleness, overview buckets
	for _, os := range []string{"android", "ios", "macos", "windows_mobile", "windows", "unknown", "android_dedicated", "android_device_admin", "android_fully_managed", "android_work_profile", "android_corporate_work_profile", "config_mgr"} {
		overview.add(0, os)
	}
	for _, d := range devices {
		states.add(1, d.complianceBucket(t.Now), d.platform)
		if d.encrypted {
			encrypted.add(1, d.platform)
		}
		versions.add(1, d.platform, d.version)
		staleness.add(1, d.staleness(t.Now))
		overview.add(1, d.platform)
	}
	states.emit(t, "intune.devices.count", "{device}", "compliance_state", "operating_system")
	encrypted.emit(t, "intune.devices.encrypted.count", "{device}", "operating_system")
	versions.emit(t, "intune.devices.os_version.count", "{device}", "operating_system", "os_version")
	staleness.emit(t, "intune.devices.sync_staleness_seconds", "{device}", "staleness_bucket")
	overview.emit(t, "intune.devices.overview.total", "{device}", "os")
	scalar(t, "intune.devices.overview.enrolled_device_count", "{device}", len(devices))
	scalar(t, "intune.devices.overview.mdm_enrolled_device_count", "{device}", len(devices))
	scalar(t, "intune.devices.overview.dual_enrolled_device_count", "{device}", 0) // no legacy EAS enrolment in this estate
}

// Each collector aggregates into its own small dimension tuple, then emits
// one metric and one point per distinct tuple, in deterministic order.
type buckets map[[3]string]int64

func (b *buckets) add(n int64, values ...string) {
	var key [3]string
	if len(values) > len(key) {
		panic("Intune gauge has more than three dimensions")
	}
	copy(key[:], values)
	if *b == nil {
		*b = make(buckets)
	}
	(*b)[key] += n
}

func (b buckets) emit(t *common.Tick, name, unit string, keys ...string) {
	if len(b) == 0 {
		return
	}
	m := otlp.Metric{Name: name, Unit: unit, Kind: otlp.MetricGauge}
	for _, tuple := range slices.SortedFunc(maps.Keys(b), func(a, b [3]string) int { return slices.Compare(a[:], b[:]) }) {
		attrs := make(map[string]any, len(keys))
		for i, key := range keys {
			attrs[key] = tuple[i]
		}
		m.Numbers = append(m.Numbers, otlp.NumberPoint{Attrs: attrs, Time: t.Now, Value: float64(b[tuple])})
	}
	t.Emitter.Metric(m)
}

func scalar(t *common.Tick, name, unit string, n int) {
	t.Emitter.Metric(otlp.Metric{Name: name, Unit: unit, Kind: otlp.MetricGauge, Numbers: []otlp.NumberPoint{{Time: t.Now, Value: float64(n)}}})
}

func severity(warn bool) otlp.Severity {
	if warn {
		return otlp.SeverityWarn
	}
	return otlp.SeverityInfo
}

func twin(t *common.Tick, transport common.Transport, name, body string, warn bool, attrs map[string]any) {
	t.Rows(1)
	t.Emitter.Log(transport, otlp.LogRecord{EventName: name, Body: body, Severity: severity(warn), Attrs: attrs})
}
