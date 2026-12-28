// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	voiceCollector = "teams.voice_apps"
	aaCall         = "teams.auto_attendant_call"
	cqCall         = "teams.call_queue_call"
	cqBatch        = "teams.call_queue_batch"
	voiceInterval  = 5 * time.Minute
	voiceLag       = 15 * time.Minute
	voiceOverlap   = 6 * time.Hour
	// The ordinary Teams call model caps each call (and its VAAC legs) at one hour.
	voiceCallHorizon = time.Hour
)

// voiceLeg is the projection input, not another call generator. Numeric report
// fields with no observation are nil; a measured zero is kept.
type voiceLeg struct {
	app, identity, conference, dialog, result string
	start, end                                time.Time
	queue                                     bool
	chainIndex                                int
	firstUPN, secondUPN, target               string
	firstIsCaller                             *bool
	wait                                      *float64
	agents, optedIn                           *int
}

func (leg voiceLeg) event() string {
	if leg.queue {
		return cqCall
	}
	return aaCall
}

func (leg voiceLeg) key() string {
	if leg.app == "" {
		return ""
	}
	if leg.queue {
		if leg.dialog == "" {
			return ""
		}
		return digest([]any{cqCall, leg.dialog, leg.app})
	}
	if leg.conference == "" || leg.chainIndex < 1 {
		return ""
	}
	return digest([]any{aaCall, leg.conference, leg.app, leg.chainIndex})
}

