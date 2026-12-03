// SPDX-License-Identifier: AGPL-3.0-only

package teamspstn

import (
	"time"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// ReportRows separates usage from routing. Neither population is an extra call.
type ReportRows struct {
	PSTN          []PSTNRecord
	DirectRouting []DirectRoutingRecord
}

// PSTNRecord is a Calling Plan or Operator Connect usage row.
type PSTNRecord struct {
	reportTimes
	log  otlp.LogRecord
	dims usageDimensions
	secs float64
}

// DirectRoutingRecord is one attempt, successful or not, with its own row and correlation IDs.
type DirectRoutingRecord struct {
	reportTimes
	log  otlp.LogRecord
	dims routingDimensions
}

type reportTimes struct{ start, end time.Time }

// SourceTime is the connected start, or the invite time for a failed attempt.
func (r reportTimes) SourceTime() time.Time { return r.start }

// ReadyAt is the call end or attempt failure time, not the eventual collection time.
func (r reportTimes) ReadyAt() time.Time { return r.end }

// SelectReports projects newly announced shared calls. It does not read versions,
// allocate identities or decide which rows a report window would accept.
func SelectReports(batch *callfacts.Batch) ReportRows {
	var rows ReportRows
	for _, c := range batch.Calls {
		if c == nil || c.Phone == nil || c.Phone.ReportID == "" || c.Start.IsZero() || c.End.Before(c.Start) {
			continue
		}
		switch c.Phone.Route {
		case callfacts.CallingPlan, callfacts.OperatorConnect:
			rows.PSTN = append(rows.PSTN, usageRow(c))
		case callfacts.DirectRouting:
			if c.Phone.RoutingResult != nil {
				rows.DirectRouting = append(rows.DirectRouting, directRow(c))
			}
		}
	}
	return rows
}

// Source: pinned graph2otel 752c2ae, internal/collectors/teams/pstncalls/pstn.go
// and directroutingcalls/direct.go. Optional fields without typed evidence stay absent:
// route and number role do not establish a licence, elapsed seconds are not duration
// provenance, and a SIP code is not a call-end sub-reason.
func usageRow(c *callfacts.Call) PSTNRecord {
	p := c.Phone
	attrs := phoneAttrs(p)
	kind, inventory := "user", "Subscriber"
	if p.IsServiceNumber {
		kind, inventory = "ucap", "Service"
	}
	direction := "out"
	if p.Inbound {
		direction = "in"
	}
	dims := usageDimensions{kind + "_" + direction, string(p.Route)}
	attrs["call_type"] = dims.kind
	attrs["inventory_type"] = inventory
	attrs["connectivity_type"] = dims.connectivity
	putTime(attrs, "start_time", c.Start)
	putTime(attrs, "end_time", c.End)
	putString(attrs, "call_id", c.ID)
	seconds := c.End.Sub(c.Start).Seconds()
	attrs["duration_seconds"] = seconds
	return PSTNRecord{reportTimes{c.Start, c.End}, reportLog("teams.pstn_call", "Teams PSTN call", c.Start, attrs), dims, seconds}
}

func directRow(c *callfacts.Call) DirectRoutingRecord {
	p, result := c.Phone, c.Phone.RoutingResult
	attrs := phoneAttrs(p)
	kind := "ByotOut"
	if p.Inbound {
		kind = "ByotIn"
		if p.IsServiceNumber {
			kind = "ByotInUcap"
		}
	}
	attrs["call_type"] = kind
	putString(attrs, "correlation_id", p.RoutingCorrelationID)
	putString(attrs, "trunk_fqdn", p.TrunkFQDN)
	attrs["successful_call"] = result.Successful
	if result.SIPCode != 0 {
		attrs["final_sip_code"] = float64(result.SIPCode)
	}
	putString(attrs, "final_sip_code_phrase", result.Phrase)
	if result.Successful {
		putTime(attrs, "start_time", c.Start)
		putTime(attrs, "end_time", c.End)
		attrs["duration_seconds"] = c.End.Sub(c.Start).Seconds()
	} else {
		putTime(attrs, "invite_time", c.Start)
		putTime(attrs, "failure_time", c.End)
		attrs["duration_seconds"] = float64(0)
	}
	outcome, sipClass := routingClassification(*result)
	return DirectRoutingRecord{reportTimes{c.Start, c.End}, reportLog("teams.direct_routing_call", "Teams Direct Routing call", c.Start, attrs),
		routingDimensions{trunkDimension(p.TrunkFQDN), outcome, sipClass}}
}

func phoneAttrs(phone *callfacts.PhoneCall) map[string]any {
	attrs := map[string]any{"id": phone.ReportID}
	putString(attrs, "caller_number", phone.From)
	putString(attrs, "callee_number", phone.To)
	// An addressed service number carries its assigned account even on failed
	// setup. Neither role borrows identity fields from the other.
	identity := phone.Subscriber
	if phone.IsServiceNumber {
		identity = phone.ResourceAccount
	}
	putString(attrs, "user_id", identity.ID)
	putString(attrs, "user_display_name", identity.DisplayName)
	putString(attrs, "user_principal_name", identity.UPN)
	return attrs
}

func putString(attrs map[string]any, name, value string) {
	if value != "" {
		attrs[name] = value
	}
}

func putTime(attrs map[string]any, name string, value time.Time) {
	if !value.IsZero() {
		attrs[name] = value.UTC().Format(time.RFC3339Nano)
	}
}

func reportLog(name, body string, at time.Time, attrs map[string]any) otlp.LogRecord {
	return otlp.LogRecord{EventName: name, Severity: otlp.SeverityInfo, Body: body, Time: at, Attrs: attrs}
}
