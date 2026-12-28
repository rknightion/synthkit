// SPDX-License-Identifier: AGPL-3.0-only

// Package runner is the composition root: it instantiates each blueprint's
// bill-of-materials through the explicit registry, builds the per-blueprint ledger and
// scoped sink writers, and drives the two-cadence scheduler (ARCHITECTURE §1/§4).
// This replaces the source generator's global self-registration + per-tick scenario
// gating + central policy matrix — there is no "if blueprint == X" anywhere below this
// line or anywhere above it.
package runner

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/causal"
	"github.com/rknightion/synthkit/internal/construct/fleetmgmt"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/failuremode"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/fleet"
	"github.com/rknightion/synthkit/internal/fleethook"
	"github.com/rknightion/synthkit/internal/ha"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/scale"
	"github.com/rknightion/synthkit/internal/shape"
)

// Sinks is the shared raw sink set (one per signal class) every blueprint writes
// through. RUM is optional (nil = workloads declaring rum get a load-time warning and
// run without it). Profiles is optional (nil = PyroscopeProfiles lane is inert).
type Sinks struct {
	Metrics  core.MetricWriter
	Logs     core.LogWriter
	Traces   core.TraceWriter
	RUM      core.RUMSink
	Profiles core.PyroscopeWriter
	// OTLPMetrics is the optional native-OTLP metrics lane (nil = inert). Reuses the OTLP gateway.
	OTLPMetrics core.OTLPMetricWriter
	// OTLPLogs is the optional native-OTLP logs lane (nil = inert). Reuses the OTLP gateway.
	OTLPLogs core.OTLPLogWriter
	// Sigil is the optional sigil AI-Observability generation-ingest lane (nil = inert; the
	// aiagent workload's generation lane no-ops while traces/metrics still flow).
	Sigil core.SigilWriter
}

func agentSignals(signals []core.SignalClass) bool {
	for _, signal := range signals {
		switch signal {
		case core.OTLPMetrics, core.OTLPLogs, core.Traces, core.Sigil:
		default:
			return false
		}
	}
	return true
}

// Options tunes the scheduler.
type Options struct {
	AgentOTLP         bool
	Gate              ha.LeaderGate
	Delivery          ha.Bounded
	DryRun            bool
	MasterTick        time.Duration // ledger mint + ProjectBatch cadence (default 5s)
	MinMetricInterval time.Duration // DPM floor for metric lanes (default 60s)
	MaxDPMPerSeries   int           // maximum explicit high_dpm cadence (default 6 DPM; MAX_DPM_PER_SERIES)
	TickTimeout       time.Duration // optional per-blueprint per-tick backstop (0 = disabled; per-sink HTTP timeouts already bound individual pushes)

	// Fleet is the Fleet Management registration config. The zero value (empty FMURL) DISABLES
	// registration: fleet_management collectors then emit metrics only. When FMURL is set, Run
	// launches one fleet.Controller per blueprint that declares a fleet_management construct,
	// tied to Run's ctx/waitgroup for clean shutdown (unregister-on-cancel). Set by main.go.
	Fleet fleet.Config

	// LiveAdmit, when set by the composition root, admits the composition-root-owned constructs
	// (Synthetic Monitoring registration) of a live candidate, both for POST
	// /control/blueprints/live and for the boot restore of the persisted live set. It runs after
	// the identity, limit and substrate checks and before the candidate is built. It may strip or
	// configure the candidate's constructs in place. An error rejects the candidate; it wraps one
	// of the control.ErrLive* sentinels. Nil keeps live blueprints free of Synthetic Monitoring: a
	// candidate declaring it is rejected. Set by main.go.
	LiveAdmit func(LiveAdmitRequest) error

	// Delivery-queue tunables (internal/sink/queue): sink delivery is decoupled from the tick
	// via a bounded in-memory queue drained by batched background senders (I41). Defaults are
	// applied in defaults() when zero.
	SendShards        int           // parallel ordered senders per sink (SEND_SHARDS, default 8)
	SendBatchMax      int           // items per send (SEND_BATCH_MAX, default 5000)
	SendDeadline      time.Duration // partial-batch flush deadline (SEND_BATCH_DEADLINE, default 5s)
	SendCapacity      int           // total buffered items before backpressure (SEND_QUEUE_CAPACITY, default 200000)
	SendDrainDeadline time.Duration // RunOnce flush / shutdown drain bound (SEND_DRAIN_DEADLINE, default 30s)
}

// LiveAdmitRequest is one Options.LiveAdmit call. Beside names every blueprint the candidate will
// run beside: the running set plus, during restore, the persisted records not yet restored.
// Restore is true for the boot restore of the persisted live set, false for a live apply.
type LiveAdmitRequest struct {
	Beside    []string
	Candidate *blueprint.Resolved
	Restore   bool
}

// TickFunc is the runner's stdlib-only self-observability seam (the scheduler counterpart of
// pushhook.Observer). It wraps one instance Tick/ProjectBatch call: an implementation may start a
// trace span + record duration/outcome, but MUST run fn(ctx) exactly once and return its error
// UNCHANGED. blueprint/kind/name identify the instance. nil ⇒ the runner calls fn directly, so the
// composition root's scheduler never links the OTel SDK. See selfobs.ObserveTick.
type TickFunc func(ctx context.Context, blueprint, kind, name string, fn func(context.Context) error) error

// CycleFunc is the runner's stdlib-only per-blueprint cycle-observability seam (the master-cycle
// counterpart of TickFunc). Run calls it once per completed per-blueprint master cycle with the
// blueprint name, the wall-clock duration of that cycle's tick work, and the number of master-ticker
// fires that coalesced (were dropped) since the previous cycle. Set once at startup via
// SetCycleObserver before Run; nil ⇒ no-op, so the scheduler never links the OTel SDK. See
// selfobs.ObserveCycle.
type CycleFunc func(ctx context.Context, blueprint string, dur time.Duration, dropped int)

func (o *Options) defaults() {
	if o.Gate == nil {
		o.Gate = ha.AlwaysLeader{}
	}
	o.Delivery.Gate = o.Gate
	if o.MasterTick <= 0 {
		o.MasterTick = 5 * time.Second
	}
	if o.MinMetricInterval <= 0 {
		o.MinMetricInterval = 60 * time.Second
	}
	if o.MaxDPMPerSeries <= 0 {
		o.MaxDPMPerSeries = 6
	}
	if o.SendDrainDeadline <= 0 {
		o.SendDrainDeadline = 30 * time.Second
	}
	// The other Send* fields (Shards/BatchMax/Deadline/Capacity) are normalised by
	// queue.Options.withDefaults inside buildQueues; 0 there means "use the queue default".
	// TickTimeout is intentionally NOT defaulted: 0 = disabled. See the Options field comment.
}

type boundConstruct struct {
	name          string
	kind          string
	construct     core.Construct
	world         *core.World
	interval      time.Duration
	nextDue       time.Time
	inv           *constructInv
	signals       []core.SignalClass // declared classes, kept even when a sink is absent (delivery manifest)
	logSchedule   core.NativeLogSchedule
	logGeneration *scheduledLogs // under Runner.bpMu
	graphAreas    *graph2otelAreaControl
}

type boundWorkload struct {
	workload core.Workload
	kind     string
	world    *core.World
	interval time.Duration
	nextDue  time.Time
	inv      *constructInv
	rum      bool
	signals  []core.SignalClass // declared classes, kept even when a sink is absent (delivery manifest)
	// rumDeclared is the blueprint's rum declaration; rum is whether a Faro queue was bound.
	rumDeclared bool
}

// recordedChatControl is optional. Workloads retain their own capture defaults.
type recordedChatControl interface {
	ChatCaptureMode() string
	SetChatMetadataOnly(bool)
}

// DeliveryReadinessLane is one sink lane an active blueprint intends to emit. EmissionInterval is
// the slowest declared instance cadence feeding that lane and therefore the earliest safe stale
// threshold before adding the queue delivery deadline. Freshness is the manifest lane's class: only
// a FreshnessScheduled lane has a missing-evidence bound; a FreshnessRequestDriven lane pushes only
// when requests were minted, so its silence is not evidence of a fault.
type DeliveryReadinessLane struct {
	Name             string
	EmissionInterval time.Duration
	Freshness        LaneFreshness
}

// bpRuntime is one blueprint's running state: its own shape engine (its incidents +
// timezone), its own ledger, its own series budget.
type bpRuntime struct {
	name           string
	label          string
	source         string
	meta           blueprint.Metadata          // blueprint-level human-facing annotation (UI only)
	envMeta        []blueprint.ResolvedEnvMeta // per-env metadata for the UI (decl order)
	costProjection *control.BlueprintCostProjection
	eng            *shape.Engine
	ledger         *ledger.Ledger
	budget         *seriesBudget
	// SeriesBudget is a fixed per-minute allowance. This timestamp is deliberately independent
	// of high_dpm.metric_interval, and RunOnce observes the same window as the live loop.
	budgetWindowStart time.Time
	constructs        []*boundConstruct
	logSchedules      []*boundConstruct
	workloads         []*boundWorkload

	// scenarios + targets are the blueprint's resolved incident-model inventory: the Live closure
	// expands active scenarios + axis-wildcard scopes against them. scale carries the live scaling
	// overrides (control plane) every construct/workload World reads via w.Scaling.
	scenarios []blueprint.ResolvedScenario
	targets   []blueprint.Target
	scale     *scale.Source

	// fleetRoster is the STANDALONE fake-collector identity set for this blueprint's
	// collectors_per_os fleet_management instances (empty if none). Byte-identical to the
	// collector_id/instance labels the construct emits. Derived once at AddBlueprint via
	// fleetmgmt.Roster (mirrors fleetmgmt.Build's seed/cluster extraction).
	fleetRoster []fleet.Collector

	// fleetMirror are dynamic per-cluster k8s-monitoring roster contributors: each recomputes
	// its collectors from the cluster's CURRENT live node set via the SAME *scale.Source fed into
	// World.Scaling, so emitted collector_id labels and FM registrations stay byte-identical and
	// churn together as nodes scale. Empty unless a cluster sets k8s_monitoring.fleet_management.
	fleetMirror []fleet.RosterProvider

	// incidents are this blueprint's DECLARED schedule strings (res.Incidents), retained for
	// GET /control/incidents. rtEng is a dedicated shape engine holding only the operator-created
	// RUNTIME incidents; rebuilt by ApplyControl for ControlIncidents diagnostics. The Live
	// closure uses a separately compiled engine from one captured control revision.
	// atomic.Pointer because the per-blueprint tick goroutine reads it while ApplyControl swaps it.
	incidents []string
	rtEng     atomic.Pointer[shape.Engine]
	gpuTick   atomic.Pointer[gpuTickSnapshot] // immutable Live inputs for the current master cycle

	// res is the resolved declaration this runtime was built from; a live apply re-runs
	// blueprint.ValidateSet against every running blueprint's res. live/owner mark a blueprint
	// applied through the control plane (removable live); boot blueprints keep both zero.
	res   *blueprint.Resolved
	live  bool
	owner string
	// stop/done are set (under Runner.bpMu) when Run launches this blueprint's loop goroutine:
	// stop cancels only this loop and done closes once it has returned.
	stop context.CancelFunc
	done chan struct{}
}

