// SPDX-License-Identifier: AGPL-3.0-only

package lambda

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/rknightion/synthkit/internal/causal"
	"github.com/rknightion/synthkit/internal/cw"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/loki"
)

// InvocationLogs declares synthetic memory observations for each warm invocation.
type InvocationLogs struct {
	// MemorySizeMB is the function allocation in MB (128 to 10240).
	MemorySizeMB int `yaml:"memory_size_mb"`
	// MaxMemoryUsedMB is the high water mark in MB (positive, at most memory_size_mb).
	MaxMemoryUsedMB int `yaml:"max_memory_used_mb"`
}

// Bound the in-memory batch for one account and region, including all three lines.
const maxLogLines = 45000

func (c *construct) validateLogs(set causal.Set) error {
	lines := 0.0
	for _, f := range c.functions {
		cfg := f.cfg
		l := cfg.Logs
		if l == nil {
			continue
		}
		if l.MemorySizeMB < 128 || l.MemorySizeMB > 10240 || l.MaxMemoryUsedMB < 1 || l.MaxMemoryUsedMB > l.MemorySizeMB {
			return fmt.Errorf("lambda: function %q logs require memory_size_mb in [128,10240] and max_memory_used_mb in [1,memory_size_mb]", cfg.Name)
		}
		c.logs = true
		var peak float64
		if f.resource != "" {
			// Admission is capacity limited even under retries and upstream bursts.
			// A failed dependency call holds the slot for at least the pre-call work.
			r, _, _ := set.Lookup(f.resource)
			hold := r.HoldMS
			if r.HoldMSIdle != nil {
				hold = *r.HoldMSIdle
			}
			if r.HeldAcross != "" {
				if ms := r.FailedHoldMS; ms != nil {
					// causal.failedHold adds at least one dependency attempt, even
					// with zero pre-call work. Completion can be faster than failure.
					dep, _, _ := set.Lookup(r.HeldAcross)
					hold = math.Min(hold, *ms+causal.PreWorkFraction*dep.LatencyMS)
				} else {
					hold *= causal.PreWorkFraction
				}
			}
			peak = math.Ceil(float64(r.Size) * 60000 / hold)
		} else {
			scale := 1.0
			if f.business {
				scale = 100 // shape.Engine.SetVolumeMultiplier ceiling
			}
			// Independent carries can all cross their boundaries in one tick.
			received := math.Ceil(cfg.AsyncReceivedPerMin * scale)
			peak = math.Ceil(f.synchronousPerMin*scale) + math.Ceil(cfg.StreamBatchesPerMin*scale) + received - math.Floor(received*cfg.AsyncDroppedFraction)
		}
		lines += 3 * peak
		if !bounded(lines, maxLogLines) {
			return fmt.Errorf("lambda: function %q exceeds the shared invocation log line budget of %d per minute at peak", cfg.Name, maxLogLines)
		}
	}
	return nil
}

// A bound window has two populations, with the shorter hold repeated shortCount
// times. For a synthetic spread, place one observation at each extreme and
// share the residual equally. durationExtremes guarantees feasibility.
func reportDuration(ds cw.StatSet, shortCount, i int) float64 {
	switch {
	case ds.Minimum == ds.Maximum:
		return ds.Minimum
	case shortCount > 0:
		if i < shortCount {
			return ds.Minimum
		}
		return ds.Maximum
	case i == 0:
		return ds.Minimum
	case i == 1:
		return ds.Maximum
	default:
		return (ds.Sum - ds.Minimum - ds.Maximum) / (ds.SampleCount - 2)
	}
}

func invocationStream(now time.Time, account string, f Function, ds cw.StatSet, shortCount float64) loki.Stream {
	n := int(ds.SampleCount)
	stream := loki.Stream{Labels: map[string]string{
		"__aws_log_type":             "cloudwatch",
		"__aws_cloudwatch_log_group": "/aws/lambda/" + f.Name,
		"__aws_cloudwatch_owner":     account,
	}, Lines: make([]loki.Line, 0, 3*n)}
	for i := range n {
		id := ledger.NewEventGUID()
		ms := reportDuration(ds, int(shortCount), i)
		// Keep fractional observations round-trippable, including load-scaled holds.
		precision := -1
		if math.Round(ms*100)/100 == ms {
			precision = 2
		}
		duration := strconv.FormatFloat(ms, 'f', precision, 64)
		report := fmt.Sprintf("REPORT RequestId: %s\tDuration: %s ms\tBilled Duration: %.0f ms\tMemory Size: %d MB\tMax Memory Used: %d MB", id, duration, math.Ceil(ms), f.Logs.MemorySizeMB, f.Logs.MaxMemoryUsedMB)
		stream.Lines = append(stream.Lines,
			loki.Line{T: now, Body: "START RequestId: " + id + " Version: $LATEST"},
			loki.Line{T: now, Body: "END RequestId: " + id},
			loki.Line{T: now, Body: report})
	}
	return stream
}
