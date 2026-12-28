// SPDX-License-Identifier: AGPL-3.0-only

package purview

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Hold groups the protected sources of one legal hold.
type Hold struct {
	ID, Name, Description, Creator string
	Enabled                        bool
	Errors                         int
	Created, Modified              time.Time
	Sources                        []Source
}

// Source is a mailbox or personal site with its observed hold status.
type Source struct {
	ID, Name, UPN, SiteURL, Status string
	Created                        time.Time
}

// Operation describes a case action. Nil progress means no observation.
type Operation struct {
	ID, Action, Status, Creator string
	Progress                    *float64
	Created, Completed          time.Time
}

func projectHealth(tick *common.Tick, cases []Case) {
	// ediscoveryhealth.DefaultMaxCases limits detail, never the case census.
	covered := cases[:min(len(cases), 50)]
	scalar(tick, "ediscovery.case_health.cases_total", "{case}", float64(len(cases)))
	scalar(tick, "ediscovery.case_health.cases_covered", "{case}", float64(len(covered)))
	holds, sources, operations := buckets{}, buckets{}, buckets{}
	var custodians, noncustodial count
	for _, c := range covered {
		// Custodians, non-custodial sources, holds and operations.
		// Each hold has a mailbox list and a site list.
		tick.GraphLookups(4 + 2*len(c.Holds))
		custodians.add(c.Custodians)
		noncustodial.add(c.NoncustodialSources)
		for _, h := range c.Holds {
			enabled, errors := strconv.FormatBool(h.Enabled), strconv.FormatBool(h.Errors > 0)
			holds.add(enabled, errors)
			emitTwin(tick, "ediscovery_legal_hold", fmt.Sprintf("eDiscovery legal hold: %s (case %s)", h.Name, c.Name), false, map[string]any{
				"case_id": c.ID, "case_display_name": c.Name, "id": h.ID, "display_name": h.Name, "description": h.Description,
				"enabled": enabled, "has_errors": errors, "error_count": float64(h.Errors), "created_by_display_name": h.Creator,
				"created_date_time": entityDate(h.Created), "last_modified_date_time": entityDate(h.Modified)})
			for _, s := range h.Sources {
				kind, included := "user", "mailbox"
				if s.SiteURL != "" {
					kind, included = "site", ""
				}
				status := bucket(s.Status, "notApplied", "applied", "applying", "removing", "partial", "unknownFutureValue")
				sources.add(kind, status)
				emitTwin(tick, "ediscovery_hold_source", fmt.Sprintf("eDiscovery hold source: %s (%s, case %s)", s.Name, kind, c.Name), false, map[string]any{
					"case_id": c.ID, "case_display_name": c.Name, "hold_id": h.ID, "id": s.ID, "display_name": s.Name, "source_type": kind, "hold_status": status,
					"included_sources": included, "user_principal_name": s.UPN, "site_web_url": s.SiteURL, "created_date_time": entityDate(s.Created)})
			}
		}
		for _, op := range c.Operations {
			action := bucket(op.Action, "contentExport", "applyTags", "convertToPdf", "index", "estimateStatistics", "addToReviewSet",
				"holdUpdate", "unknownFutureValue", "purgeData", "exportReport", "exportResult", "holdPolicySync")
			status := bucket(op.Status, "notStarted", "submissionFailed", "running", "succeeded", "partiallySucceeded", "failed", "unknownFutureValue")
			operations.add(action, status)
			attrs := map[string]any{"case_id": c.ID, "case_display_name": c.Name, "id": op.ID, "action": action, "status": status,
				"created_by_display_name": op.Creator, "created_date_time": entityDate(op.Created), "completed_date_time": entityDate(op.Completed)}
			if op.Progress != nil {
				attrs["percent_progress"] = *op.Progress
			}
			emitTwin(tick, "ediscovery_case_operation", fmt.Sprintf("eDiscovery case operation: %s %s (case %s)", action, status, c.Name), false, attrs)
		}
	}
	holds.emit(tick, "ediscovery.legal_holds", "{hold}", "enabled", "has_errors")
	sources.emit(tick, "ediscovery.hold_sources", "{source}", "source_type", "hold_status")
	operations.emit(tick, "ediscovery.case_operations", "{operation}", "action", "status")
	if custodians.seen {
		scalar(tick, "ediscovery.custodians", "{custodian}", float64(custodians.total))
	}
	if noncustodial.seen {
		scalar(tick, "ediscovery.noncustodial_data_sources", "{source}", float64(noncustodial.total))
	}
}

type count struct {
	total int
	seen  bool
}

func (c *count) add(n *int) {
	if n != nil {
		c.total += *n
		c.seen = true
	}
}

// Case health keeps the exact Graph spelling, unlike the label collectors.
func bucket(value string, allowed ...string) string {
	if slices.Contains(allowed, value) {
		return value
	}
	return "unknown"
}