func digest(v any) string {
	b, _ := json.Marshal(v) // Strings, finite numbers and attribute arrays only.
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func eventBody(tenant, event string, key any) string {
	return event + " (" + digest([]any{tenant, event, key}) + ")"
}

func putText(a map[string]any, key, value string) {
	if value != "" {
		a[key] = value
	}
}

func (leg voiceLeg) log(tenant, key string) otlp.LogRecord {
	a := map[string]any{"end_date_time": leg.end.UTC().Format(time.RFC3339Nano), "call_count": int64(1)}
	putText(a, "conference_id", leg.conference)
	putText(a, "result", leg.result)
	putText(a, "first_upn", leg.firstUPN)
	if leg.firstIsCaller != nil {
		a["first_is_caller"] = *leg.firstIsCaller
	}
	if !leg.start.IsZero() && !leg.end.Before(leg.start) {
		a["start_date_time"] = leg.start.UTC().Format(time.RFC3339Nano)
		a["call_duration"] = leg.end.Sub(leg.start).Seconds()
	}
	if leg.queue {
		putText(a, "queue", leg.app)
		putText(a, "call_queue_identity", leg.identity)
		putText(a, "dialog_id", leg.dialog)
		putText(a, "second_upn", leg.secondUPN)
		putText(a, "call_queue_target_type", leg.target)
		if leg.wait != nil {
			a["call_queue_duration_seconds"] = *leg.wait
		}
		if leg.agents != nil {
			a["call_queue_agent_count"] = int64(*leg.agents)
		}
		if leg.optedIn != nil {
			a["call_queue_agent_opt_in_count"] = int64(*leg.optedIn)
		}
		if leg.firstIsCaller != nil {
			agent := leg.secondUPN
			if agent == "" || (*leg.firstIsCaller && leg.firstUPN != "") {
				agent = leg.firstUPN
			}
			putText(a, "agent_name", agent)
		}
	} else {
		putText(a, "auto_attendant", leg.app)
		putText(a, "auto_attendant_identity", leg.identity)
		if leg.chainIndex > 0 {
			a["auto_attendant_chain_index"] = int64(leg.chainIndex)
		}
		if !leg.start.IsZero() && !leg.end.Before(leg.start) {
			a["auto_attendant_chain_start_time"] = a["start_date_time"]
			a["auto_attendant_chain_duration_seconds"] = a["call_duration"]
		}
	}
	var bodyKey any = key
	if key == "" {
		bodyKey = a
	}
	return otlp.LogRecord{Time: leg.end, Severity: otlp.SeverityInfo, Body: eventBody(tenant, leg.event(), bodyKey), Attrs: a}
}

type voicePoll struct {
	start, last, watermark    time.Time
	sourceThrough, gapThrough time.Time
	pending                   []voiceLeg
	seen                      map[string]time.Time
	metrics                   voiceMetrics
	ordinary, edge            map[string]queueCounts
	lastObservation           time.Time
}

type voiceInput struct {
	ordinary, edge []voiceLeg
	source         callfacts.SourceBatch
	bind           func(string)
}

func (p *voicePoll) poll(now time.Time, mode common.AreaMode, tenant string, input voiceInput, log func(string, otlp.LogRecord), metric func(otlp.Metric), complete func(common.CompletedPoll)) int {
	active := mode != common.AreaMuted
	out := voiceOutput{metric: metric, bind: input.bind}
	clear(p.metrics.freshAA)
	clear(p.metrics.freshWait)
	if p.start.IsZero() {
		p.start = now
	}
	for _, leg := range input.ordinary {
		if !leg.end.IsZero() {
			p.pending = append(p.pending, leg)
		}
	}
	p.receive(input.source)
	grid := now.UTC().Truncate(voiceInterval)
	through := grid.Add(-voiceLag)
	oldest := through.Add(-voiceOverlap)
	due := grid.After(p.last)
	var poll common.CompletedPoll
	var ordinary, edge map[string]queueCounts
	var rows int
	if due {
		// Only legs accepted from this scan belong to the source window.
		// Resume legs and batch summaries below are separate offers.
		ordinary, poll = p.scan(now, oldest, through, tenant, active, func(event string, record otlp.LogRecord) {
			rows++
			log(event, record)
		})
		p.last = grid
		// Standing rates reflect accepted ordinary legs, including a partial
		// scan. Completeness only governs whether the edge may merge them.
		p.ordinary, p.edge = ordinary, nil
	}
	resumed := mode == common.AreaResumed && now.After(p.lastObservation)
	if resumed && len(input.edge) != 0 {
		edge = make(map[string]queueCounts)
		seen := make(map[string]time.Time)
		for _, leg := range input.edge {
			key := leg.key()
			// The demo cohort bypasses the ordinary upper cutoff, not its age limit.
			if key == "" || leg.end.Before(oldest) || leg.end.After(now) {
				continue
			}
			if _, duplicate := p.seen[key]; !duplicate {
				p.accept(leg, key, tenant, seen, edge, true, log)
			}
		}
		if len(edge) != 0 {
			// Only a successful ordinary scan at this dispatch can share the
			// edge's denominator. Earlier standing batches never enter it.
			if poll.Result == common.PollSuccess {
				for id, q := range edge {
					n := ordinary[id]
					edge[id] = queueCounts{q.known + n.known, q.answered + n.answered, q.abandoned + n.abandoned}
				}
			}
			p.edge = edge
		}
	}
	if active {
		if due || resumed {
			p.metrics.emitCumulative(p.start, now, out)
		}
		for id, q := range ordinary {
			if _, replaced := edge[id]; !replaced {
				log(cqBatch, q.log(now, tenant, id))
			}
		}
		for id, q := range edge {
			log(cqBatch, q.log(now, tenant, id))
		}
	}
	p.observeQueueRates(now, active, out, due, len(edge) != 0)
	if due {
		complete(poll)
	}
	return rows
}

func (p *voicePoll) scan(now, oldest, through time.Time, tenant string, active bool, log func(string, otlp.LogRecord)) (map[string]queueCounts, common.CompletedPoll) {
	if p.seen == nil {
		p.seen = make(map[string]time.Time)
	}
	for k, end := range p.seen {
		if end.Before(oldest) {
			delete(p.seen, k)
		}
	}
	batch := make(map[string]queueCounts)
	result := common.PollEmpty
	pending := p.pending[:0]
	for _, leg := range p.pending {
		if leg.end.After(through) {
			pending = append(pending, leg)
			continue
		}
		if leg.end.Before(oldest) {
			continue
		}
		// Source rows in the drained window count even if dedupe suppresses
		// their export. Derived metrics and batches do not count as rows.
		result = common.PollSuccess
		p.accept(leg, leg.key(), tenant, p.seen, batch, active, log)
	}
	clear(p.pending[len(pending):])
	p.pending = pending

	poll := common.CompletedPoll{Collector: voiceCollector, Finished: now, Result: result}
	// Keep coverage separate from the rates derived from the accepted prefix.
	sourceGap := !p.sourceThrough.IsZero() && (p.sourceThrough.Before(through) || !p.gapThrough.IsZero() && !oldest.After(p.gapThrough))
	overlapGap := !p.last.IsZero() && oldest.After(p.last.Add(-voiceLag))
	if sourceGap || overlapGap && (result == common.PollSuccess || !p.sourceThrough.IsZero()) {
		poll.Result, poll.Cause = common.PollFailure, "accounting_mismatch"
		if result == common.PollSuccess {
			poll.Result = common.PollPartial
		}
	}
	// Current ratios may recover when a gap ages out of the scan. That
	// does not restore continuity to a checkpoint before the gap.
	if !sourceGap && !overlapGap && (p.watermark.IsZero() || !oldest.After(p.watermark)) {
		p.watermark = through
		poll.Watermark = &through
	}
	return batch, poll
}

func (p *voicePoll) receive(source callfacts.SourceBatch) {
	if source.Through.IsZero() || !source.Through.After(p.sourceThrough) {
		return
	}
	previous := p.sourceThrough
	if previous.IsZero() {
		previous = source.Origin
	}
	if !previous.IsZero() && source.From.After(previous) {
		// Source ranges cover call starts; the last omitted call may end later.
		p.gapThrough = source.From.Add(voiceCallHorizon)
	}
	p.sourceThrough = source.Through
}

func (p *voicePoll) accept(leg voiceLeg, key, tenant string, seen map[string]time.Time, batch map[string]queueCounts, active bool, log func(string, otlp.LogRecord)) {
	if _, duplicate := seen[key]; duplicate {
		return
	}
	if active {
		log(leg.event(), leg.log(tenant, key))
	}
	if key != "" {
		seen[key] = leg.end
		p.metrics.record(leg, batch, active)
	}
}

var waitBuckets = []float64{1, 5, 10, 20, 30, 60, 120, 300, 600}

type queueCounts struct{ known, answered, abandoned int64 }
type aaSeries struct{ app, outcome string }
type waitSeries struct {
	count         uint64
	sum, min, max float64
	buckets       [10]uint64
}
type voiceMetrics struct {
	aa        map[aaSeries]uint64
	waits     map[string]waitSeries
	freshAA   map[aaSeries]bool
	freshWait map[string]bool
}

// resourceID accepts a non-nil hyphenated GUID and canonicalises only the
// metric dimension. The leg twin retains the source value verbatim.
func resourceID(s string) string {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return ""
	}
	var raw [16]byte
	if n, err := hex.Decode(raw[:], []byte(strings.ReplaceAll(s, "-", ""))); err != nil || n != len(raw) || raw == [16]byte{} {
		return ""
	}
	return strings.ToLower(s)
}