type metricProducerSet struct {
	promRW                 string
	promRWAllowListVersion string
	promRWAllowListVariant string
	otlp                   string
}

// MetricSuppression is one explicit collector-boundary absence observation.
// Producer is the generic catalog-wired producer path, never a deployment ID.
type MetricSuppression struct {
	Name             string
	Producer         string
	AllowListVersion string
	AllowListVariant string
}

// scaledMinter applies a workload target's live replica ratio at the composition root, where the
// blueprint-owned target name and declared replica count are both available. Minters are required
// to be cadence-invariant (I10), so scaling tickSec preserves their stochastic rounding and mints
// fresh correlated identities rather than copying requests after the fact.
type scaledMinter struct {
	inner   ledger.Minter
	source  *scale.Source
	targets map[string]int
}

func (m *scaledMinter) Workload() string { return m.inner.Workload() }

func (m *scaledMinter) Mint(now time.Time, tickSec float64, eng *shape.Engine) []*ledger.Request {
	// A simple workload has one target. A service-graph workload exposes every internal service
	// target: one request is projected coherently through the whole graph, so an explicit service
	// scale changes mint volume rather than copying only that service's spans after correlation.
	// Multiple simultaneous overrides use their mean replica ratio; the ordinary one-target control
	// mutation therefore tracks its configured multiplier exactly without compounding graph nodes.
	ratioSum := 0.0
	overrides := 0
	for target, declared := range m.targets {
		current, ok := m.source.Lookup(target)
		if !ok {
			continue
		}
		if declared < 1 {
			declared = 1
		}
		ratioSum += float64(current) / float64(declared)
		overrides++
	}
	if overrides == 0 {
		return m.inner.Mint(now, tickSec, eng)
	}
	return m.inner.Mint(now, tickSec*ratioSum/float64(overrides), eng)
}

// fleetProvider composes the blueprint's standalone roster + dynamic mirror contributors into one
// provider. Returns nil when the blueprint declares no fleet collectors (so Run starts no controller).
func (bp *bpRuntime) fleetProvider() fleet.RosterProvider {
	if len(bp.fleetRoster) == 0 && len(bp.fleetMirror) == 0 {
		return nil
	}
	roster, mirror := bp.fleetRoster, bp.fleetMirror
	return func() []fleet.Collector {
		out := append([]fleet.Collector(nil), roster...)
		for _, m := range mirror {
			out = append(out, m()...)
		}
		return out
	}
}

// axisScopes lists the target names of an axis (for the Live closure's "<axis>:*" expansion).
func (bp *bpRuntime) axisScopes(axis failuremode.Axis) []string {
	var out []string
	for _, t := range bp.targets {
		if t.Axis == axis {
			out = append(out, t.Name)
		}
	}
	return out
}

// Runner drives N blueprints against one sink set.
type Runner struct {
	sinks Sinks
	reg   *core.Registry
	opts  Options
	// bps is the running blueprint set. It is replaced copy-on-write under bpMu (never mutated in
	// place), so a slice read via blueprintSet stays a valid immutable snapshot after unlock.
	bps  []*bpRuntime
	bpMu sync.RWMutex
	// host is the live loop lifetime of an in-progress Run/RunProducers (nil before Run). A
	// blueprint committed while host is open gets its own loop goroutine immediately.
	host *loopHost

	// liveMu serialises live apply/remove and the one-shot boot restore; applyMu serialises
	// ApplyControl against a live commit so a new blueprint never keeps a stale control snapshot.
	// Lock order: liveMu, then applyMu, then bpMu.
	liveMu       sync.Mutex
	applyMu      sync.Mutex
	restored     bool
	restoreSkips []LiveRestoreSkip

	// ctl is the latest applied control snapshot (atomic — read by the per-engine
	// Live hooks on the hot path and by the enabled() gate).
	ctl atomic.Pointer[control.State]

	// tickObs wraps every instance Tick/ProjectBatch for self-observability (nil = no-op direct
	// call). Set once at startup via SetTickObserver before Run/RunOnce; never mutated concurrently.
	tickObs TickFunc

	// cycleObs observes each completed per-blueprint master cycle (nil = no-op). Set once at startup
	// via SetCycleObserver before Run; read concurrently by the per-blueprint goroutines, never
	// mutated after Run starts (same set-once contract as tickObs).
	cycleObs CycleFunc

	// queues are the per-signal delivery queues that decouple sink delivery from the tick (I41).
	// Built once in New (before AddBlueprint), wired into each instance World by buildWorld, and
	// started/drained by Run / RunOnce.
	queues           queueSet
	legacyNativeLogs legacyLogHistory
	splitNativeLogs  bool                // under bpMu; aggregate history may contain tracked writes
	fleetControllers []*fleet.Controller // written before launch; read only after producer join

	// shapeWarnings accumulates per-blueprint shape-engine warnings (incident-schedule entries the
	// engine skipped during AddBlueprint) so the composition root can surface them as diagnostics.
	shapeMu       sync.Mutex
	shapeWarnings []ShapeWarning

	suppressionMu sync.Mutex
	suppressions  []MetricSuppression
}

// ShapeWarning is one shape-engine incident-schedule warning, tagged with its blueprint.
type ShapeWarning struct {
	Blueprint string
	Message   string
}

// ShapeWarnings returns the incident-schedule warnings collected across all added blueprints.
func (r *Runner) ShapeWarnings() []ShapeWarning {
	r.shapeMu.Lock()
	defer r.shapeMu.Unlock()
	return append([]ShapeWarning(nil), r.shapeWarnings...)
}

// blueprintSet returns the current running-set snapshot. The slice is never mutated after
// publication, so callers may range over it without holding bpMu.
func (r *Runner) blueprintSet() []*bpRuntime {
	r.bpMu.RLock()
	defer r.bpMu.RUnlock()
	return r.bps
}

// loopHost is one Run/RunProducers producer lifetime. wg joins every blueprint loop launched
// into it; closed (under Runner.bpMu) refuses further launches once Run is joining.
type loopHost struct {
	ctx    context.Context
	wg     sync.WaitGroup
	closed bool
}

// openHost publishes a producer lifetime and launches the current set in the same critical
// section, so a concurrent live removal either sees the launched loop (and joins it) or removes
// the blueprint before it can be launched.
func (r *Runner) openHost(ctx context.Context) *loopHost {
	r.bpMu.Lock()
	defer r.bpMu.Unlock()
	host := &loopHost{ctx: ctx}
	r.host = host
	r.seedPhasesFor(time.Now(), r.bps)
	for _, bp := range r.bps {
		r.launchLocked(host, bp)
	}
	return host
}

// launchLocked starts bp's loop goroutine in host. Caller holds bpMu for writing.
func (r *Runner) launchLocked(host *loopHost, bp *bpRuntime) {
	if host == nil || host.closed {
		return
	}
	ctx, cancel := context.WithCancel(host.ctx)
	done := make(chan struct{})
	bp.stop, bp.done = cancel, done
	host.wg.Add(1)
	go func() {
		defer host.wg.Done()
		defer close(done)
		defer cancel()
		r.blueprintLoop(ctx, bp)
	}()
}

// closeHost refuses further launches and joins every blueprint loop launched into host.
func (r *Runner) closeHost(host *loopHost) {
	r.bpMu.Lock()
	host.closed = true
	r.bpMu.Unlock()
	host.wg.Wait()
}

// New builds a runner. The registry is the explicit catalog assembled by the wiring
// pass (catalog.go).
func New(sinks Sinks, reg *core.Registry, opts Options) *Runner {
	opts.defaults()
	r := &Runner{sinks: sinks, reg: reg, opts: opts}
	r.buildQueues()
	return r
}

// AddBlueprint instantiates a resolved blueprint's BoM. Loud on unknown kinds,
// duplicate names, or Build errors.
func (r *Runner) AddBlueprint(res *blueprint.Resolved) error {
	for _, bp := range r.blueprintSet() {
		if bp.name == res.Name {
			return fmt.Errorf("runner: blueprint %q already added", res.Name)
		}
	}
	bp, warnings, err := r.buildBlueprint(res)
	if err != nil {
		return err
	}
	r.applyMu.Lock()
	defer r.applyMu.Unlock()
	return r.commitBlueprint(bp, warnings)
}

// commitBlueprint publishes a built blueprint into the running set, applies the current control
// snapshot to it and, when a Run is in progress, launches its loop. Caller holds applyMu.
func (r *Runner) commitBlueprint(bp *bpRuntime, warnings []ShapeWarning) error {
	r.bpMu.Lock()
	for _, existing := range r.bps {
		if existing.name == bp.name {
			r.bpMu.Unlock()
			return fmt.Errorf("runner: blueprint %q already added", bp.name)
		}
	}
	next := make([]*bpRuntime, len(r.bps), len(r.bps)+1)
	copy(next, r.bps)
	r.bps = append(next, bp)
	r.splitNativeLogs = r.splitNativeLogs || len(bp.logSchedules) > 0
	st := r.ctl.Load()
	syncLogGenerations(bp, st)
	if st != nil {
		r.applyControlTo(bp, *st)
	}
	if r.host != nil && !r.host.closed {
		now := time.Now()
		for _, bc := range bp.constructs {
			bc.nextDue = nextPhaseDue(now, bc.name, bc.interval)
		}
		for _, bw := range bp.workloads {
			bw.nextDue = nextPhaseDue(now, bw.workload.Name(), bw.interval)
		}
		r.launchLocked(r.host, bp)
	}
	r.bpMu.Unlock()
	if len(warnings) > 0 {
		r.shapeMu.Lock()
		r.shapeWarnings = append(r.shapeWarnings, warnings...)
		r.shapeMu.Unlock()
	}
	return nil
}

