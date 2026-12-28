// SPDX-License-Identifier: AGPL-3.0-only

package entrarisk

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strconv"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// The pinned Graph window collectors use a 15-minute publication lag. The
// simulation handles the current poll window only; it does not replay backlog.
const publicationLag = 15 * time.Minute

func emitDetections(t *common.Tick, s schedule, boundary time.Time, interval time.Duration) {
	clock := common.Clock{Interval: interval, PublicationLag: publicationLag}
	start, end := clock.EventWindow(boundary)
	addresses := identity.New(t.World.Seed)
	for i := s.latest(start) + 1; i <= s.latest(end); i++ {
		u := userAt(t.World, i)
		const kind = "anonymizedIPAddress"
		t.EventRow(s.at(i))
		t.Emitter.Log(common.TransportGraph, otlp.LogRecord{
			EventName: "entra.risk_detection", Time: s.at(i), Severity: otlp.SeverityWarn,
			Body: fmt.Sprintf("risk detection %s (%s) for %s", kind, riskLevel, u.UPN),
			Attrs: map[string]any{
				"id": ledger.NewEventGUID(), "risk_event_type": kind, "risk_level": riskLevel,
				"risk_state": atRisk, "risk_detail": riskDetail, "detection_timing_type": "realtime",
				"source": "IdentityProtection", "activity": "signin", "token_issuer_type": "AzureAD",
				"ip_address": addresses.DocumentationIPv4(uint64(i)).String(),
				"user_id":    u.ID, "user_display_name": u.DisplayName, "user_principal_name": u.UPN,
			},
		})
	}
}

// Each fictional alert relates to one incident. Their poll windows differ, so
// keep the case ID until both collectors have had a chance to observe the
// source record, independent of poll ordering.
type caseIDs map[time.Time]string

func (ids caseIDs) emit(t *common.Tick, s schedule, boundary time.Time, c common.Collector) {
	for created := range ids {
		if boundary.Sub(created) > time.Hour {
			delete(ids, created)
		}
	}
	incident := c.Name == "entra.security_incidents"
	var offset time.Duration
	if incident {
		offset = 2 * time.Minute // the case's first review follows alert creation
	}
	clock := common.Clock{Interval: c.Interval, PublicationLag: publicationLag}
	start, end := clock.EventWindow(boundary)
	for i := s.latest(start.Add(-offset)) + 1; i <= s.latest(end.Add(-offset)); i++ {
		// Only a subset of findings merit a linked alert and incident. One in
		// four is a modelling assumption, not a calibrated escalation rate.
		if i%4 != 0 {
			continue
		}
		created := s.at(i)
		id, exists := ids[created]
		if !exists {
			// Derive the case's positive decimal source ID from one fresh
			// ledger event identity, then reuse it across both collectors.
			seed := sha256.Sum256([]byte(ledger.NewEventGUID()))
			id = strconv.FormatUint(1+binary.BigEndian.Uint64(seed[:8])%(1<<63-1), 10)
			ids[created] = id
		}
		if incident {
			t.EventRow(created.Add(offset))
			t.Emitter.Log(c.Transport, securityIncident(id, created, created.Add(offset)))
		} else {
			t.EventRow(created)
			t.Emitter.Log(c.Transport, securityAlert(id, created))
		}
	}
}

func securityAlert(incidentID string, created time.Time) otlp.LogRecord {
	const title, severity, status, source = "Sign-in flagged for review", "medium", "new", "identityProtection"
	return otlp.LogRecord{
		EventName: "entra.security_alert", Time: created, Severity: otlp.SeverityWarn,
		Body: fmt.Sprintf("%s [%s/%s]: %s", title, severity, status, source),
		Attrs: map[string]any{
			"id": ledger.NewEventGUID(), "provider_alert_id": ledger.NewEventGUID(), "incident_id": incidentID,
			"title": title, "severity": severity, "status": status, "service_source": source,
		},
	}
}

func securityIncident(id string, created, updated time.Time) otlp.LogRecord {
	const title, severity, status = "Sign-in review", "medium", "active"
	return otlp.LogRecord{
		EventName: "entra.security_incident", Time: updated, Severity: otlp.SeverityWarn,
		Body: fmt.Sprintf("%s [%s/%s]", title, severity, status),
		Attrs: map[string]any{
			"id": id, "display_name": title, "severity": severity, "status": status,
			"created_time": created.Format(time.RFC3339), "last_update_time": updated.Format(time.RFC3339),
			"classification": "unknown", "determination": "unknown",
		},
	}
}
