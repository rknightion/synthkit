// SPDX-License-Identifier: AGPL-3.0-only

package m365teams

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type projection struct {
	log    func(otlp.LogRecord)
	metric func(otlp.Metric)
}

type team struct {
	id, name, description, visibility string
	owners, members, guests           int
	archived                          bool
	apps                              []app
	channels                          []channel
}

type app struct {
	id, externalID, name, distribution, scope string
	grants                                    []string
}

type channel struct {
	id, name, membership, email, files string
	archived                           bool
}

type census struct {
	teams                    []team
	appsKnown, channelsKnown bool
}

// projectCensus follows the graph2otel teams collector at 752c2ae. It maps
// observed inventory only; the caller supplies observation time and routing.
func projectCensus(now time.Time, inventory *census, out projection) {
	if inventory == nil {
		return
	}
	visibility := map[string]int{"public": 0, "private": 0, "hiddenMembership": 0}
	roles := map[string]int{"owner": 0, "member": 0, "guest": 0}
	apps := newGrid("store", "organization", "sideloaded")
	channels := newGrid("standard", "private", "shared")
	var ownerless, withGuests int
	for _, t := range inventory.teams {
		visibility[t.visibility]++
		roles["owner"] += t.owners
		roles["member"] += t.members
		roles["guest"] += t.guests
		if t.guests > 0 {
			withGuests++
		}
		orphan := t.owners == 0 && !t.archived
		if orphan {
			ownerless++
		}
		if out.log != nil {
			out.log(teamRecord(t, orphan))
		}
		// A scope denial can follow successful subresource reads. Keep those
		// twins but suppress the partial aggregate for the denied subresource.
		for _, a := range t.apps {
			hasRSC := len(a.grants) != 0
			apps[bucket{a.distribution, hasRSC}]++
			if out.log != nil {
				out.log(appRecord(t, a, hasRSC))
			}
		}
		for _, c := range t.channels {
			channels[bucket{c.membership, c.archived}]++
			if out.log != nil {
				out.log(channelRecord(t, c))
			}
		}
	}
	out.metric(gauge("m365.teams.total", "1", "Total Teams by visibility.", countPoints(now, "visibility", visibility)))
	out.metric(gauge("m365.teams.membership.total", "1", "Tenant-wide Teams membership count by role.", countPoints(now, "role", roles)))
	out.metric(gauge("m365.teams.ownerless.total", "1", "Teams with zero owners (excluding archived) — unmanageable orphans.", []otlp.NumberPoint{point(now, ownerless, nil)}))
	out.metric(gauge("m365.teams.with_guests.total", "1", "Teams with at least one external guest — a data-egress exposure surface.", []otlp.NumberPoint{point(now, withGuests, nil)}))
	if inventory.appsKnown {
		out.metric(gauge("m365.teams.installed_apps.total", "1", "Teams installed apps by distribution method and whether they hold RSC grants.", gridPoints(now, "distribution_method", "has_rsc_permissions", apps)))
	}
	if inventory.channelsKnown {
		out.metric(gauge("m365.teams.channels.total", "1", "Teams channels by membership type and archived state.", gridPoints(now, "membership_type", "is_archived", channels)))
	}
}

// Census rows have no source event timestamp; the emitter stamps the observation.
func teamRecord(t team, orphan bool) otlp.LogRecord {
	attrs := map[string]any{
		"owners_count": strconv.Itoa(t.owners), "members_count": strconv.Itoa(t.members),
		"guests_count": strconv.Itoa(t.guests), "is_archived": t.archived,
	}
	put(attrs, "id", t.id)
	put(attrs, "display_name", t.name)
	put(attrs, "description", t.description)
	put(attrs, "visibility", t.visibility)
	body := fmt.Sprintf("team %s: owners=%d members=%d guests=%d visibility=%s", t.name, t.owners, t.members, t.guests, t.visibility)
	severity := otlp.SeverityInfo
	if orphan {
		body, severity = "OWNERLESS "+body, otlp.SeverityWarn
	}
	return otlp.LogRecord{EventName: "m365.team", Body: body, Severity: severity, Attrs: attrs}
}

func appRecord(t team, a app, hasRSC bool) otlp.LogRecord {
	attrs := map[string]any{"has_rsc_permissions": strconv.FormatBool(hasRSC)}
	put(attrs, "team_id", t.id)
	put(attrs, "team_display_name", t.name)
	put(attrs, "app_id", a.id)
	put(attrs, "external_id", a.externalID)
	put(attrs, "app_display_name", a.name)
	put(attrs, "distribution_method", a.distribution)
	put(attrs, "scope", a.scope)
	put(attrs, "rsc_permissions", strings.Join(a.grants, ","))
	body := fmt.Sprintf("app %s in team %s: distribution=%s rsc=%v", a.name, t.name, a.distribution, a.grants)
	severity := otlp.SeverityInfo
	if a.distribution == "sideloaded" || hasRSC {
		body, severity = "REVIEW "+body, otlp.SeverityWarn
	}
	return otlp.LogRecord{EventName: "m365.teams_app", Body: body, Severity: severity, Attrs: attrs}
}

func channelRecord(t team, c channel) otlp.LogRecord {
	attrs := map[string]any{"is_archived": strconv.FormatBool(c.archived)}
	put(attrs, "team_id", t.id)
	put(attrs, "team_display_name", t.name)
	put(attrs, "id", c.id)
	put(attrs, "display_name", c.name)
	put(attrs, "membership_type", c.membership)
	put(attrs, "email_address", c.email)
	put(attrs, "files_folder_web_url", c.files)
	body := fmt.Sprintf("channel %s in team %s: membership=%s archived=%v", c.name, t.name, c.membership, c.archived)
	return otlp.LogRecord{EventName: "m365.team_channel", Body: body, Severity: otlp.SeverityInfo, Attrs: attrs}
}

func put(attrs map[string]any, key, value string) {
	if value != "" {
		attrs[key] = value
	}
}

func point(now time.Time, value int, attrs map[string]any) otlp.NumberPoint {
	return otlp.NumberPoint{Time: now, Value: float64(value), Attrs: attrs}
}

func gauge(name, unit, description string, points []otlp.NumberPoint) otlp.Metric {
	return otlp.Metric{Name: name, Unit: unit, Description: description, Kind: otlp.MetricGauge, Numbers: points}
}

func countPoints(now time.Time, dim string, counts map[string]int) []otlp.NumberPoint {
	out := make([]otlp.NumberPoint, 0, len(counts))
	for _, label := range slices.Sorted(maps.Keys(counts)) {
		attrs := make(map[string]any, 1)
		put(attrs, dim, label)
		out = append(out, point(now, counts[label], attrs))
	}
	return out
}

type bucket struct {
	label string
	flag  bool
}

func newGrid(labels ...string) map[bucket]int {
	grid := make(map[bucket]int, 2*len(labels))
	for _, label := range labels {
		grid[bucket{label, false}], grid[bucket{label, true}] = 0, 0
	}
	return grid
}

func gridPoints(now time.Time, dim, flag string, counts map[bucket]int) []otlp.NumberPoint {
	keys := slices.SortedFunc(maps.Keys(counts), func(a, b bucket) int {
		if order := strings.Compare(a.label, b.label); order != 0 || a.flag == b.flag {
			return order
		}
		if a.flag {
			return 1
		}
		return -1
	})
	out := make([]otlp.NumberPoint, 0, len(keys))
	for _, key := range keys {
		attrs := map[string]any{flag: strconv.FormatBool(key.flag)}
		put(attrs, dim, key.label)
		out = append(out, point(now, counts[key], attrs))
	}
	return out
}
