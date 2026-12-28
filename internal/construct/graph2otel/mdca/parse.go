// SPDX-License-Identifier: AGPL-3.0-only

package mdca

import (
	"strconv"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	successTemplate = "REPOOPER_COMPLETION_STATUS_BASELOGPARSER_PARSED_LOG_FILE_ALL_RELEVANT"
	failureTemplate = "REPOOPER_COMPLETION_STATUS_BASELOGPARSER_UNEXPECTED_FORMAT"
)

type parseState struct {
	gauges              common.GaugeSnapshot
	start, through      time.Time
	watermark           time.Time
	pendingID           string
	pendingUpload       time.Time
	lastSuccess         time.Time
	transactions, apps  int
	successes, failures int
}

func (s *parseState) emit(tick *common.Tick, source *estate) {
	to := tick.Now.Truncate(parseInterval).Add(-parseLag)
	if !to.After(s.through) {
		s.gauges.Observe(tick)
		return
	}
	from := s.through
	if from.IsZero() {
		s.start = tick.Now
		from = to.Add(-4 * hour) // Pinned cold history.
	} else if to.Sub(from) > day {
		from = to.Add(-day) // Pinned max catch-up window.
	}
	tick.Source(parseCollector)
	beforeSuccess, beforeFailure := s.successes, s.failures
	result := common.PollEmpty
	for slot := from.Truncate(hour); !slot.After(to); slot = slot.Add(hour) {
		b := source.batch(slot)
		queued := b.uploaded.After(from) && !b.uploaded.After(to)
		settled := b.verdict.After(from) && !b.verdict.After(to)
		if queued || settled {
			result = common.PollSuccess
			// The source checkpoint tracks task creation, even for a later verdict.
			s.watermark = b.uploaded
		}
		if queued {
			tick.Rows(1)
		}
		if settled {
			tick.Rows(1)
		}
		if queued {
			s.pendingUpload, s.pendingID = b.uploaded, ledger.NewEventGUID()
			source.logParse(tick, s.pendingID, b.uploaded, "Cloud Discovery parse queued", otlp.SeverityInfo, map[string]any{"state": "pending"})
		}
		if !settled {
			continue
		}
		id := s.pendingID
		if !s.pendingUpload.Equal(b.uploaded) {
			// The first visible version can be the verdict after a cold or
			// bounded catch-up window; no queued record will be invented.
			id = ledger.NewEventGUID()
		}
		s.pendingUpload, s.pendingID = time.Time{}, ""
		attrs := map[string]any{"state": "completed", "is_success": !b.failed}
		if b.failed {
			s.failures++
			attrs["template"] = failureTemplate
			source.logParse(tick, id, b.verdict, "Cloud Discovery parse FAILED", otlp.SeverityError, attrs)
			continue
		}
		s.successes++
		s.lastSuccess = b.verdict
		s.transactions, s.apps = usage(source.staffed(slot))
		attrs["template"] = successTemplate
		attrs["transactions_count"] = strconv.Itoa(s.transactions)
		attrs["cloud_services_count"] = strconv.Itoa(s.apps)
		source.logParse(tick, id, b.verdict, "Cloud Discovery parse succeeded", otlp.SeverityInfo, attrs)
	}
	s.through = to
	s.emitHealth(s.gauges.Poll(tick), source.streamID, beforeSuccess, beforeFailure)
	tick.RecordCompletedPoll(common.CompletedPoll{
		Collector: parseCollector, Finished: tick.Now, Result: result, Watermark: &s.watermark,
	})
}

func (e *estate) logParse(tick *common.Tick, id string, at time.Time, body string, severity otlp.Severity, attrs map[string]any) {
	attrs["id"], attrs["input_stream_id"] = id, e.streamID
	tick.Emitter.Log(common.TransportMDCA, otlp.LogRecord{
		EventName: "mdca.discovery_parse", Time: at, Severity: severity, Body: body, Attrs: attrs,
	})
}

func (s *parseState) emitHealth(tick *common.Tick, stream string, beforeSuccess, beforeFailure int) {
	if !s.lastSuccess.IsZero() {
		const key = "input_stream_id"
		age := point(tick.Now, key, stream, 0)
		age.Value = tick.Now.Sub(s.lastSuccess).Seconds()
		gauge(tick, "mdca.discovery.parse.last_success.age", "s", age)
		gauge(tick, "mdca.discovery.parse.transactions", "1", point(tick.Now, key, stream, s.transactions))
		gauge(tick, "mdca.discovery.parse.cloud_services", "1", point(tick.Now, key, stream, s.apps))
	}
	var points []otlp.NumberPoint
	var observed []bool
	for _, outcome := range []struct {
		template        string
		success         string
		count, previous int
	}{
		{successTemplate, "true", s.successes, beforeSuccess},
		{failureTemplate, "false", s.failures, beforeFailure},
	} {
		if outcome.count > 0 {
			observed = append(observed, outcome.count > outcome.previous)
			points = append(points, otlp.NumberPoint{
				Time: tick.Now, Start: s.start, Value: float64(outcome.count),
				Attrs: map[string]any{"input_stream_id": stream, "is_success": outcome.success, "template": outcome.template},
			})
		}
	}
	if len(points) != 0 {
		tick.EmitCumulative(otlp.Metric{
			Name: "mdca.discovery.parse.tasks", Unit: "1", Kind: otlp.MetricSum,
			Monotonic: true, Temporality: otlp.TemporalityCumulative, Numbers: points,
		}, observed)
	}
}
