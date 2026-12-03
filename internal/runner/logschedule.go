// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/operationalerr"
	"github.com/rknightion/synthkit/internal/pushstatus"
)

// One generation per active construct binding. Only the producer arms slots
// and claims marks. Queue senders settle tickets; probes never call the source.
type scheduledLogs struct {
	mu               sync.Mutex
	due              time.Time
	serial           uint64
	pending          map[uint64]time.Time
	required, actual logOutcome
}

type logOutcome struct {
	id   uint64
	code operationalerr.Code
}

func (o *logOutcome) record(id uint64, code operationalerr.Code) {
	if id > o.id {
		*o = logOutcome{id, code}
	}
}

const maxPendingLogSlots = 8

type logTickKey struct{}

type logTick struct {
	state *scheduledLogs
	key   string
	next  func() time.Time
	wrote bool
}

func (t *logTick) receipt(key string) func(error) {
	t.wrote = true
	s := t.state
	s.mu.Lock()
	defer s.mu.Unlock()
	s.serial++
	id := s.serial
	marked := key != ""
	if marked {
		if key != t.key || s.due.IsZero() || len(s.pending) >= maxPendingLogSlots {
			s.required.record(id, operationalerr.CodeInternal)
			return nil
		}
		if s.pending == nil {
			s.pending = make(map[uint64]time.Time)
		}
		s.pending[id] = s.due
		s.due = t.next()
	}
	return func(err error) {
		code := operationalerr.CodeOf(err)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.actual.record(id, code)
		if marked {
			delete(s.pending, id)
			s.required.record(id, code)
		}
	}
}

func (s *scheduledLogs) arm(next func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.due.IsZero() {
		s.due = next()
	}
}

func (s *scheduledLogs) tickError(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.serial++
	s.required.record(s.serial, operationalerr.CodeOf(err))
}

