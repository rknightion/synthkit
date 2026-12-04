// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/construct/graph2otel"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/ha"
)

type graph2otelAreaExporter interface {
	RuntimeAreas() []common.Area
	TickWithAreas(context.Context, time.Time, *core.World, common.AreaSelection) error
	EffectiveSignals([]common.Area) []core.SignalClass
}

var graph2otelAreaSlugs = [...]common.Area{graphAreaEntraSignin, graphAreaExchangeConfig, graphAreaM365Teams, graphAreaTeamsPhone, graphAreaTeamsCallsVoice}

type areaMask uint8

func (mask areaMask) areas() []common.Area {
	var selected []common.Area
	for i, area := range graph2otelAreaSlugs {
		if mask&(1<<i) != 0 {
			selected = append(selected, area)
		}
	}
	return selected
}

type graph2otelAreaControl struct {
	exporter           graph2otelAreaExporter
	supported          areaMask
	effective          [1 << len(graph2otelAreaSlugs)][]core.SignalClass
	requested, applied areaMask // paused bits; both protected by bpMu
}

func bindGraph2otelAreas(bc *boundConstruct) error {
	x, ok := bc.construct.(graph2otelAreaExporter)
	if bc.kind != graph2otel.Kind || !ok {
		return nil
	}
	areas := x.RuntimeAreas()
	if len(areas) == 0 {
		return nil
	}
	a := &graph2otelAreaControl{exporter: x}
	for _, slug := range areas {
		i := slices.Index(graph2otelAreaSlugs[:], slug)
		if i < 0 || a.supported&(1<<i) != 0 {
			return fmt.Errorf("invalid or duplicate Graph2otel runtime area")
		}
		a.supported |= 1 << i
	}
	// The five capabilities bound this table to 32 entries. Compute metadata
	// before publication, so manifest reads never call the exporter under bpMu.
	for mask := areaMask(1); int(mask) < len(a.effective); mask++ {
		if mask & ^a.supported == 0 {
			a.effective[mask] = slices.Clone(x.EffectiveSignals(mask.areas()))
		}
	}
	bc.graphAreas = a
	return nil
}

// areaBinding returns the exact binding only when one construct owns the pair.
func (bp *bpRuntime) areaBinding(bit areaMask) *boundConstruct {
	var match *boundConstruct
	for _, bc := range bp.constructs {
		if bc.graphAreas != nil && bc.graphAreas.supported&bit != 0 {
			if match != nil {
				return nil
			}
			match = bc
		}
	}
	return match
}

func areaBlocker(st *control.State, bp *bpRuntime, bc *boundConstruct, leader bool) string {
	switch {
	case !leader:
		return "not_leader"
	case !blueprintEnabledIn(st, bp.name):
		return "blueprint_disabled"
	case st != nil && slices.Contains(st.DisabledKinds, bc.kind):
		return "kind_disabled"
	case !constructEnabledIn(st, bp.name, bc.kind, bc.name):
		return "construct_disabled"
	default:
		return ""
	}
}

func areaStatus(bp *bpRuntime, bc *boundConstruct, st *control.State, leader bool, i int) control.Graph2otelAreaStatus {
	bit := areaMask(1 << i)
	a := bc.graphAreas
	blocked := areaBlocker(st, bp, bc, leader)
	return control.Graph2otelAreaStatus{
		Blueprint: bp.name, Area: string(graph2otelAreaSlugs[i]),
		RequestedEnabled: a.requested&bit == 0, EffectiveEnabled: a.applied&bit == 0 && blocked == "",
		Pending: (a.requested^a.applied)&bit != 0, BlockedBy: blocked,
	}
}

var _ control.Graph2otelAreaRuntime = (*Runner)(nil)

// Graph2otelAreas reports policy eligibility and pending process-local intent.
func (r *Runner) Graph2otelAreas() []control.Graph2otelAreaStatus {
	rows := r.graph2otelAreaSnapshot()
	slices.SortFunc(rows, func(a, b control.Graph2otelAreaStatus) int {
		return cmp.Or(cmp.Compare(a.Blueprint, b.Blueprint), cmp.Compare(a.Area, b.Area))
	})
	return rows
}

func (r *Runner) graph2otelAreaSnapshot() []control.Graph2otelAreaStatus {
	r.bpMu.RLock()
	defer r.bpMu.RUnlock()
	st, leader := r.ctl.Load(), r.opts.Gate.Role() == ha.RoleLeader
	rows := []control.Graph2otelAreaStatus{}
	for _, bp := range r.bps {
		for i := range graph2otelAreaSlugs {
			if bc := bp.areaBinding(1 << i); bc != nil {
				rows = append(rows, areaStatus(bp, bc, st, leader, i))
			}
		}
	}
	return rows
}

// SetGraph2otelArea changes intent for the currently loaded binding, not the
// producer's current tick or the persisted controls.
func (r *Runner) SetGraph2otelArea(ctx context.Context, blueprint, area string, enabled bool) (row control.Graph2otelAreaStatus, err error) {
	if err := ctx.Err(); err != nil {
		return row, err
	}
	// Actual authority also covers direct callers. The HA router and handler
	// have already admitted HTTP mutations, but Gate.Do releases its mutex
	// before calling back and takes no handler serial permit here.
	err = r.opts.Gate.Do(ctx, ha.Mutation, func(ctx context.Context) error {
		r.bpMu.Lock()
		defer r.bpMu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, bp := range r.bps {
			if bp.name != blueprint {
				continue
			}
			i := slices.Index(graph2otelAreaSlugs[:], common.Area(area))
			if i < 0 {
				return control.ErrGraph2otelUnsupportedArea
			}
			bit := areaMask(1 << i)
			bc := bp.areaBinding(bit)
			if bc == nil {
				return control.ErrGraph2otelUnsupportedArea
			}
			if enabled {
				bc.graphAreas.requested &^= bit
			} else {
				bc.graphAreas.requested |= bit
			}
			row = areaStatus(bp, bc, r.ctl.Load(), true, i)
			return nil
		}
		return control.ErrGraph2otelBlueprintNotLoaded
	})
	return row, err
}

func (r *Runner) admitGraph2otelTick(ctx context.Context, bp *bpRuntime, bc *boundConstruct, needsLogs bool) (selection common.AreaSelection, logs *scheduledLogs, admitted bool, err error) {
	var muted, resumed areaMask
	// Take a short production admission, not a delivery permit around triggering
	// native writes. Queues still own the existing independent send admissions.
	err = r.opts.Gate.Do(ctx, ha.Delivery, func(ctx context.Context) error {
		r.bpMu.Lock()
		defer r.bpMu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		if !slices.Contains(r.bps, bp) || areaBlocker(r.ctl.Load(), bp, bc, true) != "" || (needsLogs && bc.logGeneration == nil) {
			return nil
		}
		a := bc.graphAreas
		muted = a.requested
		resumed = a.applied &^ muted
		a.applied = muted
		logs, admitted = bc.logGeneration, true
		return nil
	})
	return common.AreaSelection{Muted: muted.areas(), Resumed: resumed.areas()}, logs, admitted, err
}
