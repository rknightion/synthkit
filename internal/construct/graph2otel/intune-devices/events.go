// SPDX-License-Identifier: AGPL-3.0-only

package intunedevices

import (
	"fmt"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	blobInterval       = 15 * time.Minute
	enrollmentLag      = 15 * time.Minute
	enrollmentInterval = 20 * time.Minute
	// Synthetic publication allowance for the two blob sources. Graph
	// enrolment below instead uses the pinned endpoint's 15-minute lag.
	blobPublicationLag = 5 * time.Minute
)

func inventoryProjector() func(*common.Tick, common.Transport, []device) {
	var last time.Time
	return func(t *common.Tick, _ common.Transport, devices []device) {
		// The reader checks every 15 minutes; unchanged source batches are
		// not new records. Model one inventory publication per hour.
		source := t.Now.Truncate(time.Hour).Add(-blobPublicationLag)
		if source.After(last) {
			managedTwins(t, source, devices)
			last = source
		}
	}
}

func enrollmentEvents(t *common.Tick, transport common.Transport, devices []device) {
	clock := common.Clock{Interval: enrollmentInterval, PublicationLag: enrollmentLag}
	from, _ := clock.EventWindow(t.Now.Truncate(clock.Interval))
	// In a steady office fleet, one pre-enrolment authentication failure
	// per three workstation-years represents occasional failed onboarding
	// or refresh attempts, not a full device rollout every poll.
	const period = 1080 * 24 * time.Hour
	for _, d := range devices {
		if d.os != "Windows" || !eventInWindow(d.eventPhase, from, clock.Interval, period) {
			continue
		}
		at := withinWindow(d.eventPhase, from, clock.Interval)
		t.EventRow(at)
		t.Emitter.Log(transport, otlp.LogRecord{
			EventName: "intune.enrollment_event", Severity: otlp.SeverityWarn,
			Time: at,
			Body: "enrollment failure: authentication (windowsAzureADJoin, Windows)",
			Attrs: map[string]any{
				"id": ledger.NewEventGUID(), "correlation_id": ledger.NewEventGUID(), "user_id": d.user.ID,
				"failure_category": "authentication", "enrollment_type": "windowsAzureADJoin", "operating_system": d.os,
				"failure_reason": "Invalid credentials",
				// Authentication failed before the source reported a managed-device ID or OS build.
			},
		})
	}
}

func complianceAlerts(t *common.Tick, transport common.Transport, devices []device) {
	clock := common.Clock{Interval: blobInterval, PublicationLag: blobPublicationLag}
	from, _ := clock.EventWindow(t.Now.Truncate(clock.Interval))
	// A failed encryption re-evaluation can alert again on a later policy
	// cycle, but the steady failing cohort is not a new alert on every poll.
	const period = 30 * 24 * time.Hour
	for _, d := range devices {
		if !eventInWindow(d.eventPhase, from, clock.Interval, period) {
			continue
		}
		at := withinWindow(d.eventPhase, from, clock.Interval)
		if d.complianceAt(at) != "noncompliant" {
			continue
		}
		const alertType = "Managed Device Not Compliant"
		const description = "The workstation encryption rule evaluated as not compliant"
		user, domain, _ := strings.Cut(d.user.UPN, "@")
		t.Rows(1)
		t.Emitter.Log(transport, otlp.LogRecord{
			EventName: "intune.compliance_alert", Severity: otlp.SeverityWarn, Time: at,
			Body: fmt.Sprintf("%s: %s - %s", alertType, d.name, description),
			Attrs: map[string]any{
				"device_id": d.id, "device_name": d.name, "device_host_name": d.name, "operating_system": d.os,
				"intune_account_id": t.World.TenantID, "intune_user_id": d.user.ID, "user_display_name": d.user.DisplayName,
				"user_name": user, "upn_suffix": domain, "alert_type": alertType, "description": description,
				"alert_display_name":       fmt.Sprintf("Managed Device %s is not Compliant", d.name),
				"operational_log_category": "DeviceCompliance",
			},
		})
	}
}

func eventInWindow(phase uint64, from time.Time, interval, period time.Duration) bool {
	return from.Sub(from.Truncate(period))/interval == time.Duration(phase%uint64(period/interval))
}

func withinWindow(phase uint64, from time.Time, interval time.Duration) time.Time {
	// Whole seconds, strictly inside the source window (from, to].
	return from.Add((1 + time.Duration(phase>>32)%time.Duration(interval/time.Second)) * time.Second)
}