// buildBlueprint instantiates a resolved blueprint's BoM without publishing it: nothing it builds
// is reachable from the running set, the sinks or the fleet roster until commitBlueprint.
func (r *Runner) buildBlueprint(res *blueprint.Resolved) (*bpRuntime, []ShapeWarning, error) {
	metricInterval, highDPM, err := r.blueprintMetricInterval(res)
	if err != nil {
		return nil, nil, err
	}
	var eng *shape.Engine
	if len(res.Regions) > 0 {
		regions := make([]shape.Region, len(res.Regions))
		for i, r := range res.Regions {
			regions[i] = shape.Region{Name: r.Name, Timezone: r.Timezone, Weight: r.Weight}
		}
		eng = shape.NewWithRegions(regions, res.Incidents)
	} else {
		eng = shape.New(res.Timezone, res.Incidents)
	}
	var warnings []ShapeWarning
	for _, w := range eng.Warnings() {
		warnings = append(warnings, ShapeWarning{Blueprint: res.Name, Message: w})
	}
	led := ledger.New(eng, 0, 0)
	led.SetTickSeconds(r.opts.MasterTick.Seconds())
	bp := &bpRuntime{
		name:      res.Name,
		label:     res.Label,
		source:    res.Source,
		meta:      res.Metadata,
		envMeta:   res.Environments,
		eng:       eng,
		ledger:    led,
		budget:    newSeriesBudget(res.SeriesBudget),
		scenarios: res.Scenarios,
		targets:   res.Targets,
		scale:     scale.New(),
		incidents: res.Incidents,
		res:       res,
	}

	// Control-plane Live seam (assigned AFTER bp exists — the closure captures bp). It unions, for
	// one mode: (a) the ad-hoc failure knob for that mode, and (b) every effect naming that mode in
	// an ACTIVE scenario defined in THIS blueprint. Either source's scope may be a bare target name,
	// "" (un-scoped — matches the mode's sole axis via scopeMatch), or "<axis>:*" (expanded here
	// against bp.targets). The scheduled incident windows are layered separately by the engine.
	bp.eng.Live = func(mode string) []shape.LiveFailure {
		capture := bp.gpuTick.Load()
		if capture == nil {
			// Before the first tick, diagnostic callers retain live evaluation.
			// Once prepared, no per-consumer control reload or wall clock occurs.
			capture = r.captureGPUControl(bp, time.Now())
		}
		return bp.gpuLiveFailures(capture, mode)
	}

	for _, ci := range res.Constructs {
		reg, ok := r.reg.Construct(ci.Kind)
		if !ok {
			return nil, nil, fmt.Errorf("runner: blueprint %q construct %q: kind %q not registered", res.Name, ci.Name, ci.Kind)
		}
		c, err := reg.Build(ci.Config, ci.Fixtures)
		if err != nil {
			return nil, nil, fmt.Errorf("runner: blueprint %q construct %q (%s): %w", res.Name, ci.Name, ci.Kind, err)
		}
		if r.opts.AgentOTLP && !agentSignals(c.Signals()) {
			return nil, nil, fmt.Errorf("agent-otlp: construct %q requires another transport", ci.Name)
		}
		// Fleet Management: derive the FM-registration roster from the same seed/cluster/perOS the
		// fleetmgmt construct uses (fleetmgmt.Build), so the registered identities are byte-identical
		// to the emitted collector_id/instance labels. The roster derivation is pure; the controller
		// that consumes it is launched lazily in Run only when Options.Fleet.FMURL is set.
		if ci.Kind == fleetmgmt.Kind {
			fcfg, ok := ci.Config.(*fleetmgmt.Config)
			if !ok {
				return nil, nil, fmt.Errorf("runner: blueprint %q construct %q: fleet_management config %T, want *fleetmgmt.Config", res.Name, ci.Name, ci.Config)
			}
			seed, cluster := "", ""
			var cl *fixture.Cluster
			if ci.Fixtures != nil {
				seed = ci.Fixtures.Seed
				cl = ci.Fixtures.Cluster
				if cl != nil {
					cluster = cl.Name
				}
			}
			if cl != nil && cl.K8sMonitoring.Enabled && cl.K8sMonitoring.FleetManagement {
				// k8s-mirror instance: recompute the roster from the cluster's live node set each
				// call, via the SAME *scale.Source the construct reads (bp.scale → World.Scaling),
				// so registration and metrics agree byte-for-byte and churn together.
				clCaptured, src := cl, bp.scale
				bp.fleetMirror = append(bp.fleetMirror, func() []fleet.Collector {
					nodes := fixture.LiveNodes(clCaptured, src.Count)
					return fleetmgmt.K8sRoster(clCaptured.Seed, "", clCaptured.Name, "", nodes, clCaptured.K8sMonitoring)
				})
			} else {
				// Standalone (non-k8s) machine roster — fixed at AddBlueprint.
				bp.fleetRoster = append(bp.fleetRoster, fleetmgmt.Roster(seed, cluster, fcfg.CollectorsPerOS)...)
			}
		}

		label := ""
		if reg.Scope == core.ScopeBlueprint {
			label = res.Label
		}
		identity := queryIdentity(reg.Scope, res.Label, ci.Fixtures)
		metricIdentities, err := queryMetricIdentities(reg.Scope, identity, reg.MetricQueryLabels)
		if err != nil {
			return nil, nil, fmt.Errorf("runner: blueprint %q construct %q: %w", res.Name, ci.Name, err)
		}
		producers, err := resolveMetricProducers(ci.Kind, ci.Config, c.Signals(), reg.MetricProducer, reg.OTLPMetricProducer, reg.MetricAllowListProvenance)
		if err != nil {
			return nil, nil, fmt.Errorf("runner: blueprint %q construct %q: %w", res.Name, ci.Name, err)
		}
		world, inv := r.buildWorld(bp, ci.Kind, ci.Name, c.Signals(), label, identity, metricIdentities, nil, producers)
		bc := &boundConstruct{
			name:      ci.Name,
			kind:      ci.Kind,
			construct: c,
			world:     world,
			inv:       inv,
			interval:  r.instanceMetricInterval(res.Name, ci.Name, c.Signals(), c.Interval(), metricInterval, highDPM),
			signals:   slices.Clone(c.Signals()),
		}
		if err := bindGraph2otelAreas(bc); err != nil {
			return nil, nil, fmt.Errorf("runner: blueprint %q construct %q: %w", res.Name, ci.Name, err)
		}
		if source, ok := c.(core.NativeLogScheduler); ok {
			if schedule := source.NativeLogSchedule(); !schedule.IsZero() {
				if schedule.Key == "" || schedule.Period <= 0 || schedule.NotBefore == nil || !slices.Contains(bc.signals, core.OTLPLogs) {
					return nil, nil, fmt.Errorf("runner: blueprint %q construct %q: invalid native log schedule", res.Name, ci.Name)
				}
				bc.logSchedule = schedule
				bp.logSchedules = append(bp.logSchedules, bc)
				if w, ok := world.OTLPLogs.(*stampedOTLPLogs); ok {
					w.scheduled = true
				}
			}
		}
		bp.constructs = append(bp.constructs, bc)
	}

	for _, wi := range res.Workloads {
		wreg, ok := r.reg.Workload(wi.Kind)
		if !ok {
			return nil, nil, fmt.Errorf("runner: blueprint %q workload %q: kind %q not registered", res.Name, wi.Name, wi.Kind)
		}
		var rum core.RUMSink
		if wi.RUM {
			if r.sinks.RUM != nil {
				// Hand the workload the decoupled delivery queue (built in buildQueues when a RUM
				// sink is present), not the raw Faro sink: ProjectBatch enqueues and a background
				// sender ships, so a transient Faro-collector POST failure becomes an async push
				// error/retry instead of failing the construct tick (mirrors the other four sinks).
				rum = r.queues.RUM
			} else {
				log.Printf("runner: blueprint %q workload %q declares rum but no Faro credentials are configured — RUM disabled", res.Name, wi.Name)
			}
		}
		binding := structuralWorkloadBinding(res, wi)
		binding.RUM = rum
		w, err := wreg.Build(wi.Config, binding)
		if err != nil {
			return nil, nil, fmt.Errorf("runner: blueprint %q workload %q (%s): %w", res.Name, wi.Name, wi.Kind, err)
		}
		if r.opts.AgentOTLP && (wi.RUM || !agentSignals(w.Signals())) {
			return nil, nil, fmt.Errorf("agent-otlp: workload %q requires another transport", wi.Name)
		}
		scaleTargets := map[string]int{wi.Name: wi.Replicas}
		if sw, ok := w.(interface{ ScaleTargets() map[string]int }); ok {
			if declared := sw.ScaleTargets(); len(declared) > 0 {
				scaleTargets = declared
			}
		}
		led.AddMinter(&scaledMinter{inner: w.Minter(), source: bp.scale, targets: scaleTargets})
		wlabel := res.Label // workload signals are blueprint-scoped by default…
		if wreg.Scope == core.ScopeSubstrate {
			wlabel = "" // …except substrate-scoped workloads (ai_agent/sigil): no blueprint label
		}
		identity := queryIdentity(wreg.Scope, res.Label, &fixture.Set{Cluster: wi.Cluster})
		metricIdentities, err := queryMetricIdentities(wreg.Scope, identity, wreg.MetricQueryLabels)
		if err != nil {
			return nil, nil, fmt.Errorf("runner: blueprint %q workload %q: %w", res.Name, wi.Name, err)
		}
		producers, err := resolveMetricProducers(wi.Kind, wi.Config, w.Signals(), wreg.MetricProducer, wreg.OTLPMetricProducer, nil)
		if err != nil {
			return nil, nil, fmt.Errorf("runner: blueprint %q workload %q: %w", res.Name, wi.Name, err)
		}
		wworld, winv := r.buildWorld(bp, wi.Kind, wi.Name, w.Signals(), wlabel, identity, metricIdentities, led, producers)
		bp.workloads = append(bp.workloads, &boundWorkload{
			workload: w,
			kind:     wi.Kind,
			world:    wworld,
			inv:      winv,
			interval: r.instanceMetricInterval(res.Name, wi.Name, w.Signals(), w.Interval(), metricInterval, highDPM),
			rum:      rum != nil,
			signals:  slices.Clone(w.Signals()),

			rumDeclared: wi.RUM,
		})
	}

	if highDPM && metricInterval < r.opts.MinMetricInterval {
		bp.costProjection = projectHighDPMCost(bp, res.SeriesBudget, metricInterval)
		p := bp.costProjection
		if p.Unbounded {
			log.Printf("runner: blueprint %q high-DPM projection: metric_instances=%d metric_interval=%s projected_series=unbounded projected_dpm=unbounded dpm_per_series=%g", bp.name, p.MetricInstances, p.MetricInterval, p.DPMPerSeries)
		} else {
			log.Printf("runner: blueprint %q high-DPM projection: metric_instances=%d metric_interval=%s projected_series=%d projected_dpm=%g dpm_per_series=%g", bp.name, p.MetricInstances, p.MetricInterval, p.ProjectedSeries, p.ProjectedDPM, p.DPMPerSeries)
		}
	}

	return bp, warnings, nil
}

