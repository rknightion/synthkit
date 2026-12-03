// SPDX-License-Identifier: AGPL-3.0-only

package m365health

import (
	"fmt"
	"maps"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const teams = "Microsoft Teams"

type healthIssue struct {
	id, title, classification, status, service string
	feature, featureGroup, origin, impact      string
	start, end, modified                       time.Time
}

type timelinePost struct {
	created    time.Time
	kind, html string
}

// Model one intermittent tenant-visible advisory or incident roughly monthly.
// The pinned collector saw a retained history dominated by resolved issues;
// an hours-long incident on this cycle leaves Teams healthy over 99% of polls.
const issueEvery = 28 * day
const issueDuration = 6*time.Hour + 7*time.Minute
const issueRetention = 90 * day

// graph2otel 752c2ae's default event horizon applies to stamped events, not polls.
const healthEventHorizon = 165 * time.Hour

var services = [...]string{teams, "Exchange Online", "SharePoint Online"}

// healthHistory tracks source facts for one tenant, not collector cadence or
// durable progress. Each poll models the servicehealth and lifecycle mappers
// of graph2otel 752c2ae at the supplied collection time.
type healthHistory struct {
	postWatermark time.Time
	observedOpen  string
}

func (h *healthHistory) poll(seed uint64, now time.Time, emitIssue, emitPost func(otlp.LogRecord)) []otlp.Metric {
	status := gauge("m365.service_health.status", "1", "Numeric health-status enum per M365 service (0 = operational, higher = worse, -1 = unmapped). See docs/signals.md.")
	serviceCounts := gauge("m365.service_health.services.total", "{service}", "Count of M365 services in each health status.")
	issueCounts := gauge("m365.service_health.issues.total", "{issue}", "Count of M365 service-health issues by classification, status, service and resolved state.")
	latest := latestSlot(seed, now, issueEvery)
	previousPost, newestPost := h.postWatermark, h.postWatermark
	var closing *otlp.LogRecord
	for start := latest; now.Sub(start) < issueRetention; start = start.Add(-issueEvery) {
		i, posts := issueAt(seed, start, now)
		open := i.end.IsZero()
		addCount(&issueCounts, now, map[string]any{"classification": i.classification, "status": i.status, "service": i.service, "is_resolved": strconv.FormatBool(!open)})
		if open {
			emitIssue(issueRecord(i, nil))
		}
		var final *timelinePost
		for _, p := range posts {
			if p.created.After(now) {
				continue
			}
			final = &p // published posts are ordered by creation time
			// Unlike Graph, this complete synthetic snapshot publishes every
			// immutable post at its creation time. At or below the previous
			// watermark every retained post was therefore already considered,
			// including those in the pin's 24-hour overlap. No seen-set is needed.
			if !previousPost.IsZero() && p.created.After(previousPost) && now.Sub(p.created) <= healthEventHorizon {
				emitPost(postRecord(i.id, p))
			}
			if p.created.After(newestPost) {
				newestPost = p.created
			}
		}
		if !open && h.observedOpen == i.id {
			if now.Sub(i.end) <= healthEventHorizon {
				r := issueRecord(i, final)
				closing = &r
			}
			h.observedOpen = ""
		}
	}
	if closing != nil {
		emitIssue(*closing)
	}
	for _, svc := range services {
		health, code := "serviceOperational", 0.0
		if svc == teams && now.Before(latest.Add(issueDuration)) {
			health, code = "serviceDegradation", 4
			h.observedOpen = issueID(seed, latest)
		}
		status.Numbers = append(status.Numbers, point(now, code, map[string]any{"service": svc}))
		addCount(&serviceCounts, now, map[string]any{"status": health})
	}
	if newestPost.IsZero() {
		newestPost = now // A cold snapshot with no posts still primes once.
	}
	h.postWatermark = newestPost
	return []otlp.Metric{status, serviceCounts, issueCounts}
}

func issueAt(seed uint64, start, now time.Time) (healthIssue, [2]timelinePost) {
	end := start.Add(issueDuration)
	posts := [2]timelinePost{
		{start.Add(20 * time.Minute), "quick", "<p>We're investigating degraded calling.</p>"},
		{end.Add(2 * time.Minute), "regular", "<p>Calling has recovered.</p>"},
	}
	issue := healthIssue{
		id: issueID(seed, start), title: "Some users may have difficulty placing calls", classification: "incident",
		status: "serviceDegradation", service: teams, feature: "Calling", featureGroup: "Networking Issues",
		origin: "microsoft", impact: "Some calls may not connect on the first attempt.", start: start, modified: start,
	}
	if (start.Unix()/int64(issueEvery/time.Second))%2 == 0 {
		issue.classification = "advisory"
	}
	if !now.Before(end) {
		issue.end, issue.modified, issue.status = end, end, "serviceRestored"
	}
	for _, p := range posts {
		if p.created.After(issue.modified) && !p.created.After(now) {
			issue.modified = p.created
		}
	}
	return issue, posts
}

func issueID(seed uint64, start time.Time) string {
	return fmt.Sprintf("TM-SYNTH-%x-%s", seed, start.Format("20060102"))
}

func addCount(m *otlp.Metric, now time.Time, attrs map[string]any) {
	for j := range m.Numbers {
		if maps.Equal(m.Numbers[j].Attrs, attrs) {
			m.Numbers[j].Value++
			return
		}
	}
	m.Numbers = append(m.Numbers, point(now, 1, attrs))
}

func issueRecord(i healthIssue, final *timelinePost) otlp.LogRecord {
	attrs := map[string]any{"is_resolved": strconv.FormatBool(!i.end.IsZero())}
	putStrings(attrs, "id", i.id, "title", i.title, "classification", i.classification, "status", i.status, "service", i.service,
		"feature", i.feature, "feature_group", i.featureGroup, "origin", i.origin, "impact_description", i.impact,
		"start_date_time", timestamp(i.start), "end_date_time", timestamp(i.end), "last_modified_date_time", timestamp(i.modified))
	severity := otlp.SeverityWarn
	switch {
	case !i.end.IsZero():
		severity = otlp.SeverityInfo
	case i.classification == "incident":
		severity = otlp.SeverityError
	}
	if final != nil {
		attrs["created_date_time"] = timestamp(final.created)
		addPostContent(attrs, *final)
	}
	// Open issues have no source Time. Closures use the issue end, not the
	// final post's creation time. Observation time belongs to the emitter.
	return otlp.LogRecord{EventName: "m365.service_health_issue", Time: i.end, Severity: severity, Body: fmt.Sprintf("%s [%s/%s]: %s", i.title, i.classification, i.status, i.service), Attrs: attrs}
}

func postRecord(id string, p timelinePost) otlp.LogRecord {
	attrs := map[string]any{"issue_id": id}
	addPostContent(attrs, p)
	return otlp.LogRecord{EventName: "m365.service_health_post", Time: p.created, Severity: otlp.SeverityInfo, Body: fmt.Sprintf("Service-health post on issue %s (%s)", id, p.kind), Attrs: attrs}
}

func addPostContent(attrs map[string]any, p timelinePost) {
	const capBytes = 8192 // graph2otel's byte cap, not a rune count.
	body := p.html
	truncated := len(body) > capBytes
	if truncated {
		attrs["description_original_length"] = float64(len(body))
		body = body[:capBytes]
		for !utf8.ValidString(body) {
			body = body[:len(body)-1]
		}
	}
	attrs["body_truncated"] = strconv.FormatBool(truncated)
	putStrings(attrs, "post_type", p.kind, "content_type", "html", "description", body)
}

func timestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func putStrings(attrs map[string]any, pairs ...string) {
	for j := 0; j < len(pairs); j += 2 {
		if pairs[j+1] != "" {
			attrs[pairs[j]] = pairs[j+1]
		}
	}
}

func gauge(name, unit, description string) otlp.Metric {
	return otlp.Metric{Name: name, Kind: otlp.MetricGauge, Unit: unit, Description: description}
}

func point(now time.Time, value float64, attrs map[string]any) otlp.NumberPoint {
	return otlp.NumberPoint{Time: now, Value: value, Attrs: attrs}
}
