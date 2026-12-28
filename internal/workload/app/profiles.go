// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"context"
	"sort"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/pyroscope"
	psink "github.com/rknightion/synthkit/internal/sink/pyroscope"
)

// spanIDForNode resolves the span ID that best represents nodeName in request r.
//
// Logic:
//   - If nodeName is the entry node, return r.SpanID (the root server span).
//   - Otherwise scan r.Calls for a hop whose Target == nodeName:
//   - If the node emits its own server span (hasServerSpan) and the call has a PeerSpanID,
//     return the PeerSpanID (the callee's SERVER span — the connected trace node).
//   - Otherwise return the CLIENT span (Call.SpanID).
//   - If no matching call is found, fall back to r.SpanID.
func spanIDForNode(r *ledger.Request, nodeName, entryName string, hasServerSpan bool) string {
	if nodeName == entryName {
		return r.SpanID
	}
	for _, c := range r.Calls {
		if c.Target == nodeName {
			if hasServerSpan && c.PeerSpanID != "" {
				return c.PeerSpanID
			}
			return c.SpanID
		}
	}
	return r.SpanID
}

// tickProfiles is the per-node Pyroscope SDK-push profiling lane. It is driven by the
// same 60-second metric cadence (NOT ProjectBatch). For each node that declares a
// pyroscope block in sdk mode, it builds pprof Profile protos and writes them to
// world.Pyroscope in one batched Write call.
//
// It is a no-op when world.Pyroscope is nil.
func (w *Workload) tickProfiles(ctx context.Context, now time.Time, world *core.World) {
	if world.Pyroscope == nil {
		return
	}
	// An explicit master volume of 0 is a pause: no profile samples (the flame builder would
	// otherwise treat a zero load factor as full load).
	if world.Shape.Paused() {
		return
	}

	entryName := ""
	if w.graph.entry != nil {
		entryName = w.graph.entry.decl.Name
	}

	// Pre-fetch active requests once if ANY node uses span profiles.
	var reqs []*ledger.Request
	for _, n := range w.graph.nodes {
		if n.decl.Pyroscope != nil && n.decl.Pyroscope.Enabled && n.decl.Pyroscope.SpanProfiles {
			if world.Ledger != nil {
				reqs = activeRequests(w, now, world)
			}
			break
		}
	}

	var series []psink.Series

	for _, n := range w.graph.nodes {
		cfg := n.decl.Pyroscope
		if cfg == nil || !cfg.Enabled {
			continue
		}
		factor := n.load.factor(now, world.Shape, w.weight, w.nonProd)
		if cfg.ModeOrDefault() == "scraped" {
			continue
		}

		// Resolve runtime: node's own config > node's declared Runtime > default "go".
		runtime := cfg.Runtime
		if runtime == "" {
			runtime = n.decl.Runtime
		}
		if runtime == "" {
			runtime = "go"
		}

		types := pyroscope.SDKRuntimeTypes(runtime, cfg.Types)
		if len(types) == 0 {
			continue
		}

		load := pyroscope.Load{
			Factor: factor,
			Now:    now,
			Modes: pyroscope.SDKModes(func(mode string) float64 {
				_, intensity := world.Shape.Eval(now, mode, n.decl.Name)
				return intensity
			}),
		}

		id := w.identity(n)
		builder := pyroscope.NewBuilder(runtime, id.service)

		// Collect per-node span IDs when span profiles are enabled.
		var spanIDs []string
		if cfg.SpanProfiles && n.decl.tracesEnabled() && len(reqs) > 0 {
			spanIDs = nodeSpanIDs(reqs, n.decl.Name, entryName, n.kind.serverSpan)
		}

		for _, pt := range types {
			sdkLabels, profile := builder.BuildSDK(pt, load, spanIDs, id.env, serviceVersion)
			labels := make([]psink.LabelPair, len(sdkLabels))
			for i, label := range sdkLabels {
				labels[i] = psink.LabelPair(label)
			}
			series = append(series, psink.Series{
				Labels:  labels,
				Profile: profile,
			})
		}
	}

	if len(series) > 0 {
		_ = world.Pyroscope.Write(ctx, series)
	}
}

// activeRequests fetches the active requests for this workload, newest-first, up to the
// SDK span profile limit.
func activeRequests(w *Workload, now time.Time, world *core.World) []*ledger.Request {
	reqs := world.Ledger.ActiveFor(w.Name(), now, interval)
	// Sort newest-first (ActiveFor returns ring order, oldest-first).
	sort.Slice(reqs, func(i, j int) bool { return reqs[i].Start.After(reqs[j].Start) })
	if len(reqs) > pyroscope.MaxSpanProfileIDs {
		reqs = reqs[:pyroscope.MaxSpanProfileIDs]
	}
	return reqs
}

// nodeSpanIDs collects non-empty, deduped span IDs for nodeName from the active requests.
func nodeSpanIDs(reqs []*ledger.Request, nodeName, entryName string, hasServerSpan bool) []string {
	seen := make(map[string]bool, len(reqs))
	out := make([]string, 0, len(reqs))
	for _, r := range reqs {
		sid := spanIDForNode(r, nodeName, entryName, hasServerSpan)
		if sid != "" && !seen[sid] {
			seen[sid] = true
			out = append(out, sid)
		}
	}
	return out
}
