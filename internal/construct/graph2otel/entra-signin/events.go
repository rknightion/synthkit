// SPDX-License-Identifier: AGPL-3.0-only

package entrasignin

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func (s *streams) record(tick *common.Tick, rng *rand.Rand, src source, office office, user common.User, at time.Time) {
	transport, kind := src.Transport, src.kind
	var rec otlp.LogRecord
	switch kind {
	case interactive, nonInteractive, servicePrincipal, managedIdentity, platformPrincipal:
		event := s.signIn(rng, kind, office, user, at)
		rec = event.log()
		if transport == common.TransportBlob && recent(tick.Now, at) && tick.AreaMode != common.AreaMuted {
			s.metrics.signins.add(event.labels, at)
			if tick.Handoffs != nil {
				c := &s.metrics.signins
				if c.updated == nil {
					c.updated = make(map[int]string)
				}
				c.updated[c.index[event.labels]] = src.Name
			}
		}
	case directoryAudit:
		rec = s.audit(user, at)
	case provisioning:
		rec = s.provision(user, at)
	case networkAccess:
		rec = s.traffic(rng, office, user, at)
	case graphNotifications:
		rec = s.notification(rng, user, at)
	case graphActivity:
		event := s.activity(rng, s.domain, office, user, at)
		rec = event.log()
		if recent(tick.Now, at) && tick.AreaMode != common.AreaMuted {
			s.metrics.observe(event)
		}
	}
	tick.Emitter.Log(transport, rec)
}

// The pinned blob derivers only count records within the default 20m
// recency window. Stale records are still logs with their original time.
func recent(now, at time.Time) bool { return now.Sub(at) <= 20*time.Minute }

type signInRecord struct {
	id, correlation, ip, country string
	eventTypes                   []string
	actor, resource              principal
	user                         common.User
	at                           time.Time
	labels                       signInLabels
	status                       int64
	failureReason                string
}

func (s *streams) signIn(rng *rand.Rand, kind stream, office office, user common.User, at time.Time) signInRecord {
	rec := signInRecord{
		id: ledger.NewEventGUID(), correlation: ledger.NewEventGUID(), at: at,
		ip: office.ip, country: office.site.Country, resource: s.directory,
		labels: signInLabels{result: "success", ca: "notApplied", risk: "none", client: "Unknown"},
	}
	var eventType string
	switch kind {
	case interactive, nonInteractive:
		rec.actor, rec.user, rec.labels.client = s.browser, user, "Browser"
		eventType = "interactiveUser"
		if kind == nonInteractive {
			eventType = "nonInteractiveUser"
		}
		rec.labels.ca = "success"
		// An occasional ordinary user authentication error. This models the
		// resulting record only, not a login attempt or its input.
		if rng.IntN(100) < 2 {
			rec.status, rec.failureReason = 50126, "Invalid credentials"
			rec.labels.ca, rec.labels.result = "notApplied", "failure"
		}
	case servicePrincipal:
		rec.actor, eventType = s.worker, "servicePrincipal"
	case managedIdentity:
		rec.actor, eventType = s.managed, "managedIdentity"
	case platformPrincipal:
		rec.actor, eventType = s.platform, "servicePrincipal"
	}
	if eventType != "" {
		rec.eventTypes = []string{eventType}
	}
	return rec
}

func (r signInRecord) log() otlp.LogRecord {
	attrs := map[string]any{
		"id": r.id, "correlation_id": r.correlation, "app_id": r.actor.appID,
		"app_display_name": r.actor.name, "resource_id": r.resource.objectID,
		"resource_display_name": r.resource.name, "ip_address": r.ip,
		"location_country_or_region": r.country, "client_app_used": r.labels.client,
		"conditional_access_status": r.labels.ca, "risk_level_during_sign_in": r.labels.risk,
		"risk_state": "none", "status_error_code": r.status,
	}
	setLogList(attrs, "sign_in_event_types", r.eventTypes)
	who := r.actor.name
	if r.user.ID != "" {
		attrs["user_id"], attrs["user_principal_name"] = r.user.ID, r.user.UPN
		who = r.user.UPN
	} else {
		attrs["service_principal_id"], attrs["service_principal_name"] = r.actor.objectID, r.actor.name
	}
	severity, result := otlp.SeverityInfo, "success"
	if r.status != 0 {
		attrs["status_failure_reason"] = r.failureReason
		severity, result = otlp.SeverityWarn, fmt.Sprintf("failure (%d)", r.status)
	}
	return eventLog("entra.signin", fmt.Sprintf("sign-in by %s to %s: %s", who, r.actor.name, result), severity, r.at, attrs)
}

