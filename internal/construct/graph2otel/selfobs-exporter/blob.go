// SPDX-License-Identifier: AGPL-3.0-only

package selfobsexporter

import (
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type blobTotals struct {
	emitted, gated uint64
	paths          map[string]bool
}

// Only the Entra sign-in and Graph activity blob readers have a Derive
// hook. Their event names exclude unrelated blob feeds, and the transport
// excludes interactive sign-ins. Use the same stamped offers as event lag.
func (b *blobTotals) report(t *common.Tick, c common.Collector, h *common.Handoff) (offered, cached []otlp.Metric) {
	var emitted, gated uint64
	var freshest time.Duration
	if h != nil {
		for _, r := range h.Logs {
			if (r.EventName != "entra.signin" && r.EventName != "entra.graph_activity") || r.Time.IsZero() {
				continue
			}
			// blobpipeline/derive.go accepts equality at both ends of the
			// default 20-minute window. Old events still reached the log emitter.
			age := t.Now.Sub(r.Time)
			if age < 0 || age > 20*time.Minute {
				gated++
				continue
			}
			if emitted == 0 || age < freshest {
				freshest = age
			}
			emitted++
		}
	}
	if emitted+gated+b.emitted+b.gated == 0 {
		return nil, nil
	}
	attrs := map[string]any{"tenant_id": t.World.TenantID, "io.m7kni.exporter.collector.name": c.Name}
	gauge := func(name, unit string, value float64) {
		offered = append(offered, otlp.Metric{Name: name, Kind: otlp.MetricGauge, Unit: unit, Numbers: []otlp.NumberPoint{{Time: t.Now, Value: value, Attrs: attrs}}})
	}
	// reportGate issues one counter addition per nonempty branch and one
	// event-age gauge for the newest admitted record in this poll.
	counter := func(name string, total, delta uint64) {
		if total == 0 {
			return
		}
		m := otlp.Metric{Name: name, Kind: otlp.MetricSum, Monotonic: true, Unit: "{record}", Numbers: []otlp.NumberPoint{{Start: t.Process.Started, Time: t.Now, Value: float64(total), Attrs: attrs}}}
		if delta > 0 {
			offered = append(offered, m)
		} else {
			cached = append(cached, m)
		}
	}
	b.emitted += emitted
	b.gated += gated
	counter("graph2otel.blob.metric_emitted", b.emitted, emitted)
	counter("graph2otel.blob.metric_gated", b.gated, gated)
	if emitted > 0 {
		gauge("graph2otel.blob.event_age", "s", freshest.Seconds())
		if c.Name == "entra.graph_activity" {
			// A handoff includes only updated endpoint series. Keep the
			// collector's distinct paths across polls, excluding the overflow
			// bucket (graphactivity/endpoints.go).
			if b.paths == nil {
				b.paths = make(map[string]bool)
			}
			for _, m := range h.Metrics {
				if m.Name != "entra.graph_activity.endpoint_requests" {
					continue
				}
				for _, p := range m.Numbers {
					if path, _ := p.Attrs["normalized_path"].(string); path != "" && path != "other" {
						b.paths[path] = true
					}
				}
			}
			if len(b.paths) > 0 {
				gauge("graph2otel.blob.endpoint_paths", "{path}", float64(len(b.paths)))
			}
		}
	}
	return offered, cached
}
