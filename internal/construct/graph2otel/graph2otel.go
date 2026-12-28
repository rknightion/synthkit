// SPDX-License-Identifier: AGPL-3.0-only

// Package graph2otel models a single exporter process with one synthetic tenant.
package graph2otel

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Kind is the blueprint integration and service name.
const Kind = "graph2otel"

// ResolveDeclaration uses the same final declaration fixtures for loader
// admission and direct Build. It does not allocate users or run families.
func ResolveDeclaration(cfg common.TenantConfig, fx *fixture.Set) (*common.TenantTopology, error) {
	if fx == nil || fx.Seed == "" {
		return nil, fmt.Errorf("graph2otel: a declaration seed is required")
	}
	if fx.Env != nil {
		return nil, fmt.Errorf("graph2otel: one tenant exporter per integration; environment fan-out is not supported")
	}
	return common.ResolveTopology(fx.Seed, cfg)
}

// Build assembles a tenant process when called outside normal loader admission.
func Build(cfg common.TenantConfig, fx *fixture.Set, families []common.Family, prepare common.Prepare) (core.Construct, error) {
	topology, err := ResolveDeclaration(cfg, fx)
	if err != nil {
		return nil, err
	}
	return BuildWithTopology(topology, families, prepare)
}

// BuildWithTopology builds from the admitted tenant without resolving it again.
// The composition root supplies preparation only when projections need it.
func BuildWithTopology(topology *common.TenantTopology, families []common.Family, prepare common.Prepare) (core.Construct, error) {
	return BuildWithProcessContext(topology, families, prepare, nil, false)
}

// BuildWithProcessContext adds startup context to the admitted topology. The
// composition root supplies credential-free canonical declaration bytes and
// explicitly selects whether this declaration may publish build info.
func BuildWithProcessContext(topology *common.TenantTopology, families []common.Family, prepare common.Prepare, canonicalConfig []byte, publishBuildInfo bool) (core.Construct, error) {
	return BuildWithWorld(topology.NewWorld(), families, prepare, canonicalConfig, publishBuildInfo)
}

// BuildWithWorld uses the same materialised tenant world already supplied to
// the family builders, with the existing optional exporter startup context.
func BuildWithWorld(world *common.World, families []common.Family, prepare common.Prepare, canonicalConfig []byte, publishBuildInfo bool) (core.Construct, error) {
	if world == nil {
		return nil, fmt.Errorf("graph2otel: a materialised tenant world is required")
	}
	x := &exporter{world: world, prepare: prepare}
	collectors := map[string]common.Collector{}
	signals := map[core.SignalClass]bool{}
	for _, family := range families {
		if area := family.Area; area != "" {
			if !family.RuntimeObservable || family.Emit == nil || len(family.Signals) == 0 ||
				!family.NativeLogSchedule.IsZero() || family.AccountPolls != nil || family.AfterPolls != nil {
				return nil, fmt.Errorf("graph2otel: family is not runtime selectable for area %q", area)
			}
			if slices.Contains(x.areas, area) {
				return nil, fmt.Errorf("graph2otel: duplicate runtime area %q", area)
			}
			x.areas = append(x.areas, area)
		}
		if family.Emit == nil && family.AccountPolls == nil && family.AfterPolls == nil {
			if len(family.Collectors) != 0 || len(family.Signals) != 0 || !family.NativeLogSchedule.IsZero() || family.RuntimeObservable {
				return nil, fmt.Errorf("graph2otel: disabled family returned collector or signal metadata")
			}
			continue
		}
		for _, signal := range family.Signals {
			if signal != core.OTLPMetrics && signal != core.OTLPLogs {
				return nil, fmt.Errorf("graph2otel: unsupported family signal %s", signal)
			}
			signals[signal] = true
		}
		if schedule := family.NativeLogSchedule; !schedule.IsZero() {
			if x.logSchedule.Key != "" || schedule.Key == "" || schedule.Period <= 0 || schedule.NotBefore == nil || !slices.Contains(family.Signals, core.OTLPLogs) {
				return nil, fmt.Errorf("graph2otel: invalid or duplicate native log schedule")
			}
			x.logSchedule = schedule
		}
		for _, c := range family.Collectors {
			if c.Name == "" || c.Interval <= 0 || !c.Transport.Valid() {
				return nil, fmt.Errorf("graph2otel: invalid collector registration for %q", c.Name)
			}
			if previous, exists := collectors[c.Name]; exists && previous != c {
				return nil, fmt.Errorf("graph2otel: conflicting registrations for collector %q", c.Name)
			}
			collectors[c.Name] = c
		}
		x.families = append(x.families, familyProjection{
			area: family.Area, emit: family.Emit, collectors: slices.Clone(family.Collectors), signals: slices.Clone(family.Signals),
		})
		if family.Observer != nil {
			if x.observer != nil || family.Observer.Series == nil || family.Observer.Delivered == nil {
				return nil, fmt.Errorf("graph2otel: invalid or duplicate export observer")
			}
			x.observer = family.Observer
		}
		if family.AccountPolls != nil {
			x.accountPolls = append(x.accountPolls, family.AccountPolls)
		}
		if family.AfterPolls != nil {
			x.afterPolls = append(x.afterPolls, family.AfterPolls)
		}
	}
	if x.observesPolls() {
		x.process.CanonicalConfig = slices.Clone(canonicalConfig)
		x.process.PublishBuildInfo = publishBuildInfo
	}
	for _, name := range slices.Sorted(maps.Keys(collectors)) {
		x.collectors = append(x.collectors, collectors[name])
	}
	x.signals = slices.Sorted(maps.Keys(signals))
	return x, nil
}