func projectHighDPMCost(bp *bpRuntime, seriesBudget int, interval time.Duration) *control.BlueprintCostProjection {
	metricInstances := 0
	totalDPMPerInstanceSeries := 0.0
	for _, bc := range bp.constructs {
		if slices.Contains(bc.construct.Signals(), core.Metrics) || slices.Contains(bc.construct.Signals(), core.OTLPMetrics) {
			metricInstances++
			totalDPMPerInstanceSeries += float64(time.Minute) / float64(bc.interval)
		}
	}
	for _, bw := range bp.workloads {
		if slices.Contains(bw.workload.Signals(), core.Metrics) || slices.Contains(bw.workload.Signals(), core.OTLPMetrics) {
			metricInstances++
			totalDPMPerInstanceSeries += float64(time.Minute) / float64(bw.interval)
		}
	}
	dpmPerSeries := 0.0
	if metricInstances > 0 {
		// A projected series is distributed across the metric-bearing instances. Summing their
		// actual effective rates before averaging preserves today's result when every instance
		// runs at the floor without pretending a legitimately slower instance runs that fast.
		dpmPerSeries = totalDPMPerInstanceSeries / float64(metricInstances)
	}
	p := &control.BlueprintCostProjection{
		MetricInstances: metricInstances,
		MetricInterval:  interval.String(),
		DPMPerSeries:    dpmPerSeries,
		Unbounded:       seriesBudget <= 0,
	}
	if metricInstances == 0 {
		p.Unbounded = false
		return p
	}
	if p.Unbounded {
		return p
	}
	// SeriesBudget is shared by the blueprint and reset every fixed minute. This projection is
	// therefore the maximum stable series set that can receive every scheduled point for the full
	// minute. A cadence that does not divide one minute can schedule ceil(DPM) samples in a window,
	// so capacity uses that ceiling while the displayed DPM remains the average rate.
	samplesPerBudgetWindow := math.Ceil(dpmPerSeries)
	p.ProjectedSeries = int(float64(seriesBudget) / samplesPerBudgetWindow)
	p.ProjectedDPM = float64(p.ProjectedSeries) * dpmPerSeries
	return p
}

// buildWorld wires the writers an instance declared — nothing more (the framework
// only asks for what Signals() promises). label "" = substrate (no stamping).
// kind/name identify the instance for the internal emission inventory (never stamped on the wire).
func queryIdentity(scope core.Scope, blueprintLabel string, fixtures *fixture.Set) *control.QueryIdentity {
	if scope == core.ScopeBlueprint {
		return &control.QueryIdentity{Scope: "blueprint", Labels: map[string]string{"blueprint": blueprintLabel}}
	}
	if fixtures != nil && fixtures.Cluster != nil {
		return &control.QueryIdentity{Scope: "substrate", Labels: map[string]string{
			"cluster": fixtures.Cluster.Name, "k8s_cluster_name": fixtures.Cluster.Name,
		}}
	}
	return nil
}

func queryMetricIdentities(scope core.Scope, base *control.QueryIdentity, declarations map[string][]string) (map[string]*control.QueryIdentity, error) {
	if len(declarations) == 0 {
		return nil, nil
	}
	queryScope := "substrate"
	if scope == core.ScopeBlueprint {
		queryScope = "blueprint"
	}
	out := make(map[string]*control.QueryIdentity, len(declarations))
	for family, keys := range declarations {
		if strings.TrimSpace(family) == "" {
			return nil, fmt.Errorf("metric query identity has a blank family")
		}
		labels := make(map[string]string, len(keys))
		for _, key := range keys {
			if base == nil {
				return nil, fmt.Errorf("metric query identity for %q selects %q without a default identity", family, key)
			}
			value, ok := base.Labels[key]
			if !ok {
				return nil, fmt.Errorf("metric query identity for %q selects undeclared label %q", family, key)
			}
			labels[key] = value
		}
		out[family] = &control.QueryIdentity{Scope: queryScope, Labels: labels}
	}
	return out, nil
}

func resolveMetricProducers(kind string, cfg any, signals []core.SignalClass, metric, native func(any) string, allowList func(any) (string, string)) (metricProducerSet, error) {
	var out metricProducerSet
	if slices.Contains(signals, core.Metrics) {
		if metric == nil {
			return out, fmt.Errorf("metric producer is not declared for kind %q", kind)
		}
		out.promRW = strings.TrimSpace(metric(cfg))
		if out.promRW == "" {
			return out, fmt.Errorf("metric producer resolved empty for kind %q", kind)
		}
		if allowList != nil {
			out.promRWAllowListVersion, out.promRWAllowListVariant = allowList(cfg)
			if (out.promRWAllowListVersion == "") != (out.promRWAllowListVariant == "") {
				return out, fmt.Errorf("metric allow-list provenance is incomplete for kind %q", kind)
			}
		}
	}
	if slices.Contains(signals, core.OTLPMetrics) {
		if native == nil {
			return out, fmt.Errorf("OTLP metric producer is not declared for kind %q", kind)
		}
		out.otlp = strings.TrimSpace(native(cfg))
		if out.otlp == "" {
			return out, fmt.Errorf("OTLP metric producer resolved empty for kind %q", kind)
		}
	}
	return out, nil
}

func (r *Runner) recordMetricSuppression(suppression MetricSuppression) {
	if suppression.Name == "" || suppression.Producer == "" || suppression.AllowListVersion == "" || suppression.AllowListVariant == "" {
		return
	}
	r.suppressionMu.Lock()
	defer r.suppressionMu.Unlock()
	if !slices.Contains(r.suppressions, suppression) {
		r.suppressions = append(r.suppressions, suppression)
	}
}

// MetricSuppressions returns a stable snapshot for dry-run inventory export.
func (r *Runner) MetricSuppressions() []MetricSuppression {
	r.suppressionMu.Lock()
	defer r.suppressionMu.Unlock()
	out := append([]MetricSuppression(nil), r.suppressions...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		if out[i].Producer != out[j].Producer {
			return out[i].Producer < out[j].Producer
		}
		if out[i].AllowListVersion != out[j].AllowListVersion {
			return out[i].AllowListVersion < out[j].AllowListVersion
		}
		return out[i].AllowListVariant < out[j].AllowListVariant
	})
	return out
}

func (r *Runner) buildWorld(bp *bpRuntime, kind, name string, signals []core.SignalClass, label string, identity *control.QueryIdentity, metricIdentities map[string]*control.QueryIdentity, led *ledger.Ledger, producers metricProducerSet) (*core.World, *constructInv) {
	inv := newConstructInv(bp.name, kind, name, identity, metricIdentities)
	w := &core.World{Shape: bp.eng, Ledger: led, Scaling: bp.scale}
	// Wire the stamped writers at the delivery QUEUES (decorators of the raw sinks), not the
	// raw sinks — so Write enqueues and background senders ship (I41). Gated on the raw sink's
	// presence (the queue is non-nil iff its raw sink is).
	if slices.Contains(signals, core.Metrics) && r.sinks.Metrics != nil {
		w.Metrics = &stampedMetrics{sink: r.queues.Metrics, label: label, bp: bp.name, budget: bp.budget, inv: inv, producer: producers.promRW, allowListVersion: producers.promRWAllowListVersion, allowListVariant: producers.promRWAllowListVariant, recordSuppression: r.recordMetricSuppression}
	}
	if slices.Contains(signals, core.Logs) && r.sinks.Logs != nil {
		w.Logs = &stampedLogs{sink: r.queues.Logs, label: label, inv: inv}
	}
	if slices.Contains(signals, core.Traces) && r.sinks.Traces != nil {
		w.Traces = &stampedTraces{sink: r.queues.Traces, label: label, inv: inv}
	}
	if slices.Contains(signals, core.PyroscopeProfiles) && r.sinks.Profiles != nil {
		w.Pyroscope = &stampedProfiles{sink: r.queues.Profiles, label: label}
	}
	if slices.Contains(signals, core.OTLPMetrics) && r.sinks.OTLPMetrics != nil {
		w.OTLPMetrics = &stampedOTLPMetrics{sink: r.queues.OTLPMetrics, label: label, bp: bp.name, budget: bp.budget, producer: producers.otlp, inv: inv}
	}
	if slices.Contains(signals, core.OTLPLogs) && r.sinks.OTLPLogs != nil {
		w.OTLPLogs = &stampedOTLPLogs{sink: r.queues.OTLPLogs, label: label, dryRun: r.opts.DryRun, legacy: r.legacyNativeLogs.record}
	}
	if slices.Contains(signals, core.Sigil) && r.sinks.Sigil != nil {
		// Substrate-scoped: no blueprint stamping (the ingest proto has no label field). The queue
		// itself satisfies core.SigilWriter; ship batches straight through.
		w.Sigil = r.queues.Sigil
	}
	return w, inv
}

func (r *Runner) blueprintMetricInterval(res *blueprint.Resolved) (time.Duration, bool, error) {
	if res.HighDPM == nil {
		return r.opts.MinMetricInterval, false, nil
	}
	if err := blueprint.ValidateRuntime(res, blueprint.RuntimeLimits{
		MasterTick: r.opts.MasterTick, MaxDPMPerSeries: r.opts.MaxDPMPerSeries,
	}); err != nil {
		return 0, false, fmt.Errorf("runner: %w", err)
	}
	return res.HighDPM.MetricInterval, true, nil
}

