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
	start, last, watermark time.Time
	pending                []voiceLeg
	seen                   map[string]time.Time
	metrics                voiceMetrics
	queueRates             []queueRate
	lastRateObservation    time.Time
}

func (p *voicePoll) poll(now time.Time, tenant string, legs []voiceLeg, log func(string, otlp.LogRecord), metric func(otlp.Metric), complete func(common.CompletedPoll)) {
	if p.start.IsZero() {
		p.start = now
	}
	for _, leg := range legs {
		if !leg.end.IsZero() {
			p.pending = append(p.pending, leg)
		}
	}
	grid := now.UTC().Truncate(voiceInterval)
	if !grid.After(p.last) {
		p.observeQueueRates(now, metric)
		return
	}
	p.last = grid
	through := grid.Add(-voiceLag)
	oldest := through.Add(-voiceOverlap)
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
		key := leg.key()
		if _, seen := p.seen[key]; seen {
			continue
		}
		log(leg.event(), leg.log(tenant, key))
		if key != "" {
			p.seen[key] = leg.end
			p.metrics.record(leg, batch)
		}
	}
	clear(p.pending[len(pending):])
	p.pending = pending
	p.metrics.emitCumulative(p.start, now, metric)
	// Only a drained batch replaces the shares. An empty batch clears them;
	// a tick without a source publication just observes the previous set.
	p.queueRates = publishQueueBatch(now, tenant, batch, log)
	p.observeQueueRates(now, metric)

	poll := common.CompletedPoll{Collector: voiceCollector, Finished: now, Result: result}
	// Both streams drained through the lagged boundary in this model. Do
	// not move the in-memory checkpoint across a gap the window cannot cover.
	if p.watermark.IsZero() || !oldest.After(p.watermark) {
		p.watermark = through
		poll.Watermark = &through
	}
	complete(poll)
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
	aa    map[aaSeries]uint64
	waits map[string]waitSeries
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

func (m *voiceMetrics) record(leg voiceLeg, batch map[string]queueCounts) {
	id := resourceID(leg.app)
	if id == "" {
		return
	}
	if !leg.queue {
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
		}
		m.aa[aaSeries{id, outcome}]++
		return
	}
	if leg.wait != nil && *leg.wait >= 0 && !math.IsInf(*leg.wait, 0) {
		if m.waits == nil {
			m.waits = make(map[string]waitSeries)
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

func (m *voiceMetrics) emitCumulative(start, now time.Time, metric func(otlp.Metric)) {
	aa := otlp.Metric{Name: "teams.auto_attendant.calls", Unit: "1", Kind: otlp.MetricSum, Monotonic: true, Description: "Auto attendant call legs by bounded outcome."}
	for k, n := range m.aa {
		aa.Numbers = append(aa.Numbers, otlp.NumberPoint{Start: start, Time: now, Value: float64(n), Attrs: map[string]any{"auto_attendant": k.app, "voice_outcome": k.outcome}})
	}
	if len(aa.Numbers) != 0 {
		metric(aa)
	}
	wait := otlp.Metric{Name: "teams.call_queue.wait_time", Unit: "s", Kind: otlp.MetricHistogram, Description: "Time a call leg waited in the Teams queue."}
	for id, w := range m.waits {
		wait.Histograms = append(wait.Histograms, otlp.HistogramPoint{Start: start, Time: now, Count: w.count, Sum: w.sum, Min: w.min, Max: w.max, HasMinMax: true,
			Bounds: slices.Clone(waitBuckets), BucketCounts: slices.Clone(w.buckets[:]), Attrs: map[string]any{"queue": id}})
	}
	if len(wait.Histograms) != 0 {
		metric(wait)
	}
}

type queueRate struct {
	queue           string
	answer, abandon float64
}

func publishQueueBatch(now time.Time, tenant string, queues map[string]queueCounts, log func(string, otlp.LogRecord)) []queueRate {
	var rates []queueRate
	for id, q := range queues {
		a := map[string]any{"queue": id, "known_result_legs": q.known, "answered_legs": q.answered, "abandoned_legs": q.abandoned}
		if q.known > 0 {
			ans, abd := float64(q.answered)/float64(q.known), float64(q.abandoned)/float64(q.known)
			a["answer_share"], a["abandon_share"] = ans, abd
			rates = append(rates, queueRate{id, ans, abd})
		}
		log(cqBatch, otlp.LogRecord{Time: now, Severity: otlp.SeverityInfo, Body: eventBody(tenant, cqBatch, id), Attrs: a})
	}
	return rates
}

func (p *voicePoll) observeQueueRates(now time.Time, metric func(otlp.Metric)) {
	// Dispatch owns the observation cadence (including high-DPM overrides).
	// Do not duplicate points if an explicit tick repeats or moves backwards.
	if len(p.queueRates) == 0 || !now.After(p.lastRateObservation) {
		return
	}
	p.lastRateObservation = now
	answer := otlp.Metric{Name: "teams.call_queue.answer_rate", Unit: "1", Kind: otlp.MetricGauge, Description: "Share of newly seen queue legs with known results that were answered."}
	abandon := otlp.Metric{Name: "teams.call_queue.abandon_rate", Unit: "1", Kind: otlp.MetricGauge, Description: "Share of newly seen queue legs with known results that abandoned."}
	for _, rate := range p.queueRates {
		answer.Numbers = append(answer.Numbers, otlp.NumberPoint{Time: now, Value: rate.answer, Attrs: map[string]any{"queue": rate.queue}})
		abandon.Numbers = append(abandon.Numbers, otlp.NumberPoint{Time: now, Value: rate.abandon, Attrs: map[string]any{"queue": rate.queue}})
	}
	metric(answer)
	metric(abandon)
}
