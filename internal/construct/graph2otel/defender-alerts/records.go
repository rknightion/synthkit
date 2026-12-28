// SPDX-License-Identifier: AGPL-3.0-only

package defenderalerts

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"maps"
	"math/rand/v2"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	provider       = "AzureActiveDirectory"
	application    = "Fictional Workspace"
	applicationID  = float64(900001) // Synthetic catalogue slot, shared by findings and activity.
	isp            = "none specified"
	category       = "InitialAccess"
	categoryList   = `["InitialAccess"]`
	alertSource    = "AAD Identity Protection"
	behaviorSource = "Microsoft Cloud App Security"
)

func pollRandom(seed uint64, end time.Time, site, stream string) *rand.Rand {
	h := fnv.New64a()
	_, _ = h.Write([]byte(site + "\x00" + stream))
	return rand.New(rand.NewPCG(seed^h.Sum64(), uint64(end.Unix())))
}

func logRecord(tick *common.Tick, name string, at time.Time, severity otlp.Severity, body string, attrs map[string]any) {
	tick.Source(name)
	tick.Rows(1)
	tick.Emitter.Log(common.TransportBlob, otlp.LogRecord{
		EventName: name, Time: at, Severity: severity, Body: body, Attrs: attrs,
	})
}

func with(attrs map[string]any, extra map[string]any) map[string]any {
	out := maps.Clone(attrs)
	maps.Copy(out, extra)
	return out
}

func account(user common.User) map[string]any {
	name, domain, _ := strings.Cut(user.UPN, "@")
	return map[string]any{
		"account_name": name, "account_domain": domain, "account_upn": user.UPN,
		"account_object_id": user.ID, "account_display_name": user.DisplayName,
	}
}

func writeIdentity(tick *common.Tick, user common.User, at, created time.Time, flagged bool) {
	const criticality = 4 // Ordinary cloud user profile, numeric as in the pinned mapper.
	a := with(account(user), map[string]any{
		"report_id": ledger.NewEventGUID(), "identity_id": "User_" + tick.World.TenantID + "_" + user.ID,
		"created_date_time": created.Format(time.RFC3339), "cloud_sid": cloudSID(user.ID),
		"source_provider": provider, "source_providers": provider, "risk_level": "None",
		"identity_environment": "Cloud", "type": "User", "is_account_enabled": "true", "criticality_level": float64(criticality),
	})
	if flagged {
		a["risk_level"] = "High"
		a["change_source"] = "EntraRiskChanged"
		a["risk_level_details"] = "Admin confirmed user compromised"
	}
	logRecord(tick, identityInfo, at, otlp.SeverityInfo,
		fmt.Sprintf("%s (%s): criticality=%d", user.DisplayName, user.UPN, criticality), a)
}

// The tenant world supplies a canonical GUID. Cloud SIDs express its Windows
// mixed-endian layout as four unsigned 32-bit subauthorities.
func cloudSID(id string) string {
	b, _ := hex.DecodeString(strings.ReplaceAll(id, "-", ""))
	return fmt.Sprintf("S-1-12-1-%d-%d-%d-%d", binary.BigEndian.Uint32(b),
		uint32(binary.BigEndian.Uint16(b[6:8]))<<16|uint32(binary.BigEndian.Uint16(b[4:6])),
		binary.LittleEndian.Uint32(b[8:12]), binary.LittleEndian.Uint32(b[12:16]))
}

func writeAlert(tick *common.Tick, user common.User, site common.Site, at time.Time, ip string, rank int) {
	// Most findings warrant review, not an error-level investigation.
	level, severity := "Low", otlp.SeverityWarn
	if rank == 0 {
		level, severity = "High", otlp.SeverityError
	} else if rank < 6 {
		level = "Medium"
	}
	const title = "Unusual account activity"
	base := map[string]any{
		"alert_id": ledger.NewEventGUID(), "detection_source": alertSource, "service_source": alertSource,
		"severity": level, "title": title,
	}
	logRecord(tick, alertInfo, at, severity, level+" ["+category+"] "+title,
		with(base, map[string]any{"category": category}))

	writeEvidence := func(kind, role string, attrs map[string]any) {
		attrs["entity_type"], attrs["evidence_role"], attrs["categories"] = kind, role, categoryList
		logRecord(tick, alertEvidence, at, severity, fmt.Sprintf("%s evidence (%s/%s): %s", title, kind, role, alertSource), with(base, attrs))
	}
	name, domain, _ := strings.Cut(user.UPN, "@")
	writeEvidence("User", "Impacted", map[string]any{
		"account_upn": user.UPN, "account_name": name, "account_domain": domain, "account_object_id": user.ID,
		"additional_fields": jsonString(map[string]any{"Type": "account", "Name": name, "Role": 0}),
	})
	const region, asn = "Example Region", 64496 // RFC 5398 documentation ASN.
	writeEvidence("Ip", "Related", map[string]any{
		"remote_ip": ip, "geo_country": site.Country, "geo_state": region, "geo_city": site.Name, "geo_asn": float64(asn),
		"additional_fields": jsonString(map[string]any{"Address": ip, "Type": "ip", "Role": 1,
			"Location": map[string]any{"CountryCode": site.Country, "State": region, "City": site.Name, "Asn": asn}}),
	})
}