type familyProjection struct {
	area       common.Area
	emit       func(context.Context, *common.Tick) error
	collectors []common.Collector
	signals    []core.SignalClass
}

type exporter struct {
	world          *common.World
	collectors     []common.Collector
	signals        []core.SignalClass
	families       []familyProjection
	areas          []common.Area
	prepare        common.Prepare
	accountPolls   []func(*common.Tick) error
	afterPolls     []func(context.Context, *common.Tick) error
	observer       *common.ExportObserver
	process        common.ExporterProcess
	startupOffered bool
	logSchedule    core.NativeLogSchedule
}

func (*exporter) Kind() string            { return Kind }
func (*exporter) Interval() time.Duration { return time.Minute }

func (x *exporter) Signals() []core.SignalClass { return slices.Clone(x.signals) }

// RuntimeAreas returns the selectable areas of this built exporter.
func (x *exporter) RuntimeAreas() []common.Area { return slices.Clone(x.areas) }

// builtAreas snapshots only this exporter's built capabilities. Unassigned
// families and unknown areas cannot be selected.
func (x *exporter) builtAreas(requested []common.Area) []common.Area {
	if len(requested) == 0 {
		return nil
	}
	var paused []common.Area
	for _, area := range x.areas {
		if slices.Contains(requested, area) {
			paused = append(paused, area)
		}
	}
	return paused
}

// EffectiveSignals reports output eligibility from build metadata, not from
// samples or source state. With no actual pause, keep the declared union.
func (x *exporter) EffectiveSignals(paused []common.Area) []core.SignalClass {
	paused = x.builtAreas(paused)
	if len(paused) == 0 {
		return x.Signals()
	}
	collectorPaused := x.pausedCollectorLookup(paused)
	observerMetrics := x.observer != nil || x.process.PublishBuildInfo || slices.ContainsFunc(x.collectors, func(c common.Collector) bool {
		return !collectorPaused(c.Name)
	})
	var signals []core.SignalClass
	for _, class := range x.signals {
		for _, f := range x.families {
			// The post-poll observer offers a one-shot startup log. Its
			// recurring metrics need an active collector or build-info ownership.
			if f.emit == nil && (class != core.OTLPMetrics || !observerMetrics) {
				continue
			}
			if !slices.Contains(paused, f.area) && slices.Contains(f.signals, class) {
				signals = append(signals, class)
				break
			}
		}
	}
	return signals
}