type activityRecord struct {
	request, operation, clientRequest, correlation, signInActivity string
	method, path, template, version, domain, ip, country           string
	actor                                                          principal
	user                                                           common.User
	at, issuedAt                                                   time.Time
	status, duration, bytes                                        int64
	replay                                                         bool
	roles, scopes, wids                                            []string
}

func (s *streams) activity(rng *rand.Rand, domain string, office office, user common.User, at time.Time) activityRecord {
	rec := activityRecord{
		request: ledger.NewEventGUID(), operation: ledger.NewEventGUID(), clientRequest: ledger.NewEventGUID(),
		correlation: ledger.NewEventGUID(), signInActivity: activityID(),
		method: "GET", path: "/v1.0/users", template: "/v1.0/users", version: "v1.0", actor: s.worker,
		domain: domain, ip: office.ip, country: office.site.Country, at: at,
		issuedAt: at.Add(-time.Duration(1+rng.IntN(45)) * time.Minute),
		status:   200, duration: 15 + rng.Int64N(110), bytes: 1250 + rng.Int64N(16_000),
		wids: []string{s.directoryRole},
	}
	if user.ID == "" {
		rec.roles = []string{"User.Read.All"}
	} else {
		rec.scopes = []string{"User.Read"}
		rec.user, rec.actor = user, s.browser
		rec.path, rec.template = "/v1.0/users/"+user.ID, "/v1.0/users/{id}"
		rec.bytes = 256 + rng.Int64N(1944)
		if rng.IntN(4) == 0 {
			rec.method, rec.version = "POST", "beta"
			rec.path = "/beta/users/" + user.ID + "/informationProtection/batchClassifyAndEvaluate"
			rec.template = "/beta/users/{id}/informationProtection/batchClassifyAndEvaluate"
			rec.duration += 35 + rng.Int64N(210)
		}
	}
	// A small unsuccessful tail, using observed status classes; none of
	// these records represents an actual request to a product API.
	switch rng.IntN(100) {
	case 0:
		rec.status, rec.bytes = 500, 256
		rec.duration += 250 + rng.Int64N(400)
	case 1, 2:
		rec.status, rec.bytes = 403, 128
	}
	return rec
}

func activityID() string {
	guid, _ := hex.DecodeString(strings.ReplaceAll(ledger.NewEventGUID(), "-", ""))
	return base64.RawURLEncoding.EncodeToString(guid)
}

func (r activityRecord) identityType() string {
	if r.user.ID != "" {
		return "user"
	}
	return "app"
}

func (r activityRecord) log() otlp.LogRecord {
	attrs := map[string]any{
		"request_id": r.request, "operation_id": r.operation, "client_request_id": r.clientRequest,
		"correlation_id": r.correlation, "sign_in_activity_id": r.signInActivity,
		"request_method": r.method, "request_uri": "https://graph." + r.domain + r.path,
		"api_version": r.version, "user_agent": "ExampleSync/1.0", "response_status_code": r.status,
		"duration_ms": r.duration, "response_size_bytes": r.bytes, "app_id": r.actor.appID,
		"identity_type": r.identityType(), "identity_provider": "https://identity." + r.domain + "/",
		"token_issued_at": r.issuedAt.UTC().Format(time.RFC3339Nano), "caller_ip_address": r.ip,
		"location": r.country, "is_replay": r.replay,
	}
	if r.user.ID == "" {
		attrs["service_principal_id"] = r.actor.objectID
	} else {
		attrs["user_id"], attrs["user_principal_object_id"] = r.user.ID, r.user.ID
	}
	setLogList(attrs, "roles", r.roles)
	setLogList(attrs, "scopes", r.scopes)
	setLogList(attrs, "wids", r.wids)
	return eventLog("entra.graph_activity", fmt.Sprintf("%s %s -> %d (%dms)", r.method, r.path, r.status, r.duration), httpSeverity(r.status), r.at, attrs)
}

// The pinned Graph2otel logKV joins mapped lists into one OTLP string.
func setLogList(attrs map[string]any, name string, values []string) {
	if len(values) > 0 {
		attrs[name] = strings.Join(values, ",")
	}
}

func eventLog(name, body string, severity otlp.Severity, at time.Time, attrs map[string]any) otlp.LogRecord {
	return otlp.LogRecord{EventName: name, Body: body, Severity: severity, Time: at, Attrs: attrs}
}

func httpSeverity(status int64) otlp.Severity {
	switch {
	case status >= 500:
		return otlp.SeverityError
	case status >= 400:
		return otlp.SeverityWarn
	default:
		return otlp.SeverityInfo
	}
}
