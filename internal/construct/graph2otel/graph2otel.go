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
		if family.Emit == nil && family.AccountPolls == nil && family.AfterPolls == nil {
			if len(family.Collectors) != 0 || len(family.Signals) != 0 || !family.NativeLogSchedule.IsZero() {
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
		if family.Emit != nil {
			x.emit = append(x.emit, family.Emit)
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

type exporter struct {
	world          *common.World
	collectors     []common.Collector
	signals        []core.SignalClass
	emit           []func(context.Context, *common.Tick) error
	prepare        common.Prepare
	accountPolls   []func(*common.Tick) error
	afterPolls     []func(context.Context, *common.Tick) error
	process        common.ExporterProcess
	startupOffered bool
	logSchedule    core.NativeLogSchedule
}

func (*exporter) Kind() string            { return Kind }
func (*exporter) Interval() time.Duration { return time.Minute }

func (x *exporter) Signals() []core.SignalClass { return slices.Clone(x.signals) }

func (x *exporter) NativeLogSchedule() core.NativeLogSchedule { return x.logSchedule }

func (x *exporter) observesPolls() bool { return len(x.accountPolls) != 0 || len(x.afterPolls) != 0 }

func (x *exporter) Tick(ctx context.Context, now time.Time, w *core.World) error {
	if len(x.emit) == 0 && !x.observesPolls() {
		return nil
	}
	e := newEmitter(x.world.TenantID, now, &x.startupOffered)
	e.scheduleKey = x.logSchedule.Key
	tick := &common.Tick{World: x.world, Now: now, Shape: w.Shape, Emitter: e, Collectors: slices.Clone(x.collectors)}
	if x.observesPolls() {
		if x.process.Started.IsZero() {
			// First simulation lifecycle entry, before preparing or running polls.
			x.process.Started = now
		}
		tick.Process, tick.Polls = x.process, &common.PollBatch{}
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
	for _, emit := range x.emit {
		if tickErr = ctx.Err(); tickErr != nil {
			break
		}
		if tickErr = emit(ctx, tick); tickErr != nil {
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
