// SPDX-License-Identifier: AGPL-3.0-only

package teamspstn

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type usageDimensions struct{ kind, connectivity string }
type routingDimensions struct{ trunk, outcome, sipClass string }
type effectiveness struct{ attempts, effective, sourceSuccess4xx int64 }

// Projection holds one tenant's cumulative counters and latest Direct Routing
// snapshot. It has no scheduler; callers supply each window's newly accepted rows.
type Projection struct {
	started      time.Time
	usage        map[usageDimensions]float64
	routing      map[routingDimensions]float64
	seconds      float64
	latest       map[string]effectiveness
	edge         map[string]effectiveness
	freshUsage   map[usageDimensions]bool
	freshRouting map[routingDimensions]bool
}

// NewProjection sets the cumulative start before any report is accepted.
func NewProjection(start time.Time) *Projection {
	return &Projection{
		started:      start,
		usage:        make(map[usageDimensions]float64),
		routing:      make(map[routingDimensions]float64),
		freshUsage:   make(map[usageDimensions]bool),
		freshRouting: make(map[routingDimensions]bool),
	}
}

// AcceptPSTN projects newly accepted PSTN usage rows, exactly once per row as
// selected by the caller. Direct Routing rows cannot enter these counters.
func (p *Projection) AcceptPSTN(rows []PSTNRecord, emitter common.Emitter) {
	p.acceptPSTN(rows, emitter, true)
}

func (p *Projection) acceptPSTN(rows []PSTNRecord, emitter common.Emitter, count bool) {
	for _, row := range rows {
		emitter.Log(common.TransportGraph, row.log)
		if count {
			p.usage[row.dims]++
			// A poll and a resume can both update the same series before export.
			p.freshUsage[row.dims] = true
			p.seconds += row.secs
		}
	}
}

// AcceptDirectRouting projects the newly accepted attempts from one completed
// window. An empty window clears the snapshot without publishing a zero ratio.
func (p *Projection) AcceptDirectRouting(finished time.Time, rows []DirectRoutingRecord, emitter common.Emitter) {
	summarizeDirectRouting(finished, p.refreshDirectRouting(rows, emitter, true), emitter)
}

func (p *Projection) refreshDirectRouting(rows []DirectRoutingRecord, emitter common.Emitter, count bool) map[string]effectiveness {
	// A real refresh replaces both snapshots, even when muted or empty.
	p.edge = nil
	p.latest = p.acceptRoutingAttempts(rows, emitter, count)
	return p.latest
}

func (p *Projection) acceptRoutingAttempts(rows []DirectRoutingRecord, emitter common.Emitter, count bool) map[string]effectiveness {
	if len(rows) == 0 {
		return nil
	}
	ratios := make(map[string]effectiveness)
	for _, row := range rows {
		emitter.Log(common.TransportGraph, row.log)
		key := row.dims
		if count {
			p.routing[key]++
			p.freshRouting[key] = true
		}
		ratio := ratios[key.trunk]
		ratio.attempts++
		if key.outcome == "answered" || key.outcome == "busy" {
			ratio.effective++
		}
		if key.outcome == "answered" && key.sipClass == "4xx" {
			ratio.sourceSuccess4xx++
		}
		ratios[key.trunk] = ratio
	}
	return ratios
}

func (p *Projection) acceptEdgeRouting(rows []DirectRoutingRecord, completePoll map[string]effectiveness, emitter common.Emitter) {
	if len(rows) == 0 {
		return
	}
	p.edge = p.acceptRoutingAttempts(rows, emitter, true)
	// Only observations from a complete poll at this collection time may
	// enter the edge denominator. Never add a standing or partial snapshot.
	for trunk, edge := range p.edge {
		poll := completePoll[trunk]
		p.edge[trunk] = effectiveness{
			attempts:         poll.attempts + edge.attempts,
			effective:        poll.effective + edge.effective,
			sourceSuccess4xx: poll.sourceSuccess4xx + edge.sourceSuccess4xx,
		}
	}
}

func withEdge(normal, edge map[string]effectiveness) map[string]effectiveness {
	if len(edge) == 0 {
		return normal
	}
	if len(normal) == 0 {
		return edge
	}
	current := maps.Clone(normal)
	maps.Copy(current, edge)
	return current
}

func summarizeDirectRouting(finished time.Time, ratios map[string]effectiveness, emitter common.Emitter) {
	for _, trunk := range slices.Sorted(maps.Keys(ratios)) {
		ratio := ratios[trunk]
		// Equal times and bodies may coalesce in Loki. Disambiguate the poll
		// body without moving the trunk identity out of metadata.
		body := fmt.Sprintf("Teams Direct Routing poll effectiveness (%x)", sha256.Sum256([]byte(trunk)))
		emitter.Log(common.TransportGraph, reportLog("teams.direct_routing_poll", body, finished, map[string]any{
			"trunk_fqdn": trunk, "poll_attempts": ratio.attempts, "effective_attempts": ratio.effective, "source_success_sip_4xx": ratio.sourceSuccess4xx,
		}))
	}
}