func writeBehavior(tick *common.Tick, user common.User, at time.Time) {
	const action = "ImpossibleTravelActivity"
	const description = "Unusual sign-in locations observed for a fictional account"
	base := map[string]any{
		"behavior_id": ledger.NewEventGUID(), "action_type": action, "categories": categoryList,
		"service_source": behaviorSource, "detection_source": "Cloud App Security", "data_sources": `["Microsoft Cloud App Security"]`,
	}
	logRecord(tick, behavior, at, otlp.SeverityInfo, action+": "+description, with(base, map[string]any{
		"account_upn": user.UPN, "account_object_id": user.ID, "description": description, "attack_techniques": `[]`,
		"start_time": at.Add(-time.Hour).UTC().Format(time.RFC3339Nano), "end_time": at.UTC().Format(time.RFC3339Nano),
		"additional_fields": `{}`,
	}))
	writeEntity := func(kind string, attrs map[string]any) {
		attrs["entity_type"], attrs["entity_role"] = kind, "Impacted"
		logRecord(tick, behaviorEntity, at, otlp.SeverityInfo, action+" entity "+kind+" (Impacted)", with(base, attrs))
	}
	name, domain, _ := strings.Cut(user.UPN, "@")
	writeEntity("User", map[string]any{
		"account_upn": user.UPN, "account_name": name, "account_domain": domain, "account_object_id": user.ID,
		"additional_fields": jsonString(map[string]any{"Type": "account", "Name": name, "Role": 0}),
	})
	writeEntity("CloudApplication", map[string]any{
		"application": application, "application_id": applicationID,
		"additional_fields": jsonString(map[string]any{"Type": "cloud-application", "AppId": applicationID, "Name": application, "Role": 0}),
	})
}

func writeLogon(tick *common.Tick, user common.User, site common.Site, at time.Time, ip string) {
	const action, kind = "LogonSuccess", "Login:reprocess"
	logRecord(tick, identityLogon, at, otlp.SeverityInfo, action+" "+kind+" for "+user.UPN, with(account(user), map[string]any{
		"action_type": action, "logon_type": kind, "application": application, "device_type": "Desktop", "os_platform": "OS X",
		"ip_address": ip, "location": site.Country, "isp": isp, "report_id": ledger.NewEventGUID(),
		"additional_fields":  jsonString(map[string]any{"ARG.CLOUD_SERVICE": application, "ACTOR.ENTITY_USER": user.DisplayName}),
		"last_seen_for_user": `{"ActionType":0,"Application":0,"IPAddress":0}`,
	}))
}

func writeCloudApp(tick *common.Tick, user common.User, site common.Site, at time.Time, ip string) {
	const action, kind = "activity", "Basic"
	a := map[string]any{
		"action_type": action, "activity_type": kind, "application": application, "application_id": applicationID, "app_instance_id": float64(0),
		"account_id": user.ID, "account_object_id": user.ID, "account_display_name": user.DisplayName, "account_type": "Regular",
		"ip_address": ip, "country_code": site.Country, "city": site.Name, "isp": isp, "ip_category": "Cloud provider", "ip_tags": "Fictional Cloud",
		"is_admin_operation": "false", "is_anonymous_proxy": "false", "is_external_user": "false", "is_impersonated": "false",
		"audit_source": "Defender for Cloud Apps app connector", "report_id": ledger.NewEventGUID(),
		"activity_objects":  jsonString([]map[string]any{{"Type": "User", "Role": "Actor", "Name": user.DisplayName, "Id": user.ID, "ApplicationId": applicationID, "ApplicationInstance": 0}}),
		"additional_fields": `{"IsSatelliteProvider":false}`, "last_seen_for_user": `{"ActionType":0,"Application":0,"IPAddress":0}`,
		"raw_event_data": jsonString(map[string]any{"actor": map[string]any{"email": user.UPN}, "events": []map[string]string{{"name": action}}, "ipAddress": ip}),
	}
	// The pinned body interpolates an empty object name when that column is absent.
	logRecord(tick, cloudAppEvent, at, otlp.SeverityInfo, action+"/"+kind+" on  by "+user.DisplayName, a)
}

const emailWorkload = "Email"

// WriteURLObservation projects a passive source observation without asserting a
// destination or verdict. Pass an episode only if this observation explicitly
// belongs to it; selecting the same mailbox does not establish that relationship.
func WriteURLObservation(tick *common.Tick, user common.User, at time.Time, ip, workload string, episode *messagefacts.Episode) {
	attrs := map[string]any{
		"account_upn": user.UPN, "ip_address": ip, "report_id": ledger.NewEventGUID(),
	}
	if workload != "" {
		attrs["workload"] = workload
	}
	if workload == emailWorkload && episode != nil {
		member := messagefacts.Member{TenantID: tick.World.TenantID, UserID: user.ID}
		if delivery, ok := episode.Delivery(member); ok && delivery.Recipient.Address == user.UPN {
			attrs["network_message_id"] = string(episode.NetworkID())
		}
	}
	// The pinned mapper interpolates empty strings for absent ActionType and Url.
	logRecord(tick, urlClickEvent, at, otlp.SeverityInfo, "  by "+user.UPN, attrs)
}

// Only literals and JSON-compatible fixture values reach these opaque fields.
func jsonString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// writeMailClick models a separate fictional mail delivery per click. The pinned
// urlclickevents test has matching SourceId and NetworkMessageId for Email.
// No other family is assumed to have observed this delivery.
func writeMailClick(tick *common.Tick, user common.User, at time.Time, ip string) {
	const destination = "https://portal.example.org/news"
	message := ledger.NewEventGUID()
	logRecord(tick, urlClickEvent, at, otlp.SeverityInfo, "ClickAllowed "+destination+" by "+user.UPN, map[string]any{
		"account_upn": user.UPN, "action_type": "ClickAllowed", "app_name": "Mail", "app_version": "0.0.0000",
		"ip_address": ip, "is_clicked_through": "false", "network_message_id": message, "report_id": ledger.NewEventGUID(),
		"source_id": message, "url": destination, "url_chain": jsonString([]string{destination}), "workload": emailWorkload,
	})
}
