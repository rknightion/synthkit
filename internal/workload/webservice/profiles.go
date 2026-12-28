// SPDX-License-Identifier: AGPL-3.0-only

package webservice

import (
	"context"
	"sort"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/pyroscope"
	psink "github.com/rknightion/synthkit/internal/sink/pyroscope"
)

// tickProfiles is the Pyroscope SDK-push profiling lane. It is driven by the same 60-second
// metric cadence (NOT ProjectBatch). It is a no-op when:
//   - world.Pyroscope is nil (runner did not wire a Pyroscope sink — e.g. PyroscopeProfiles
//     not in Signals() or scraped mode)
//   - cfg.Pyroscope is nil or not enabled
func (w *Workload) tickProfiles(ctx context.Context, now time.Time, world *core.World) {
	if world.Pyroscope == nil {
		return
	}
	if w.cfg.Pyroscope == nil || !w.cfg.Pyroscope.Enabled {
		return
	}
	// An explicit master volume of 0 is a pause: no profile samples (the flame builder would
	// otherwise treat a zero load factor as full load).
	if world.Shape.Paused() {
		return
	}

	cfg := w.cfg.Pyroscope

	// Resolve runtime; default "go" when absent.
	runtime := cfg.Runtime
	if runtime == "" {
		runtime = "go"
	}

	types := pyroscope.SDKRuntimeTypes(runtime, cfg.Types)
	if len(types) == 0 {
		return
	}

	// Load.Factor: use the same diurnal×weekly shape factor the metric lane uses for this
	// workload (world.Shape.Factor(now, weight, nonProd)). A factor of 1.0 at peak, lower
	// during troughs — so profile sample weights scale with traffic intensity.
	factor := world.Shape.Factor(now, w.weight, w.nonProd)

	load := pyroscope.Load{
		Factor: factor,
		Now:    now,
		Modes: pyroscope.SDKModes(func(mode string) float64 {
			_, intensity := world.Shape.Eval(now, mode, w.name)
			return intensity
		}),
	}

	// Optionally collect span IDs from the active ledger window for span profiles.
	var spanIDs []string
	if cfg.SpanProfiles && world.Ledger != nil {
		spanIDs = collectSpanIDs(w, now, world)
	}

	// ONE builder per tick (cache is per-builder, reused across types in this tick).
	builder := pyroscope.NewBuilder(runtime, w.name)

	series := make([]psink.Series, 0, len(types))
	for _, pt := range types {
		sdkLabels, profile := builder.BuildSDK(pt, load, spanIDs, w.env, serviceVersion)
		labels := make([]psink.LabelPair, len(sdkLabels))
		for i, label := range sdkLabels {
			labels[i] = psink.LabelPair(label)
		}
		series = append(series, psink.Series{
			Labels:  labels,
			Profile: profile,
		})
	}

	// Best-effort: ignore write errors (mirrors the metric lane's error propagation model
	// where world.Metrics.Write is the terminal step — here the caller (Tick) already
	// returns after the metric write; profile errors are non-fatal).
	_ = world.Pyroscope.Write(ctx, series)
}

// collectSpanIDs collects non-empty SpanIDs from the active ledger window for this workload,
// newest-first, up to the SDK span profile limit.
func collectSpanIDs(w *Workload, now time.Time, world *core.World) []string {
	type spanEntry struct {
		spanID string
		start  time.Time
	}
	reqs := world.Ledger.ActiveFor(w.name, now, interval)
	entries := make([]spanEntry, 0, len(reqs))
	for _, r := range reqs {
		if r.SpanID == "" {
			continue
		}
		entries = append(entries, spanEntry{spanID: r.SpanID, start: r.Start})
	}
	// Newest-first (ActiveFor returns ring order, oldest-first).
	sort.Slice(entries, func(i, j int) bool { return entries[i].start.After(entries[j].start) })
	if len(entries) > pyroscope.MaxSpanProfileIDs {
		entries = entries[:pyroscope.MaxSpanProfileIDs]
	}
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.spanID
	}
	return out
}