func (m *voiceMetrics) record(leg voiceLeg, batch map[string]queueCounts, active bool) {
	id := resourceID(leg.app)
	if id == "" {
		return
	}
	if !leg.queue {
		if !active {
			return
		}
		outcome := "other"
		switch leg.result {
		case "service_terminated", "terminated_automatic_selection", "terminated_no_operator":
			outcome = "terminated"
		case "terminated_transfer_failed":
			outcome = "transfer_failed"
		case "transfer_in_progress", "transferred_to_aa", "transferred_to_cq", "transferred_to_receptionist", "transferred_to_self", "transferred_to_user":
			outcome = "transferred"
		}
		if m.aa == nil {
			m.aa = make(map[aaSeries]uint64)
			m.freshAA = make(map[aaSeries]bool)
		}
		key := aaSeries{id, outcome}
		m.aa[key]++
		m.freshAA[key] = true
		return
	}
	if active && leg.wait != nil && *leg.wait >= 0 && !math.IsInf(*leg.wait, 0) {
		if m.waits == nil {
			m.waits = make(map[string]waitSeries)
			m.freshWait = make(map[string]bool)
		}
		w := m.waits[id]
		x := *leg.wait
		if w.count == 0 {
			w.min, w.max = x, x
		}
		w.count++
		w.sum += x
		w.min, w.max = min(w.min, x), max(w.max, x)
		i, _ := slices.BinarySearch(waitBuckets, x)
		w.buckets[i]++
		m.waits[id] = w
		m.freshWait[id] = true
	}
	q := batch[id]
	switch leg.result {
	case "agent_joined_conference", "transferred_to_agent", "transferred_to_callback_caller":
		q.known++
		q.answered++
	case "disconnected":
		q.known++
		if leg.target == "" || leg.target == "Disconnect" {
			q.abandoned++
		}
	case "overflown", "timed_out", "callback_call_timed_out", "no_agent":
		q.known++
	}
	batch[id] = q
}

type voiceOutput struct {
	metric func(otlp.Metric)
	bind   func(string)
}

