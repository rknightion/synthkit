// SPDX-License-Identifier: AGPL-3.0-only

// Package selfobsexporter owns the graph2otel selfobs-exporter family.
package selfobsexporter

import (
	"context"
	"fmt"
	"slices"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Config gates the selfobs-exporter family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant selfobs-exporter family.
func (c Config) Build() (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	var p *Projection
	delivered := map[string]uint64{}
	requests := make(map[request]uint64)
	jobs := make(map[string]reportJob)
	started := map[string]bool{}
	var premium bool
	gates := map[string]blobTotals{}
	var blobMetrics []otlp.Metric
	return common.Family{
		Signals:  []core.SignalClass{core.OTLPMetrics},
		Observer: &common.ExportObserver{Series: SeriesMetrics, Delivered: func(signal string) { delivered[signal]++ }},
		AccountPolls: func(t *common.Tick) error {
			if p == nil {
				p = NewProjection(t.Process.Started)
			}
			blobMetrics = nil
			// A muted source still consumes its window. Determine the phase
			// from completed reads before filtering out unpublished offers.
			type completion struct {
				result common.PollResult
				phase  TrafficClass
			}
			completed := map[string]completion{}
			for _, poll := range t.Polls.Completed() {
				phase := SteadyState
				if windowCollector(poll.Collector) && !started[poll.Collector] {
					phase = ColdStartBackfill
					started[poll.Collector] = true
				}
				completed[poll.Collector] = completion{poll.Result, phase}
				if t.CollectorActive(poll.Collector) && t.Handoffs[poll.Collector] == nil && poll.Result == common.PollEmpty {
					t.Handoffs[poll.Collector] = &common.Handoff{}
				}
			}
			for _, c := range t.Collectors {
				h := t.Handoffs[c.Name]
				if !t.CollectorActive(c.Name) {
					continue
				}
				if c.Transport == common.TransportBlob {
					gate := gates[c.Name]
					offered, cached := gate.report(t, c, h)
					if len(offered) > 0 {
						// CollectorEmitter counts fresh gate points, never periodic
						// re-exports of the cumulative counters (telemetry/volume.go).
						h.Metrics = append(h.Metrics, offered...)
						gates[c.Name] = gate
					}
					blobMetrics = append(blobMetrics, offered...)
					blobMetrics = append(blobMetrics, cached...)
				}
				if h == nil {
					continue
				}
				if h.Rows < 0 || h.Dropped < 0 || h.Filtered < 0 {
					return fmt.Errorf("graph2otel: negative record count for %q", c.Name)
				}
				// A resumed area can offer its current inventory between polls.
				// Only a completed read advances source and request accounting.
				a := Attribution{CollectorSource{t.World.TenantID, c.Name, c.Transport}, SteadyState}
				if poll, ok := completed[c.Name]; ok {
					a.TrafficClass = poll.phase
					n := uint64(h.Rows)
					r := RecordCounts{Fetched: n + uint64(h.Dropped) + uint64(h.Filtered), Mapped: n, Emitted: n, Dropped: uint64(h.Dropped), Filtered: uint64(h.Filtered)}
					if err := p.ObservePoll(CompletedPoll{a, t.Now, RunResult(poll.result), r}); err != nil {
						return err
					}
					if c.Name == "entra.licensing" {
						premium = true
					}
					var size int
					if c.Transport == common.TransportReportExport && poll.result == common.PollSuccess {
						payload, err := h.ReportZIP()
						if err != nil {
							return fmt.Errorf("graph2otel %s report: %w", c.Name, err)
						}
						size = len(payload)
					}
					observeRequests(c, requests, jobs, size, h.ExtraGraphGETs)
				}
				for _, log := range h.Logs {
					if err := p.ObserveLogOffer(a.CollectorSource, t.Now, log); err != nil {
						return err
					}
				}
				if err := p.ObserveHandoff(a, h.Metrics, h.Logs); err != nil {
					return err
				}
				delete(t.Handoffs, c.Name)
			}
			for name := range t.Handoffs {
				if t.CollectorActive(name) {
					return fmt.Errorf("graph2otel: unregistered handoff %q", name)
				}
			}
			return nil
		},
		AfterPolls: func(_ context.Context, t *common.Tick) error {
			for _, m := range blobMetrics {
				t.Emitter.Metric(m)
			}
			for _, m := range p.TenantMetrics(t.Now) {
				// Collection health owns the run count, including muted and rejected polls.
				if m.Name == collectionOutcomes {
					continue
				}
				paused := func(attrs map[string]any) bool {
					return !t.CollectorActive(attrs["io.m7kni.exporter.collector.name"].(string))
				}
				m.Numbers = slices.DeleteFunc(m.Numbers, func(p otlp.NumberPoint) bool { return paused(p.Attrs) })
				m.Histograms = slices.DeleteFunc(m.Histograms, func(p otlp.HistogramPoint) bool { return paused(p.Attrs) })
				if len(m.Numbers)+len(m.Histograms) > 0 {
					t.Emitter.Metric(m)
				}
			}
			if premium {
				t.Emitter.Metric(otlp.Metric{Name: "graph2otel.tenant.license_tier", Kind: otlp.MetricGauge, Unit: "1", Numbers: []otlp.NumberPoint{{Time: t.Now, Value: 1, Attrs: map[string]any{"tier": "entra_p1"}}}})
			}
			if slices.ContainsFunc(t.Collectors, func(c common.Collector) bool { return t.CollectorActive(c.Name) }) {
				publishRequests(t, requests, jobs)
			}
			publishDelivery(t, delivered)
			return nil
		},
	}, nil
}

func publishDelivery(t *common.Tick, delivered map[string]uint64) {
	// Pinned telemetry/delivery.go reports every signal delta, including zero,
	// before the current writer callback can contribute to the next report.
	for _, suffix := range []string{"degraded", "export_attempts", "export_successes", "export_failures", "force_flush_failures", "shutdown_failures"} {
		m := otlp.Metric{Name: "graph2otel.otlp.delivery." + suffix, Kind: otlp.MetricSum, Monotonic: true, Unit: "{operation}"}
		if suffix == "degraded" {
			m.Kind, m.Monotonic, m.Unit = otlp.MetricGauge, false, "1"
		}
		for _, signal := range []string{"logs", "metrics"} {
			p := otlp.NumberPoint{Time: t.Now, Attrs: map[string]any{"signal": signal}}
			if m.Monotonic {
				p.Start = t.Process.Started
			}
			if suffix == "export_attempts" || suffix == "export_successes" {
				p.Value = float64(delivered[signal])
			}
			m.Numbers = append(m.Numbers, p)
		}
		t.Emitter.ProcessMetric(m)
	}
	// Provider.ReportSelfObs requests the process-wide zero even before
	// any log admission. Unlike delivery counters it has no signal attribute.
	t.Emitter.ProcessMetric(otlp.Metric{
		Name: "graph2otel.otlp.logs.dropped_records", Unit: "{record}", Kind: otlp.MetricSum, Monotonic: true,
		Numbers: []otlp.NumberPoint{{Start: t.Process.Started, Time: t.Now}},
	})
}