func (x *exporter) pausedCollectorLookup(paused []common.Area) func(string) bool {
	if len(paused) == 0 {
		return nil
	}
	active := make(map[string]bool, len(x.collectors))
	for _, f := range x.families {
		familyActive := !slices.Contains(paused, f.area)
		for _, c := range f.collectors {
			active[c.Name] = active[c.Name] || familyActive
		}
	}
	return func(name string) bool {
		isActive, declared := active[name]
		return declared && !isActive
	}
}

func (x *exporter) NativeLogSchedule() core.NativeLogSchedule { return x.logSchedule }

func (x *exporter) observesPolls() bool { return len(x.accountPolls) != 0 || len(x.afterPolls) != 0 }

func (x *exporter) Tick(ctx context.Context, now time.Time, w *core.World) error {
	return x.TickWithAreas(ctx, now, w, common.AreaSelection{})
}

// TickWithAreas runs the normal collection path with per-family output modes.
func (x *exporter) TickWithAreas(ctx context.Context, now time.Time, w *core.World, selection common.AreaSelection) error {
	if len(x.families) == 0 {
		return nil
	}
	e := newEmitter(x.world.TenantID, now, &x.startupOffered)
	e.scheduleKey = x.logSchedule.Key
	muted, resumed := x.builtAreas(selection.Muted), x.builtAreas(selection.Resumed)
	freshArea := func(area common.Area) bool {
		return slices.Contains(resumed, area) && !slices.Contains(muted, area)
	}
	tick := &common.Tick{
		World: x.world, Now: now, Shape: w.Shape, Emitter: e,
		Collectors: slices.Clone(x.collectors), CollectorPaused: x.pausedCollectorLookup(muted),
		FreshArea: freshArea,
	}
	if x.observesPolls() {
		if x.process.Started.IsZero() {
			// First simulation lifecycle entry, before preparing or running polls.
			x.process.Started = now
		}
		tick.Process, tick.Polls = x.process, &common.PollBatch{}
		if x.observer != nil {
			tick.Handoffs = make(map[string]*common.Handoff)
			e.observer, e.polls = x.observer, tick.Polls
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if x.prepare != nil {
		if err := x.prepare(ctx, tick); err != nil {
			return err
		}
	}
	var tickErr error
	for _, f := range x.families {
		if f.emit == nil {
			continue
		}
		if tickErr = ctx.Err(); tickErr != nil {
			break
		}
		mode := common.AreaNormal
		if slices.Contains(muted, f.area) {
			mode = common.AreaMuted
		} else if freshArea(f.area) {
			mode = common.AreaResumed
		}
		if tickErr = f.project(ctx, tick, e, mode); tickErr != nil {
			break
		}
	}
	// Earlier completions still count if a later producer aborts. Account
	// before returning the error, without rendering or flushing a failed tick.
	for _, account := range x.accountPolls {
		if err := account(tick); err != nil {
			tickErr = errors.Join(tickErr, err)
		}
	}
	if tickErr != nil {
		return tickErr
	}
	for _, emit := range x.afterPolls {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := emit(ctx, tick); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return e.flush(ctx, w)
}

func (f familyProjection) project(ctx context.Context, tick *common.Tick, real *emitter, mode common.AreaMode) error {
	tick.AreaMode, tick.Emitter = mode, real
	if mode == common.AreaMuted {
		tick.Emitter = discardEmitter{}
	}
	defer func() { tick.Source(""); tick.AreaMode, tick.Emitter = common.AreaNormal, real }()
	return f.emit(ctx, tick)
}