func (s *scheduledLogs) readiness(now time.Time, allowance time.Duration) (pushstatus.LaneState, operationalerr.Code) {
	if s == nil {
		return pushstatus.LaneNotAttempted, operationalerr.CodeNone
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.required.code != operationalerr.CodeNone {
		return pushstatus.LaneError, s.required.code
	}
	if s.actual.code != operationalerr.CodeNone {
		return pushstatus.LaneError, s.actual.code
	}
	if s.required.id == 0 {
		return pushstatus.LaneNotAttempted, operationalerr.CodeNone
	}
	late := func(due time.Time) bool { return !due.IsZero() && now.After(due.Add(allowance)) }
	if late(s.due) {
		return pushstatus.LaneStaleSuccess, operationalerr.CodeNone
	}
	for _, due := range s.pending {
		if late(due) {
			return pushstatus.LaneStaleSuccess, operationalerr.CodeNone
		}
	}
	return pushstatus.LaneSuccess, operationalerr.CodeNone
}

// logGrid projects the existing source gate onto the actual master-ticker grid.
// The first phase capable of executing at/after notBefore lies strictly after
// the preceding master fire. Ceil phase separately so a non-dividing master
// interval does not introduce a phantom due slot. All results use anchor's clock.
func logGrid(anchor time.Time, step time.Duration, bc *boundConstruct, phase, notBefore time.Time) time.Time {
	ceil := func(t time.Time) time.Time {
		d := t.Sub(anchor)
		if d <= 0 {
			return anchor
		}
		if rem := d % step; rem != 0 {
			d += step - rem
		}
		return anchor.Add(d)
	}
	if !notBefore.IsZero() {
		firstPhase := ceil(notBefore).Add(-step + time.Nanosecond)
		if phase.Before(firstPhase) {
			phase = nextPhaseDue(firstPhase, bc.name, bc.interval)
		}
	}
	return ceil(phase)
}

// Native log generations share bpMu with the selected set and control revision.
// In-flight work keeps its old pointer on disable/remove; it cannot update a
// replacement. No source callback, queue operation or observer runs under bpMu.
func syncLogGenerations(bp *bpRuntime, st *control.State) {
	for _, bc := range bp.logSchedules {
		if !blueprintEnabledIn(st, bp.name) || !constructEnabledIn(st, bp.name, bc.kind, bc.name) {
			bc.logGeneration = nil
		} else if bc.logGeneration == nil {
			bc.logGeneration = &scheduledLogs{}
		}
	}
}

func (r *Runner) logGeneration(bc *boundConstruct) *scheduledLogs {
	r.bpMu.RLock()
	defer r.bpMu.RUnlock()
	return bc.logGeneration
}

func (r *Runner) armLogSchedules(bp *bpRuntime, anchor time.Time) {
	if r.opts.DryRun || r.sinks.OTLPLogs == nil {
		return
	}
	for _, bc := range bp.logSchedules {
		if s := r.logGeneration(bc); s != nil {
			s.arm(func() time.Time {
				return logGrid(anchor, r.opts.MasterTick, bc, bc.nextDue, bc.logSchedule.NotBefore())
			})
		}
	}
}

func (r *Runner) tickConstruct(ctx context.Context, bp *bpRuntime, bc *boundConstruct, model, anchor, phase time.Time) error {
	needsLogs := !bc.logSchedule.IsZero() && !r.opts.DryRun && r.sinks.OTLPLogs != nil
	var s *scheduledLogs
	run := func(ctx context.Context) error { return bc.construct.Tick(ctx, model, bc.world) }
	if bc.graphAreas != nil {
		paused, logs, admitted, err := r.admitGraph2otelTick(ctx, bp, bc, needsLogs)
		if !admitted || err != nil {
			return err
		}
		s = logs
		run = func(ctx context.Context) error {
			return bc.graphAreas.exporter.TickWithAreas(ctx, model, bc.world, paused.pausedAreas())
		}
	} else if needsLogs {
		s = r.logGeneration(bc)
	}
	if !needsLogs {
		return r.observeTick(ctx, bp.name, bc.kind, bc.name, run)
	}
	if s == nil {
		return nil
	}
	local := time.Now()
	project := func(phase time.Time) time.Time {
		gate := bc.logSchedule.NotBefore()
		if anchor.IsZero() {
			// RunOnce is explicitly driven in model time. Only an actual poll
			// (or first arming) puts a new relative delay on the local clock.
			return local.Add(max(0, gate.Sub(model)))
		}
		return logGrid(anchor, r.opts.MasterTick, bc, phase, gate)
	}
	s.arm(func() time.Time { return project(phase) })
	tick := &logTick{state: s, key: bc.logSchedule.Key, next: func() time.Time { return project(bc.nextDue) }}
	err := r.observeTick(ctx, bp.name, bc.kind, bc.name, func(ctx context.Context) error {
		return run(context.WithValue(ctx, logTickKey{}, tick))
	})
	if err != nil && !tick.wrote {
		s.tickError(err)
	}
	return err
}

// legacyLogHistory is the old aggregate native-log fold restricted to writes
// by unconverted bindings. A tracked binding's log (marked or not) cannot
// provide a first success, refresh the age, or clear a legacy error in a mix.
type legacyLogHistory struct {
	mu            sync.Mutex
	lastSuccessMs int64
	code          operationalerr.Code
}

func (h *legacyLogHistory) record(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.code = operationalerr.CodeOf(err)
	if err == nil {
		h.lastSuccessMs = time.Now().UnixMilli()
	}
}

func (h *legacyLogHistory) readiness(now time.Time, lane ManifestLane, allowance time.Duration) (pushstatus.LaneState, operationalerr.Code) {
	h.mu.Lock()
	defer h.mu.Unlock()
	freshAfter := lane.EmissionInterval + allowance
	switch {
	case h.code != operationalerr.CodeNone:
		return pushstatus.LaneError, h.code
	case h.lastSuccessMs == 0:
		return pushstatus.LaneNotAttempted, operationalerr.CodeNone
	case lane.Freshness == FreshnessScheduled && freshAfter > 0 && now.Sub(time.UnixMilli(h.lastSuccessMs)) > freshAfter:
		return pushstatus.LaneStaleSuccess, operationalerr.CodeNone
	default:
		return pushstatus.LaneSuccess, operationalerr.CodeNone
	}
}

// ReadinessDelivery returns the active count, required lanes and folded statuses
// from one selection/control snapshot. Legacy freshness uses the configured
// allowance verbatim, not a manifest or queue timer fallback. Scheduled native
// bindings still use their own due-slot evidence and allowance.
func (r *Runner) ReadinessDelivery(ps *pushstatus.Store, dryRun bool, legacyAllowance time.Duration) (active int, required []string, statuses []pushstatus.LaneStatus) {
	selection := r.deliverySelection()
	var configs []pushstatus.LaneConfig
	for _, lane := range selection.manifest.Lanes {
		if lane.State == LaneExpected {
			required = append(required, lane.Sink)
			cfg := pushstatus.LaneConfig{Name: lane.Sink, FreshAfter: lane.EmissionInterval + legacyAllowance, RequestDriven: lane.Freshness == FreshnessRequestDriven}
			if dryRun {
				cfg.Disabled, cfg.DisabledReason = true, "dry_run"
			}
			configs = append(configs, cfg)
		}
	}
	statuses = ps.SnapshotLanesFor(configs)
	if !dryRun && (len(selection.logGenerations) > 0 || selection.legacyLogs.Sink != "") {
		if i := slices.IndexFunc(statuses, func(s pushstatus.LaneStatus) bool { return s.Name == "otlplogs" && s.Configured }); i >= 0 {
			status := &statuses[i]
			now := time.Now()
			state, code := pushstatus.LaneSuccess, operationalerr.CodeNone
			// Keep the strongest unresolved condition, independent of iteration order.
			rank := map[pushstatus.LaneState]int{pushstatus.LaneSuccess: 0, pushstatus.LaneStaleSuccess: 1, pushstatus.LaneNotAttempted: 2, pushstatus.LaneError: 3}
			join := func(next pushstatus.LaneState, why operationalerr.Code) {
				if rank[next] > rank[state] {
					state, code = next, why
				}
			}
			if selection.legacyLogs.Sink != "" {
				join(r.legacyNativeLogs.readiness(now, selection.legacyLogs, legacyAllowance))
			}
			for _, s := range selection.logGenerations {
				join(s.readiness(now, r.manifestDeadline()))
			}
			status.State, status.LiveReady = state, state == pushstatus.LaneSuccess
			status.Stale, status.CurrentError = state == pushstatus.LaneStaleSuccess, state == pushstatus.LaneError
			if status.CurrentError {
				status.LastErrorCode, status.LastError = code, operationalerr.Message(code)
			}
		}
	}
	return selection.active, required, statuses
}