func (r *Runner) instanceMetricInterval(bp, name string, signals []core.SignalClass, iv, floor time.Duration, highDPM bool) time.Duration {
	metricBearing := slices.Contains(signals, core.Metrics) || slices.Contains(signals, core.OTLPMetrics)
	if !metricBearing {
		return iv
	}
	if iv < floor {
		if highDPM {
			log.Printf("runner: blueprint %q instance %q metric interval %v below explicit high_dpm floor %v — clamped", bp, name, iv, floor)
		} else {
			log.Printf("runner: blueprint %q instance %q interval %v below the %v DPM floor — clamped", bp, name, iv, floor)
		}
		return floor
	}
	if iv <= r.opts.MinMetricInterval {
		return floor
	}
	return iv
}

const seriesBudgetWindow = time.Minute

func (bp *bpRuntime) resetBudgetWindow(now time.Time) {
	if bp.budgetWindowStart.IsZero() {
		bp.budgetWindowStart = now
	} else {
		elapsed := now.Sub(bp.budgetWindowStart)
		if elapsed < seriesBudgetWindow {
			return
		}
		// Advance to the latest full boundary so late ticks keep the original cadence.
		bp.budgetWindowStart = bp.budgetWindowStart.Add(elapsed.Truncate(seriesBudgetWindow))
	}
	bp.budget.reset()
}

// phaseOffset returns a deterministic per-instance epoch phase in [0, interval) derived from the
// instance name. Without it Run seeds every instance nextDue=now, so instances sharing the DPM-floor
// interval re-synchronise onto the SAME master tick every interval and run a whole window's heavy work
// in a single cycle — overrunning MasterTick and coalescing (dropping) the next fires. Spreading the
// first due time across the interval keeps per-tick work flat and mirrors real fleets, which never
// scrape in lockstep. Name-hashed (not rand) so cadence is reproducible and testable.
func phaseOffset(name string, interval time.Duration) time.Duration {
	if interval <= 0 {
		return 0
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(name))
	return time.Duration(h.Sum64() % uint64(interval))
}

// nextPhaseDue returns the first epoch-anchored phase at or after now. It depends
// only on wall clock, name and interval, so restarts and HA handoffs share a cadence.
func nextPhaseDue(now time.Time, name string, interval time.Duration) time.Time {
	if interval <= 0 {
		return now
	}
	remainder := time.Duration(now.UnixNano() % int64(interval))
	if remainder < 0 {
		remainder += interval
	}
	wait := phaseOffset(name, interval) - remainder
	if wait < 0 {
		wait += interval
	}
	return now.Round(0).Add(wait)
}

// seedPhases sets each instance's first nextDue to its next epoch-anchored phase.
// Called once at the top of Run so the live loop starts already de-synchronised.
// RunOnce does not consult nextDue (it ticks every instance unconditionally), so
// the -once -dump inventory is unaffected.
func (r *Runner) seedPhases(now time.Time) {
	r.seedPhasesFor(now, r.blueprintSet())
}

func (r *Runner) seedPhasesFor(now time.Time, set []*bpRuntime) {
	for _, bp := range set {
		for _, bc := range bp.constructs {
			bc.nextDue = nextPhaseDue(now, bc.name, bc.interval)
		}
		for _, bw := range bp.workloads {
			bw.nextDue = nextPhaseDue(now, bw.workload.Name(), bw.interval)
		}
	}
}

