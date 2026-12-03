// SPDX-License-Identifier: AGPL-3.0-only

// Package graph2otel models a single exporter process with one synthetic tenant.
package graph2otel

import (
	"context"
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
	x := &exporter{world: topology.NewWorld(), prepare: prepare}
	collectors := map[string]common.Collector{}
	signals := map[core.SignalClass]bool{}
	for _, family := range families {
		if family.Emit == nil {
			if len(family.Collectors) != 0 || len(family.Signals) != 0 {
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
		for _, c := range family.Collectors {
			if c.Name == "" || c.Interval <= 0 || !c.Transport.Valid() {
				return nil, fmt.Errorf("graph2otel: invalid collector registration for %q", c.Name)
			}
			if previous, exists := collectors[c.Name]; exists && previous != c {
				return nil, fmt.Errorf("graph2otel: conflicting registrations for collector %q", c.Name)
			}
			collectors[c.Name] = c
		}
		x.emit = append(x.emit, family.Emit)
	}
	for _, name := range slices.Sorted(maps.Keys(collectors)) {
		x.collectors = append(x.collectors, collectors[name])
	}
	x.signals = slices.Sorted(maps.Keys(signals))
	return x, nil
}

type exporter struct {
	world      *common.World
	collectors []common.Collector
	signals    []core.SignalClass
	emit       []func(context.Context, *common.Tick) error
	prepare    common.Prepare
}

func (*exporter) Kind() string            { return Kind }
func (*exporter) Interval() time.Duration { return time.Minute }

func (x *exporter) Signals() []core.SignalClass { return slices.Clone(x.signals) }

func (x *exporter) Tick(ctx context.Context, now time.Time, w *core.World) error {
	if len(x.emit) == 0 {
		return nil
	}
	e := newEmitter(x.world.TenantID, now)
	tick := &common.Tick{World: x.world, Now: now, Shape: w.Shape, Emitter: e, Collectors: slices.Clone(x.collectors)}
	if x.prepare != nil {
		if err := x.prepare(ctx, tick); err != nil {
			return err
		}
	}
	for _, emit := range x.emit {
		if err := emit(ctx, tick); err != nil {
			return err
		}
	}
	return e.flush(ctx, w)
}
