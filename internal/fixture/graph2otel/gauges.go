// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// GaugeSnapshot belongs to one tenant and one independently refreshed source.
// A periodic reader observes the latest gauge values even between source polls.
type GaugeSnapshot struct {
	at      time.Time
	metrics []otlp.Metric
}

// Poll starts a replacement snapshot, including when this poll yields no rows.
// The returned tick forwards the normal source output and retains gauges only.
func (s *GaugeSnapshot) Poll(t *Tick) *Tick {
	s.at = t.Now
	clear(s.metrics)
	s.metrics = s.metrics[:0]
	poll := *t
	poll.Emitter = &gaugeRecorder{Emitter: t.Emitter, snapshot: s}
	return &poll
}

type gaugeRecorder struct {
	Emitter
	snapshot *GaugeSnapshot
}

func (r *gaugeRecorder) Metric(m otlp.Metric) {
	if m.Kind == otlp.MetricGauge && len(m.Numbers) > 0 {
		// The producer hands off immutable attributes. Keep separate point
		// storage so a later reader cannot retime a previous observation.
		gauge := m
		gauge.Numbers = slices.Clone(m.Numbers)
		r.snapshot.metrics = append(r.snapshot.metrics, gauge)
	}
	r.Emitter.Metric(m)
}

// Observe publishes the last snapshot on a later metrics tick without
// generating log records, source outcomes or cumulative increments.
func (s *GaugeSnapshot) Observe(t *Tick) {
	if !t.Now.After(s.at) {
		return
	}
	s.at = t.Now
	// A previous collector in this family may have polled on this tick.
	// Cached observations contribute no new data to its handoff.
	t.Source("")
	for _, m := range s.metrics {
		m.Numbers = slices.Clone(m.Numbers)
		for i := range m.Numbers {
			m.Numbers[i].Time = t.Now
		}
		t.Emitter.Metric(m)
	}
}