// MasterTick runs one fast tick for every blueprint: mint the batch, hand each
// workload EXACTLY its own requests (exactly-once trace/log projection — I10).
// Used by RunOnce and external callers; Run uses the per-blueprint masterTickOne on its own goroutines.
func (r *Runner) MasterTick(ctx context.Context, now time.Time) error {
	if err := r.admitProduction(ctx); err != nil {
		return err
	}
	// Ensure the delivery-queue senders are running: MasterTick enqueues (workload projection),
	// and a standalone caller (outside Run/RunOnce) would otherwise block on a full buffer with
	// nothing draining it. Idempotent — the live loop and RunOnce have already started them.
	r.startQueues()
	var errs []error
	for _, bp := range r.blueprintSet() {
		if !r.enabled(bp.name) {
			continue
		}
		if err := r.masterTickOne(ctx, bp, now); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// advanceCausal advances every causal consumer of one blueprint (internal/causal) to this master
// tick, before mint, whatever each consumer's own cadence: every consumer then samples live
// faults at the same instants, so their independently compiled models agree at every grid point
// (ARCHITECTURE I42). Consumers also advance idempotently in their own Tick.
func (r *Runner) advanceCausal(bp *bpRuntime, now time.Time) {
	for _, bc := range bp.constructs {
		if a, ok := bc.construct.(causal.Advancer); ok {
			a.AdvanceCausal(now, bp.eng)
		}
	}
	for _, bw := range bp.workloads {
		if a, ok := bw.workload.(causal.Advancer); ok {
			a.AdvanceCausal(now, bp.eng)
		}
	}
}

// The blueprint shape engine is the causal model's clock.
var _ causal.Clock = (*shape.Engine)(nil)

// masterTickOne mints ONE blueprint's batch and hands each of its workloads EXACTLY its own requests
// (exactly-once trace/log projection — I10). It is the single-blueprint slice of MasterTick: called
// serially by MasterTick (RunOnce) and concurrently — one goroutine per blueprint — by Run. The
// caller gates on enabled() before calling.
func (r *Runner) masterTickOne(ctx context.Context, bp *bpRuntime, now time.Time) error {
	// Prepare even when Mint returns no requests; all due consumers share it.
	r.prepareGPUTick(bp, now)
	// Pod lifecycle is a composition concern because the k8s substrate and workload resources
	// share the resolved cluster placement. Advance it before mint/projection so traces and the
	// construct's metrics/logs retire the same identity in this master cycle.
	for _, bc := range bp.constructs {
		if preparer, ok := bc.construct.(interface{ PreparePodLifecycle(time.Time) }); ok {
			preparer.PreparePodLifecycle(now)
		}
	}
	r.advanceCausal(bp, now)
	batch := bp.ledger.Mint(now)
	if len(batch) == 0 {
		return nil
	}
	byWorkload := map[string][]*ledger.Request{}
	for _, req := range batch {
		byWorkload[req.Workload] = append(byWorkload[req.Workload], req)
	}
	var errs []error
	for _, bw := range bp.workloads {
		own := byWorkload[bw.workload.Name()]
		if len(own) == 0 {
			continue
		}
		err := r.observeTick(ctx, bp.name, bw.kind, bw.workload.Name(), func(ctx context.Context) error {
			return bw.workload.ProjectBatch(ctx, now, bw.world, own)
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("blueprint %q workload %q ProjectBatch: %w", bp.name, bw.workload.Name(), err))
		}
	}
	return errors.Join(errs...)
}

// RunOnce drives one complete cycle at now (the -once verification mode): budget
// reset, one master tick, one metric Tick for every instance.
func (r *Runner) RunOnce(ctx context.Context, now time.Time) error {
	if err := r.admitProduction(ctx); err != nil {
		return err
	}
	var errs []error
	// Freeze cycle eligibility before projection can receive a control update.
	// A newly enabled blueprint must not enter only the metric stage with an
	// old (or absent) master snapshot. Its next cycle will prepare normally.
	r.startQueues()
	var eligible []*bpRuntime
	for _, bp := range r.blueprintSet() {
		bp.resetBudgetWindow(now)
		if r.enabled(bp.name) {
			eligible = append(eligible, bp)
		}
	}
	for _, bp := range eligible {
		if err := r.masterTickOne(ctx, bp, now); err != nil {
			errs = append(errs, err)
		}
	}
	for _, bp := range eligible {
		for _, bc := range bp.constructs {
			if !r.constructEnabled(bp.name, bc.kind, bc.name) {
				continue
			}
			err := r.tickConstruct(ctx, bp, bc, now, time.Time{}, time.Time{})
			if err != nil {
				errs = append(errs, fmt.Errorf("blueprint %q construct %q Tick: %w", bp.name, bc.name, err))
			}
		}
		for _, bw := range bp.workloads {
			bw.world.EmitSpanMetrics = r.spanMetricsEnabled(bp.name)
			err := r.observeTick(ctx, bp.name, bw.kind, bw.workload.Name(), func(ctx context.Context) error {
				return bw.workload.Tick(ctx, now, bw.world)
			})
			if err != nil {
				errs = append(errs, fmt.Errorf("blueprint %q workload %q Tick: %w", bp.name, bw.workload.Name(), err))
			}
		}
	}
	// Synchronously flush all enqueued series before returning so -once delivery is complete
	// and deterministic. Flush keeps the queues reusable and surfaces sink push errors (which
	// no longer propagate through the now-async stamped Write).
	flushCtx, cancel := context.WithTimeout(context.Background(), r.opts.SendDrainDeadline)
	defer cancel()
	if err := r.Flush(flushCtx); err != nil {
		errs = append(errs, fmt.Errorf("delivery flush: %w", err))
	}
	return errors.Join(errs...)
}

// Run drives the live loop until ctx is done. Each blueprint runs on its OWN goroutine with its own
// master + budget-reset tickers, so a slow or hung sink push on one blueprint can never delay
// another's cadence (true per-blueprint isolation — blueprints share nothing but the
// concurrency-safe sinks). Per-tick work is bounded by Options.TickTimeout; coalesced (dropped)
// ticks and per-cycle wall-clock are surfaced via the CycleFunc seam. RunOnce stays serial.
func (r *Runner) Run(ctx context.Context) error {
	if err := r.admitProduction(ctx); err != nil {
		return err
	}

	var wg sync.WaitGroup
	// Start the delivery queues FIRST so their senders are draining before any blueprint tick
	// enqueues. Each q.Run blocks until ctx is done, then drains within SendDrainDeadline, so
	// wg.Wait below also waits for the final flush on shutdown.
	for _, q := range r.eachQueue() {
		wg.Add(1)
		go func(q drainable) { defer wg.Done(); q.Run(ctx, r.opts.SendDrainDeadline) }(q)
	}
	r.launchProducers(ctx, &wg)
	wg.Wait()
	return ctx.Err()
}

// launchProducers opens the live loop host, starts one loop per running blueprint (a blueprint
// applied live afterwards is launched by its commit) plus the fleet controller, and joins them
// all before returning, so a Run never returns with a blueprint loop still producing.
func (r *Runner) launchProducers(ctx context.Context, wg *sync.WaitGroup) {
	host := r.openHost(ctx)
	r.startFleetControllers(ctx, wg)
	wg.Wait()
	r.closeHost(host)
}

// startFleetControllers launches one aggregate fleet.Controller for the selected
// fleet_management roster, registering its fake collectors with the FM API and heartbeating them
// until ctx is cancelled (each Start then unregisters and returns). Each controller runs on the
// same waitgroup as the blueprint loops so Run blocks until they have all cleanly shut down.
//
// When Options.Fleet.FMURL is empty, registration is disabled: the collectors still emit metrics
// (the construct ticks regardless), so this logs once and starts nothing — metrics-only mode.
// RunProducers starts the queues on an independent delivery lifetime and joins all
// producers before returning. The HA coordinator then drains and positively joins senders.
func (r *Runner) RunProducers(ctx, deliveryCtx context.Context) error {
	if err := r.admitProduction(ctx); err != nil {
		return err
	}
	for _, q := range r.eachQueue() {
		q.StartContext(deliveryCtx)
	}
	if err := r.admitProduction(ctx); err != nil {
		return err
	}
	var wg sync.WaitGroup
	r.launchProducers(ctx, &wg)
	return ctx.Err()
}
func (r *Runner) admitProduction(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.opts.Gate.Role() != ha.RoleLeader {
		return ha.ErrNotLeader
	}
	return nil
}

func (r *Runner) startFleetControllers(ctx context.Context, wg *sync.WaitGroup) {
	if r.opts.Fleet.FMURL == "" {
		// Log the metrics-only fallback at most ONCE (not per blueprint) — the message is a
		// global "you declared fleet but configured no FM endpoint" hint, so the first
		// roster-bearing blueprint triggers it and we return without starting any controller.
		for _, bp := range r.blueprintSet() {
			if bp.fleetProvider() != nil {
				log.Printf("runner: fleet_management declared but GC_FM_URL unset — collectors emit metrics only (no FM registration)")
				return
			}
		}
		return
	}
	// One owner of the persisted set: a blueprint-local diff must never retire a sibling.
	// Even an empty selected roster reconciles IDs left by removed blueprints.
	fleetCfg := r.opts.Fleet
	callerPaused := fleetCfg.Paused
	fleetCfg.Paused = func() bool { return r.fleetKindDisabled() || (callerPaused != nil && callerPaused()) }
	controller := fleet.NewController(fleetCfg)
	r.fleetControllers = append(r.fleetControllers, controller)
	wg.Add(1)
	go func() {
		defer wg.Done()
		controller.StartDynamic(ctx, r.selectedFleetProvider())
	}()
}

// fleetKindDisabled reports whether the fleet_management kind is currently disabled. The Fleet
// controller is paused (not torn down) while it is: no request of any kind, registered collectors
// left in place, heartbeats resume when the kind is enabled again. Teardown stays UnregisterFleet.
func (r *Runner) fleetKindDisabled() bool {
	st := r.ctl.Load()
	return st != nil && slices.Contains(st.DisabledKinds, fleetmgmt.Kind)
}

// The provider reads the running set on every call, so a blueprint applied or removed live joins
// or leaves the registered roster on the controller's next reconcile.
func (r *Runner) selectedFleetProvider() fleet.RosterProvider {
	return func() []fleet.Collector {
		var providers []fleet.RosterProvider
		for _, bp := range r.blueprintSet() {
			if provider := bp.fleetProvider(); provider != nil {
				providers = append(providers, provider)
			}
		}
		var out []fleet.Collector
		seen := map[string]bool{}
		for _, provider := range providers {
			for _, col := range provider() {
				if !seen[col.ID] {
					out = append(out, col)
					seen[col.ID] = true
				}
			}
		}
		return out
	}
}

// UnregisterFleet tears down exactly the selected roster, including dynamic mirror collectors.
// It does not register, heartbeat, emit telemetry, or delete unselected persisted IDs.
func (r *Runner) UnregisterFleet(ctx context.Context) error {
	return fleet.NewController(r.opts.Fleet).Unregister(ctx, r.selectedFleetProvider()())
}

// blueprintLoop is the goroutine body for one blueprint. It owns bp exclusively for the lifetime of
// Run (no other goroutine touches bp's runtime state), so its construct/workload nextDue mutations
// and per-blueprint budget reset need no locking. It stops when ctx is cancelled (Run ending, or
// a live removal of this one blueprint).
func (r *Runner) blueprintLoop(ctx context.Context, bp *bpRuntime) {

	master := time.NewTicker(r.opts.MasterTick)
	defer master.Stop()
	// SeriesBudget is per fixed minute, not per DPM-floor window. Keeping this ticker independent
	// of high_dpm.metric_interval prevents a 10s blueprint from receiving six times the series
	// allowance of an otherwise identical 60s blueprint.
	bp.resetBudgetWindow(time.Now())
	budgetReset := time.NewTicker(seriesBudgetWindow)
	defer budgetReset.Stop()

	lastTick := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case t := <-budgetReset.C:
			bp.resetBudgetWindow(t)
		case t := <-master.C:
			if err := r.admitProduction(ctx); err != nil {
				return
			}
			if !r.enabled(bp.name) {
				lastTick = t
				continue
			}
			// Dropped-tick detection: a time.Ticker silently coalesces fires when a cycle overruns
			// the period. The gap since the previous handled tick reveals how many were dropped — the
			// failure mode that silently undercounts synthetic volume (each missed tick = a missed Mint).
			dropped := 0
			if r.opts.MasterTick > 0 {
				if d := int(t.Sub(lastTick)/r.opts.MasterTick) - 1; d > 0 {
					dropped = d
				}
			}
			lastTick = t

			start := time.Now()
			// Arm before any tick callback or projection can delay or skip work.
			r.armLogSchedules(bp, t)
			// Each sink push is already bounded by its own http.Client timeout (15s). TickTimeout, when
			// set (>0), adds an OPTIONAL coarse whole-blueprint-tick backstop. It is off by default
			// because a blueprint with many constructs can legitimately exceed any fixed budget under
			// remote slowness, and cancelling mid-burst would DROP valid data — an overrun is surfaced
			// via the dropped-tick metric, not by cancelling the work.
			tickCtx := ctx
			cancel := func() {}
			if r.opts.TickTimeout > 0 {
				var c context.CancelFunc
				tickCtx, c = context.WithTimeout(ctx, r.opts.TickTimeout)
				cancel = c
			}
			// Per-instance ProjectBatch errors are surfaced through the tick observer (structured
			// tick_error log → self-obs + the in-process health store read by /control/health); the
			// live loop does not re-log the aggregate to keep on-box output minimal.
			_ = r.masterTickOne(tickCtx, bp, t)
			r.tickBlueprintInstances(tickCtx, bp, t)
			cancel()

			// Report on the parent ctx (not tickCtx) so the observer is not cancelled by a tick deadline.
			r.callCycleObs(ctx, bp.name, time.Since(start), dropped)
		}
	}
}

// tickBlueprintInstances runs the due construct + workload metric Ticks for one blueprint (the
// per-instance Interval gate, ≥ the DPM floor). It mutates each instance's nextDue — safe because
// blueprintLoop owns bp on a single goroutine.
func (r *Runner) tickBlueprintInstances(ctx context.Context, bp *bpRuntime, t time.Time) {
	for _, bc := range bp.constructs {
		if !r.constructEnabled(bp.name, bc.kind, bc.name) {
			continue
		}
		if !t.Before(bc.nextDue) {
			phase := bc.nextDue
			bc.nextDue = nextPhaseDue(t.Add(time.Nanosecond), bc.name, bc.interval)
			// Error surfaced via the tick observer (structured tick_error → self-obs + health store);
			// not re-logged here to keep on-box output minimal.
			_ = r.tickConstruct(ctx, bp, bc, t, t, phase)
		}
	}
	for _, bw := range bp.workloads {
		if !t.Before(bw.nextDue) {
			bw.nextDue = nextPhaseDue(t.Add(time.Nanosecond), bw.workload.Name(), bw.interval)
			bw.world.EmitSpanMetrics = r.spanMetricsEnabled(bp.name)
			// Error surfaced via the tick observer (structured tick_error → self-obs + health store);
			// not re-logged here to keep on-box output minimal.
			_ = r.observeTick(ctx, bp.name, bw.kind, bw.workload.Name(), func(ctx context.Context) error {
				return bw.workload.Tick(ctx, t, bw.world)
			})
		}
	}
}

// Blueprints lists the added blueprint names (diagnostics).
func (r *Runner) Blueprints() []string {
	set := r.blueprintSet()
	out := make([]string, 0, len(set))
	for _, bp := range set {
		out = append(out, bp.name)
	}
	return out
}