// Export projects current values at the given collection time without accepting
// more rows or repeating any report logs.
func (p *Projection) Export(now time.Time, emitter common.Emitter) {
	p.export(now, emitter, nil, nil)
}

func (p *Projection) export(now time.Time, emitter common.Emitter, bind func(string), summaries map[string]effectiveness) {
	// The tenant emitter merges points in call order. With accounting off,
	// keep one call per instrument as in the standalone projection.
	emit := func(m otlp.Metric, collector string, fresh func(int) bool) {
		if len(m.Numbers) == 0 {
			return
		}
		if bind == nil {
			emitter.Metric(m)
			return
		}
		points := m.Numbers
		for i := range points {
			if fresh(i) {
				bind(collector)
			} else {
				bind("")
			}
			m.Numbers = points[i : i+1]
			emitter.Metric(m)
		}
	}
	usage := otlp.Metric{Name: "teams.pstn.calls", Unit: "{call}", Kind: otlp.MetricSum, Monotonic: true, Description: "New Teams PSTN calls"}
	usageKeys := slices.SortedFunc(maps.Keys(p.usage), func(a, b usageDimensions) int {
		return cmp.Or(cmp.Compare(a.kind, b.kind), cmp.Compare(a.connectivity, b.connectivity))
	})
	for _, key := range usageKeys {
		usage.Numbers = append(usage.Numbers, otlp.NumberPoint{Start: p.started, Time: now, Value: p.usage[key], Attrs: map[string]any{
			"call_type": key.kind, "connectivity_type": key.connectivity,
		}})
	}
	if len(usage.Numbers) != 0 {
		emit(usage, pstnCollector, func(i int) bool { return p.freshUsage[usageKeys[i]] })
		emit(otlp.Metric{Name: "teams.pstn.minutes", Unit: "min", Kind: otlp.MetricSum, Monotonic: true,
			Description: "Connected minutes of new Teams PSTN calls", Numbers: []otlp.NumberPoint{{Start: p.started, Time: now, Value: p.seconds / 60}},
		}, pstnCollector, func(int) bool { return len(p.freshUsage) > 0 })
	}
	routing := otlp.Metric{Name: "teams.direct_routing.calls", Unit: "{call}", Kind: otlp.MetricSum, Monotonic: true, Description: "New Teams Direct Routing attempts"}
	routingKeys := slices.SortedFunc(maps.Keys(p.routing), func(a, b routingDimensions) int {
		return cmp.Or(cmp.Compare(a.trunk, b.trunk), cmp.Compare(a.outcome, b.outcome), cmp.Compare(a.sipClass, b.sipClass))
	})
	for _, key := range routingKeys {
		routing.Numbers = append(routing.Numbers, otlp.NumberPoint{Start: p.started, Time: now, Value: p.routing[key], Attrs: map[string]any{
			"trunk_fqdn": key.trunk, "outcome": key.outcome, "sip_class": key.sipClass,
		}})
	}
	emit(routing, directRoutingCollector, func(i int) bool { return p.freshRouting[routingKeys[i]] })
	gauge := otlp.Metric{Name: "teams.direct_routing.network_effectiveness_ratio", Unit: "1", Kind: otlp.MetricGauge,
		Description: "Fraction of new Teams Direct Routing attempts that answered or reached a busy user, in the latest successful poll"}
	ratioSnapshot := withEdge(p.latest, p.edge)
	trunks := slices.Sorted(maps.Keys(ratioSnapshot))
	for _, trunk := range trunks {
		ratio := ratioSnapshot[trunk]
		gauge.Numbers = append(gauge.Numbers, otlp.NumberPoint{Time: now, Value: float64(ratio.effective) / float64(ratio.attempts), Attrs: map[string]any{"trunk_fqdn": trunk}})
	}
	// Only the trunks summarised on this tick were freshly observed.
	emit(gauge, directRoutingCollector, func(i int) bool { return summaries[trunks[i]].attempts > 0 })
	clear(p.freshUsage)
	clear(p.freshRouting)
}

// Typed routing rows always supply a source success flag, independently of SIP.
func routingClassification(result callfacts.RoutingResult) (outcome, sipClass string) {
	code := result.SIPCode
	sipClass = "unknown"
	if code >= 100 && code <= 699 {
		sipClass = strconv.Itoa(code/100) + "xx"
	}
	switch {
	case result.Successful:
		outcome = "answered"
	case code == 486 || code == 600:
		outcome = "busy"
	default:
		outcome = "failed"
	}
	return outcome, sipClass
}

var sourceFQDN = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+(?:[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?)$`)

func trunkDimension(raw string) string {
	trunk := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
	if len(trunk) > 253 || !sourceFQDN.MatchString(trunk) {
		return "unknown"
	}
	return trunk
}
