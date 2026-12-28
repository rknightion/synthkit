// SPDX-License-Identifier: AGPL-3.0-only

package entrarisk

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	confirmed             = "confirmedCompromised"
	principalConfirmation = "adminConfirmedServicePrincipalCompromised"
	agentConfirmation     = "adminConfirmedAgentCompromised"
)

func emitSubjects(t *common.Tick, inventory *directoryfacts.ApplicationInventory, boundary time.Time, c common.Collector) {
	switch c.Name {
	case "entra.risk", "entra.service_principal_risk_detections":
		n := len(inventory.Applications)
		if n == 0 {
			return
		}
		s := scheduleFor(t.World.Seed, n)
		if c.Name == "entra.risk" {
			emitSubjectSnapshot(t, s, n, boundary, "entra.risky_service_principals.total", "{service_principal}",
				"Current count of risky Entra service principals, by risk level and risk state.",
				func(slot int, found time.Time) otlp.LogRecord {
					return principalTwin(inventory.Applications[slot].Principal, found, boundary)
				})
		} else {
			for i, found := range subjectWindow(s, boundary, c.Interval) {
				p := inventory.Applications[subjectSlot(i, n)].Principal
				t.EventRow(found)
				t.Emitter.Log(c.Transport, principalDetection(p, found, i%2 == 0))
			}
		}
	case "entra.risky_agents", "entra.agent_risk_detections":
		n := len(inventory.Agents)
		if n == 0 {
			return
		}
		s := scheduleFor(t.World.Seed, n)
		if c.Name == "entra.risky_agents" {
			emitSubjectSnapshot(t, s, n, boundary, "entra.risky_agents.total", "{agent}",
				"Current count of risky Entra agent identities, by risk level and risk state.",
				func(slot int, found time.Time) otlp.LogRecord { return agentTwin(inventory.Agents[slot], found) })
		} else {
			for i, found := range subjectWindow(s, boundary, c.Interval) {
				t.EventRow(found)
				t.Emitter.Log(c.Transport, agentDetection(inventory.Agents[subjectSlot(i, n)], found))
			}
		}
	}
}

func subjectWindow(s schedule, boundary time.Time, interval time.Duration) func(func(int64, time.Time) bool) {
	clock := common.Clock{Interval: interval, PublicationLag: publicationLag}
	start, end := clock.EventWindow(boundary)
	return func(yield func(int64, time.Time) bool) {
		for i := s.latest(start) + 1; i <= s.latest(end); i++ {
			if !yield(i, s.at(i)) {
				return
			}
		}
	}
}

func emitSubjectSnapshot(t *common.Tick, s schedule, n int, boundary time.Time, name, unit, description string, twin func(int, time.Time) otlp.LogRecord) {
	type bucket struct{ level, state string }
	counts := map[bucket]int{}
	last := s.latest(boundary)
	for offset := range n {
		i := last - int64(offset)
		found := s.at(i)
		if boundary.Sub(found) >= 7*day {
			break
		}
		row := twin(subjectSlot(i, n), found)
		counts[bucket{row.Attrs["risk_level"].(string), row.Attrs["risk_state"].(string)}]++
		t.Rows(1)
		t.Emitter.Log(common.TransportGraph, row)
	}
	var points []otlp.NumberPoint
	for key, count := range counts {
		points = append(points, otlp.NumberPoint{
			Attrs: map[string]any{"risk_level": key.level, "risk_state": key.state}, Time: t.Now, Value: float64(count),
		})
	}
	if len(points) > 0 {
		slices.SortFunc(points, func(a, b otlp.NumberPoint) int {
			return cmp.Or(cmp.Compare(a.Attrs["risk_level"].(string), b.Attrs["risk_level"].(string)),
				cmp.Compare(a.Attrs["risk_state"].(string), b.Attrs["risk_state"].(string)))
		})
		t.Emitter.Metric(otlp.Metric{Name: name, Unit: unit, Description: description, Kind: otlp.MetricGauge, Numbers: points})
	}
}

func principalTwin(p directoryfacts.ServicePrincipal, found, boundary time.Time) otlp.LogRecord {
	level, state, updated, severity := "high", confirmed, found, otlp.SeverityWarn
	// Model a reviewed finding, not the action used to remediate it. The
	// snapshot can reflect a later outcome than the original detection record.
	if boundary.Sub(found) >= day {
		level, state, updated, severity = "low", "remediated", found.Add(day), otlp.SeverityInfo
	}
	return otlp.LogRecord{
		EventName: "entra.risky_service_principal", Severity: severity,
		Body: fmt.Sprintf("risky service principal %s: risk_level=%s risk_state=%s", p.DisplayName, level, state),
		Attrs: map[string]any{
			"id": string(p.ObjectID), "app_id": string(p.AppID), "display_name": p.DisplayName,
			"service_principal_type": "Application", "risk_level": level, "risk_state": state,
			"risk_detail": principalConfirmation, "risk_last_updated": updated.Format(time.RFC3339),
		},
	}
}

func agentTwin(a directoryfacts.Agent, found time.Time) otlp.LogRecord {
	return otlp.LogRecord{
		EventName: "entra.risky_agent", Severity: otlp.SeverityWarn,
		Body: fmt.Sprintf("risky agent %s: risk_level=high risk_state=%s", a.DisplayName, confirmed),
		Attrs: map[string]any{
			"id": string(a.ID), "agent_display_name": a.DisplayName, "identity_type": "agentIdentity",
			"risk_level": "high", "risk_state": confirmed, "risk_detail": agentConfirmation,
			"risk_last_updated": found.Format(time.RFC3339), "is_enabled": true, "is_deleted": false, "is_processing": false,
		},
	}
}

func principalDetection(p directoryfacts.ServicePrincipal, found time.Time, enriched bool) otlp.LogRecord {
	attrs := map[string]any{
		"id": ledger.NewEventGUID(), "service_principal_id": string(p.ObjectID), "activity": "servicePrincipal",
		"risk_event_type": principalConfirmation, "risk_level": "high", "risk_state": confirmed,
		"risk_detail": principalConfirmation, "token_issuer_type": "AzureAD",
	}
	who := string(p.ObjectID)
	// The pinned early observation is sparse even though the directory knows
	// the app and name. Only the enriched source shape carries those fields.
	if enriched {
		attrs["app_id"], attrs["service_principal_name"] = string(p.AppID), p.DisplayName
		attrs["source"], attrs["detection_timing_type"] = "IdentityProtection", "offline"
		who = p.DisplayName
	}
	return otlp.LogRecord{
		EventName: "entra.service_principal_risk_detection", Time: found, Severity: otlp.SeverityError,
		Body: fmt.Sprintf("service principal risk detection %s (high) for %s", principalConfirmation, who), Attrs: attrs,
	}
}

func agentDetection(a directoryfacts.Agent, found time.Time) otlp.LogRecord {
	return otlp.LogRecord{
		EventName: "entra.agent_risk_detection", Time: found, Severity: otlp.SeverityError,
		Body: fmt.Sprintf("agent risk detection %s (high) for %s", agentConfirmation, a.DisplayName),
		Attrs: map[string]any{
			"id": ledger.NewEventGUID(), "agent_id": string(a.ID), "agent_display_name": a.DisplayName,
			"identity_type": "agentIdentity", "risk_event_type": agentConfirmation, "risk_level": "high",
			"risk_state": confirmed, "risk_detail": agentConfirmation, "source": "IdentityProtection", "detection_timing_type": "offline",
		},
	}
}