// ControlSchema builds the blueprint-derived control schema (it makes *Runner satisfy
// control.SchemaSource). It unions the registry's failure-mode vocabulary, every blueprint's
// addressable-target inventory (with current effective scaling counts), and every defined scenario
// with its current activation state. v1 scales ONLY workloads, keyed by bare target name — no
// scaleKey indirection. Read-only: it never mutates runner state.
func (r *Runner) ControlSchema() control.Schema {
	st := r.ctl.Load()
	sc := control.Schema{
		VolumeMultiplier: control.Descriptor{Key: "volume_multiplier", Type: "float", Default: 1.0, Min: 0, Max: 100,
			Help: "master load knob — scales ALL synthetic volume (metrics + correlated traces/logs) coherently"},
	}
	seenMode := map[string]bool{}
	for _, m := range r.reg.AllFailureModes() {
		k := m.Name + "|" + string(m.Axis)
		if seenMode[k] {
			continue
		}
		seenMode[k] = true
		sc.Modes = append(sc.Modes, control.ModeInfo{Name: m.Name, Axis: string(m.Axis), Help: m.Help})
	}
	kindSeen := map[string]bool{}
	for _, bp := range r.blueprintSet() {
		sc.Blueprints = append(sc.Blueprints, bp.name)
		for _, bw := range bp.workloads {
			if cc, ok := bw.workload.(recordedChatControl); ok {
				if mode := cc.ChatCaptureMode(); mode != "" {
					sc.RecordedChats = append(sc.RecordedChats, control.RecordedChatInfo{
						Blueprint: bp.name, Workload: bw.workload.Name(), CaptureMode: mode,
					})
				}
			}
		}
		bmi := control.BlueprintMetaInfo{Name: bp.name, MetaFields: toMetaFields(bp.meta), CostProjection: bp.costProjection}
		for _, em := range bp.envMeta {
			bmi.Environments = append(bmi.Environments, control.EnvMetaInfo{Name: em.Name, MetaFields: toMetaFields(em.Metadata)})
		}
		sc.BlueprintMeta = append(sc.BlueprintMeta, bmi)
		for _, t := range bp.targets {
			ti := control.TargetInfo{Blueprint: bp.name, Name: t.Name, Axis: string(t.Axis)}
			if t.Scalable != nil {
				cur := t.Scalable.Default
				if st != nil {
					if v, ok := st.Scaling[bp.name+"/"+t.Name]; ok { // scaling keyed by qualified "blueprint/name"
						cur = v
					}
				}
				ti.Scalable = &control.ScalableInfo{Dimension: t.Scalable.Dimension,
					Min: t.Scalable.Min, Max: t.Scalable.Max, Default: t.Scalable.Default, Current: cur}
			}
			sc.Targets = append(sc.Targets, ti)
		}
		for _, s := range bp.scenarios {
			id := bp.name + "/" + s.Name
			info := control.ScenarioInfo{Blueprint: bp.name, Name: s.Name, Title: s.Title, Summary: s.Summary}
			if st != nil {
				info.Active = slices.Contains(st.ActiveScenarios, id)
			}
			for _, e := range s.Effects {
				info.Effects = append(info.Effects, control.EffectInfo{Mode: e.Mode, Target: e.Target, Intensity: e.Intensity})
			}
			sc.Scenarios = append(sc.Scenarios, info)
		}
		for _, bc := range bp.constructs {
			sc.Constructs = append(sc.Constructs, control.ConstructInfo{
				Blueprint: bp.name, Kind: bc.kind, Name: bc.name,
				Enabled: r.constructEnabled(bp.name, bc.kind, bc.name),
			})
			if !kindSeen[bc.kind] {
				kindSeen[bc.kind] = true
				sc.Kinds = append(sc.Kinds, bc.kind)
			}
		}
		if bp.res != nil {
			sc.Resources = append(sc.Resources, resourceInfos(bp.name, bp.res.Resources)...)
		}
	}
	return sc
}

// toMetaFields maps blueprint-package metadata to the control-schema wire shape (UI annotation).
func toMetaFields(m blueprint.Metadata) control.MetaFields {
	return control.MetaFields{
		Description: m.Description,
		Tags:        m.Tags,
		Owner:       m.Owner,
		Links:       m.Links,
		Category:    m.Category,
	}
}

// incidentActiveNow reports whether a single incident's own schedule window is active at now,
// isolated from any live failure/scenario overlay and from sibling windows. It builds a throwaway
// Live-less shape engine holding ONLY this incident's spec (mirrors ValidateRuntimeIncident).
func incidentActiveNow(loc string, spec, mode, scope string, now time.Time) bool {
	return shape.New(loc, []string{spec}).Active(now, mode, scope)
}

// ControlIncidents implements control.IncidentSource: declared incidents (from each blueprint's
// retained schedule strings) plus operator-created runtime incidents (from control state), each
// with an authoritative active_now computed via the relevant shape engine. Read-only.
func (r *Runner) ControlIncidents() []control.IncidentInfo {
	now := time.Now()
	var out []control.IncidentInfo
	for _, bp := range r.blueprintSet() {
		for _, spec := range bp.incidents {
			mode, scope, inten := splitSpec(spec)
			out = append(out, control.IncidentInfo{
				Source: "declared", Blueprint: bp.name, Mode: mode, Target: scope,
				ScheduleSpec: spec, Intensity: inten,
				ActiveNow: incidentActiveNow(bp.eng.Loc().String(), spec, mode, scope, now),
			})
		}
	}
	if st := r.ctl.Load(); st != nil {
		for _, bp := range r.blueprintSet() {
			for _, ri := range st.RuntimeIncidents {
				if ri.Blueprint != bp.name {
					continue
				}
				spec := control.ScheduleSpec(ri.Mode, ri.Target, ri.At, ri.For, ri.Intensity)
				out = append(out, control.IncidentInfo{
					Source: "runtime", ID: ri.ID, Blueprint: ri.Blueprint, Mode: ri.Mode, Target: ri.Target,
					At: ri.At, For: ri.For, Intensity: ri.Intensity,
					ScheduleSpec: spec,
					ActiveNow:    incidentActiveNow(bp.eng.Loc().String(), spec, ri.Mode, ri.Target, now),
				})
			}
		}
	}
	return out
}

// ValidateRuntimeIncident implements control.IncidentSource: the blueprint must exist; the mode
// must be declared on the (resolved) target's axis; the target must be "" | a known target name |
// a "<axis>:*" wildcard; and at/for must parse under shape's grammar (checked by building a throwaway
// engine and inspecting its warnings — shape stays the sole grammar authority).
func (r *Runner) ValidateRuntimeIncident(ri control.RuntimeIncident) error {
	var bp *bpRuntime
	for _, b := range r.blueprintSet() {
		if b.name == ri.Blueprint {
			bp = b
			break
		}
	}
	if bp == nil {
		return fmt.Errorf("unknown blueprint %q", ri.Blueprint)
	}
	if ri.Intensity < 0 || ri.Intensity > 1 {
		return fmt.Errorf("intensity %v out of [0,1]", ri.Intensity)
	}
	vocab := r.reg.AllFailureModes()
	// resolve the target axis: "" (sole-axis mode), "<axis>:*", or a named target.
	switch {
	case ri.Target == "":
		axes := map[failuremode.Axis]bool{}
		for _, m := range vocab {
			if m.Name == ri.Mode {
				axes[m.Axis] = true
			}
		}
		if len(axes) == 0 {
			return fmt.Errorf("unknown mode %q", ri.Mode)
		}
		if len(axes) > 1 {
			return fmt.Errorf("mode %q is multi-axis; name a target or <axis>:*", ri.Mode)
		}
	case strings.HasSuffix(ri.Target, ":*"):
		axis := failuremode.Axis(strings.TrimSuffix(ri.Target, ":*"))
		if !modeOnAxisVocab(vocab, ri.Mode, axis) {
			return fmt.Errorf("mode %q not declared on axis %q", ri.Mode, axis)
		}
	default:
		// A name may be a target on several axes (an app service node and its Lambda function):
		// the incident resolves on the one axis that declares its mode, mirroring the loader.
		var named, declaring []string
		for _, t := range bp.targets {
			if t.Name != ri.Target || slices.Contains(named, string(t.Axis)) {
				continue
			}
			named = append(named, string(t.Axis))
			if modeOnAxisVocab(vocab, ri.Mode, t.Axis) {
				declaring = append(declaring, string(t.Axis))
			}
		}
		switch {
		case len(named) == 0:
			return fmt.Errorf("unknown target %q in blueprint %q", ri.Target, ri.Blueprint)
		case len(declaring) > 1:
			return fmt.Errorf("target %q is ambiguous: mode %q is declared on its axes %s", ri.Target, ri.Mode, strings.Join(declaring, ", "))
		case len(declaring) == 0 && len(named) == 1:
			return fmt.Errorf("mode %q not declared on target %q's axis %q", ri.Mode, ri.Target, named[0])
		case len(declaring) == 0:
			return fmt.Errorf("mode %q not declared on any of target %q's axes %s", ri.Mode, ri.Target, strings.Join(named, ", "))
		}
	}
	// A resource-axis mode must act on the kind of every resource its target reaches, with the
	// loader's error text (a resource:* target must select at least one resource of that kind).
	if bp.res != nil {
		if err := bp.res.ValidateResourceKind(ri.Mode, ri.Target); err != nil {
			return err
		}
		if err := bp.res.ValidateTenantIncidentTargets(ri.Mode); err != nil {
			return err
		}
	}
	// at/for required, then delegate grammar validation to shape: build a throwaway engine from the
	// formatted spec and reject if shape emitted any skip-warning (shape stays the sole grammar authority).
	if strings.TrimSpace(ri.At) == "" || strings.TrimSpace(ri.For) == "" {
		return fmt.Errorf("at and for are required")
	}
	spec := control.ScheduleSpec(ri.Mode, ri.Target, ri.At, ri.For, ri.Intensity)
	if w := shape.New(bp.eng.Loc().String(), []string{spec}).Warnings(); len(w) > 0 {
		return fmt.Errorf("invalid schedule: %s", w[0])
	}
	return nil
}

// splitSpec extracts (mode, scope, intensity) from a shape schedule string
// "mode@time/dur[#intensity][@scope]" using only the stable outer envelope markers — it does NOT
// parse the time grammar (shape owns that). Used to render declared incidents + compute active_now.
func splitSpec(spec string) (mode, scope string, intensity float64) {
	intensity = 1.0
	modeRaw, rest, found := strings.Cut(spec, "@")
	mode = strings.TrimSpace(modeRaw)
	if !found {
		return mode, "", intensity
	}
	slash := strings.LastIndex(rest, "/")
	if slash < 0 {
		return mode, "", intensity
	}
	durPart := rest[slash+1:]
	if i := strings.LastIndex(durPart, "@"); i >= 0 {
		scope = strings.TrimSpace(durPart[i+1:])
		durPart = durPart[:i]
	}
	if i := strings.Index(durPart, "#"); i >= 0 {
		if f, err := strconv.ParseFloat(strings.TrimSpace(durPart[i+1:]), 64); err == nil {
			intensity = f
		}
	}
	return mode, scope, intensity
}

// modeOnAxisVocab reports whether the registry vocab declares mode on axis.
func modeOnAxisVocab(vocab []failuremode.Mode, mode string, axis failuremode.Axis) bool {
	for _, m := range vocab {
		if m.Name == mode && m.Axis == axis {
			return true
		}
	}
	return false
}