// The tenant emitter appends in call order. A retained point still goes
// on the wire, but has no source handoff until its next observation.
func (out voiceOutput) emit(m otlp.Metric, fresh []bool) {
	if out.bind == nil {
		out.metric(m)
		return
	}
	numbers, histograms := m.Numbers, m.Histograms
	for i, updated := range fresh {
		if updated {
			out.bind(voiceCollector)
		} else {
			out.bind("")
		}
		if m.Kind == otlp.MetricHistogram {
			m.Histograms = histograms[i : i+1]
		} else {
			m.Numbers = numbers[i : i+1]
		}
		out.metric(m)
	}
}

func (m *voiceMetrics) emitCumulative(start, now time.Time, out voiceOutput) {
	var fresh []bool
	aa := otlp.Metric{Name: "teams.auto_attendant.calls", Unit: "1", Kind: otlp.MetricSum, Monotonic: true, Description: "Auto attendant call legs by bounded outcome."}
	for k, n := range m.aa {
		fresh = append(fresh, m.freshAA[k])
		aa.Numbers = append(aa.Numbers, otlp.NumberPoint{Start: start, Time: now, Value: float64(n), Attrs: map[string]any{"auto_attendant": k.app, "voice_outcome": k.outcome}})
	}
	if len(aa.Numbers) != 0 {
		out.emit(aa, fresh)
	}
	wait := otlp.Metric{Name: "teams.call_queue.wait_time", Unit: "s", Kind: otlp.MetricHistogram, Description: "Time a call leg waited in the Teams queue."}
	fresh = fresh[:0]
	for id, w := range m.waits {
		fresh = append(fresh, m.freshWait[id])
		wait.Histograms = append(wait.Histograms, otlp.HistogramPoint{Start: start, Time: now, Count: w.count, Sum: w.sum, Min: w.min, Max: w.max, HasMinMax: true,
			Bounds: slices.Clone(waitBuckets), BucketCounts: slices.Clone(w.buckets[:]), Attrs: map[string]any{"queue": id}})
	}
	if len(wait.Histograms) != 0 {
		out.emit(wait, fresh)
	}
}

func (q queueCounts) shares() (float64, float64) {
	return float64(q.answered) / float64(q.known), float64(q.abandoned) / float64(q.known)
}

func (q queueCounts) log(now time.Time, tenant, id string) otlp.LogRecord {
	a := map[string]any{"queue": id, "known_result_legs": q.known, "answered_legs": q.answered, "abandoned_legs": q.abandoned}
	if q.known > 0 {
		a["answer_share"], a["abandon_share"] = q.shares()
	}
	return otlp.LogRecord{Time: now, Severity: otlp.SeverityInfo, Body: eventBody(tenant, cqBatch, id), Attrs: a}
}

func (p *voicePoll) observeQueueRates(now time.Time, active bool, out voiceOutput, ordinaryFresh, edgeFresh bool) {
	// Dispatch owns the observation cadence (including high-DPM overrides).
	// Do not duplicate points if an explicit tick repeats or moves backwards.
	if !now.After(p.lastObservation) {
		return
	}
	p.lastObservation = now
	if !active {
		return
	}
	answer := otlp.Metric{Name: "teams.call_queue.answer_rate", Unit: "1", Kind: otlp.MetricGauge, Description: "Share of newly seen queue legs with known results that were answered."}
	abandon := otlp.Metric{Name: "teams.call_queue.abandon_rate", Unit: "1", Kind: otlp.MetricGauge, Description: "Share of newly seen queue legs with known results that abandoned."}
	// The ordinary snapshot and resume cohort can be refreshed independently.
	var fresh []bool
	appendRate := func(id string, q queueCounts, updated bool) {
		if q.known > 0 {
			fresh = append(fresh, updated)
			a, b := q.shares()
			answer.Numbers = append(answer.Numbers, otlp.NumberPoint{Time: now, Value: a, Attrs: map[string]any{"queue": id}})
			abandon.Numbers = append(abandon.Numbers, otlp.NumberPoint{Time: now, Value: b, Attrs: map[string]any{"queue": id}})
		}
	}
	for id, q := range p.ordinary {
		if _, replaced := p.edge[id]; !replaced {
			appendRate(id, q, ordinaryFresh)
		}
	}
	for id, q := range p.edge {
		appendRate(id, q, edgeFresh)
	}
	if len(answer.Numbers) != 0 {
		out.emit(answer, fresh)
		out.emit(abandon, fresh)
	}
}