// ApplyControl applies a control-plane snapshot live: the master volume knob lands on
// every blueprint's shape engine (one knob moves ALL synthetic load coherently); the
// failure map is read by the engines' Live hooks; disabled blueprints stop ticking.
// Call once at startup with the persisted snapshot, then from the control handler.
//
// The first call also restores the persisted live-applied blueprints (State.LiveBlueprints) after
// the boot set: each is re-validated against the running set and one that no longer loads or now
// collides is skipped and reported (LiveRestoreSkips), never fatal. Later calls never re-add.
func (r *Runner) ApplyControl(s control.State) {
	r.liveMu.Lock()
	defer r.liveMu.Unlock()
	r.applyMu.Lock()
	defer r.applyMu.Unlock()
	r.bpMu.Lock()
	set := r.bps
	for _, bp := range set {
		syncLogGenerations(bp, &s)
	}
	r.ctl.Store(&s)
	r.bpMu.Unlock()
	for _, bp := range set {
		bp.eng.SetVolumeMultiplier(s.VolumeMultiplier)
		applyChatControl(bp, s.ChatMetadataOnly)
	}
	for _, bp := range set {
		bp.scale.Set(scalingFor(bp.name, s.Scaling))
	}
	for _, bp := range set {
		specs := runtimeSpecsFor(bp.name, s.RuntimeIncidents)
		bp.rtEng.Store(shape.New(bp.eng.Loc().String(), specs))
	}
	if !r.restored {
		r.restored = true
		r.restoreLiveLocked(s.LiveBlueprints)
	}
}

// applyControlTo applies one control snapshot's per-blueprint knobs to a newly committed bp.
func (r *Runner) applyControlTo(bp *bpRuntime, s control.State) {
	bp.eng.SetVolumeMultiplier(s.VolumeMultiplier)
	applyChatControl(bp, s.ChatMetadataOnly)
	bp.scale.Set(scalingFor(bp.name, s.Scaling))
	bp.rtEng.Store(shape.New(bp.eng.Loc().String(), runtimeSpecsFor(bp.name, s.RuntimeIncidents)))
}

func applyChatControl(bp *bpRuntime, metadataOnly bool) {
	for _, bw := range bp.workloads {
		if cc, ok := bw.workload.(recordedChatControl); ok {
			cc.SetChatMetadataOnly(metadataOnly)
		}
	}
}

// runtimeSpecsFor selects the runtime incidents owned by blueprint bp and formats each as a
// shape schedule string (the same grammar as declared incidents), preserving slice order.
func runtimeSpecsFor(bp string, all []control.RuntimeIncident) []string {
	var out []string
	for _, ri := range all {
		if ri.Blueprint != bp {
			continue
		}
		out = append(out, control.ScheduleSpec(ri.Mode, ri.Target, ri.At, ri.For, ri.Intensity))
	}
	return out
}

// scalingFor extracts one blueprint's overrides from the global qualified-key scaling map: entries
// keyed "<bp>/<target>" are selected and stripped to the bare target name, so the per-blueprint
// scale.Source (read by blueprint-unaware constructs via World.Scaling) sees only its own targets.
func scalingFor(bp string, all map[string]int) map[string]int {
	out := map[string]int{}
	pfx := bp + "/"
	for k, v := range all {
		if name, ok := strings.CutPrefix(k, pfx); ok {
			out[name] = v
		}
	}
	return out
}

// SetTickObserver installs the self-observability tick seam. Call once at startup (from package
// main, after selfobs.Start) before Run/RunOnce. nil leaves the runner uninstrumented.
func (r *Runner) SetTickObserver(t TickFunc) { r.tickObs = t }

// observeTick runs one instance Tick/ProjectBatch through the tick seam when set, else calls fn
// directly. It returns fn's error unchanged either way, so error aggregation is identical whether
// self-obs is on or off.
func (r *Runner) observeTick(ctx context.Context, blueprint, kind, name string, fn func(context.Context) error) error {
	if r.tickObs == nil {
		return fn(ctx)
	}
	return r.tickObs(ctx, blueprint, kind, name, fn)
}

// SetCycleObserver installs the per-blueprint cycle-observability seam. Call once at startup (from
// package main, after selfobs.Start) before Run. nil leaves cycle metrics uninstrumented.
func (r *Runner) SetCycleObserver(fn CycleFunc) { r.cycleObs = fn }

// SetFleetObserver installs the FM lifecycle observability seam on the fleet config. Fleet
// controllers are built lazily at Run time (startFleetControllers reads r.opts.Fleet), so this must
// be called once at startup before Run. nil leaves FM controllers uninstrumented.
func (r *Runner) SetFleetObserver(o fleethook.Observer) { r.opts.Fleet.Observe = o }

// SetFleetReceiptObserver installs the bounded receipt seam before Run builds controllers.
func (r *Runner) SetFleetReceiptObserver(o fleet.ReceiptObserver) {
	r.opts.Fleet.ObserveReceipt = o
}

// callCycleObs fires the cycle seam when set (no-op otherwise). Safe to call from the per-blueprint
// goroutines: cycleObs is set once before Run and never mutated after.
func (r *Runner) callCycleObs(ctx context.Context, blueprint string, dur time.Duration, dropped int) {
	if r.cycleObs == nil {
		return
	}
	r.cycleObs(ctx, blueprint, dur, dropped)
}

// LedgerSize is a self-obs gauge source: the total request-ledger size summed across all blueprints.
func (r *Runner) LedgerSize() int64 {
	var n int64
	for _, bp := range r.blueprintSet() {
		n += int64(bp.ledger.Len())
	}
	return n
}

// VolumeMultiplier is a self-obs gauge source: the current control-plane master volume knob.
func (r *Runner) VolumeMultiplier() float64 {
	st := r.ctl.Load()
	if st == nil {
		return 1.0
	}
	return st.VolumeMultiplier
}

// BlueprintCount is a self-obs gauge source: the number of loaded blueprints.
func (r *Runner) BlueprintCount() int { return len(r.blueprintSet()) }

// FleetRosterCount returns the current declared FM roster size across all loaded blueprints.
// Dynamic k8s mirror providers are evaluated on each call so status tracks scaling changes.
func (r *Runner) FleetRosterCount() int {
	total := 0
	for _, bp := range r.blueprintSet() {
		if provider := bp.fleetProvider(); provider != nil {
			total += len(provider())
		}
	}
	return total
}

// ActiveBlueprintCount reports loaded blueprints not disabled by the current control snapshot.
func (r *Runner) ActiveBlueprintCount() int {
	n := 0
	for _, bp := range r.blueprintSet() {
		if r.enabled(bp.name) {
			n++
		}
	}
	return n
}

// DeliveryReadinessLanes derives intended delivery from the writers actually wired to active
// blueprint instances. This avoids declaring optional sinks that no selected blueprint can emit.
// It is the expected subset of DeliveryManifest, so readiness and the manifest share one derivation.
func (r *Runner) DeliveryReadinessLanes() []DeliveryReadinessLane {
	m := r.DeliveryManifest()
	out := make([]DeliveryReadinessLane, 0, len(m.Lanes))
	for _, lane := range m.Lanes {
		if lane.State == LaneExpected {
			out = append(out, DeliveryReadinessLane{Name: lane.Sink, EmissionInterval: lane.EmissionInterval, Freshness: lane.Freshness})
		}
	}
	return out
}

// spanMetricsEnabled reports whether the named blueprint should emit synthkit's OWN backend
// spanmetrics + service-graph this tick. Opt-IN (default OFF, incl. a nil snapshot): defer to
// Grafana Cloud metrics-generator / beyla unless the blueprint is explicitly listed.
func (r *Runner) spanMetricsEnabled(blueprint string) bool {
	st := r.ctl.Load()
	if st == nil {
		return false // default OFF — defer to metrics-generator/beyla
	}
	return st.SpanMetricsEnabled(blueprint)
}

// enabled reports whether a blueprint is currently enabled (control plane).
func (r *Runner) enabled(name string) bool { return blueprintEnabledIn(r.ctl.Load(), name) }

// constructEnabled reports whether a construct instance is enabled: false if its kind is
// globally disabled OR its "blueprint/kind:name" key is in the per-instance disable list.
// Mirrors enabled() (reads the atomic control snapshot; nil => enabled).
func (r *Runner) constructEnabled(blueprint, kind, name string) bool {
	return constructEnabledIn(r.ctl.Load(), blueprint, kind, name)
}

// blueprintEnabledIn and constructEnabledIn evaluate one already-loaded control snapshot, so a
// caller that reads many instances (DeliveryManifest) sees a single consistent revision.
func blueprintEnabledIn(st *control.State, name string) bool {
	return st == nil || !slices.Contains(st.DisabledBlueprints, name)
}

func constructEnabledIn(st *control.State, blueprint, kind, name string) bool {
	if st == nil {
		return true
	}
	if slices.Contains(st.DisabledKinds, kind) {
		return false
	}
	return !slices.Contains(st.DisabledConstructs, control.ConstructKey(blueprint, kind, name))
}

// BlueprintSource returns a blueprint's raw YAML source (control.BlueprintSourcer).
func (r *Runner) BlueprintSource(name string) (string, bool) {
	for _, bp := range r.blueprintSet() {
		if bp.name == name {
			return bp.source, true
		}
	}
	return "", false
}

// Recent exposes a blueprint's recent ledger requests (the Infinity JSON host's
// jsondata.Source surface).
func (r *Runner) Recent(blueprint string, now time.Time, window time.Duration) []*ledger.Request {
	for _, bp := range r.blueprintSet() {
		if bp.name == blueprint {
			return bp.ledger.Recent(now, window)
		}
	}
	return nil
}

// WindowStats exposes a blueprint's cap-independent mint aggregates (jsondata.Source surface) —
// exact counts/distinct-workloads over the window even when the request ring is cap-trimmed.
func (r *Runner) WindowStats(blueprint string, now time.Time, window time.Duration) ledger.WindowStats {
	for _, bp := range r.blueprintSet() {
		if bp.name == blueprint {
			return bp.ledger.WindowStats(now, window)
		}
	}
	return ledger.WindowStats{}
}

// The real engine must keep satisfying causal.ScheduledClock: warm start relies on the optional
// assertion to keep live faults out of all but the last stretch of steps (a signature drift would
// otherwise silently fall back to applying them over the whole horizon).
var _ causal.ScheduledClock = (*shape.Engine)(nil)
