// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"context"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/failuremode"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/ledger"
)

// WorkloadProfile specifies peak demand before local curves and routing loss.
// Employee starts use the organiser's site; the tenant-wide inbound budget is
// divided first by service share, then equally per assigned number in each class.
// EmployeeOutboundShare applies only to starts by assigned subscribers, as part
// of the employee budget. A non-nil profile uses literal values, including zero.
type WorkloadProfile struct {
	EmployeeStartsPerSeatBusyHour float64
	OfferedInboundPerBusyHour     float64
	ServiceInboundShare           float64
	EmployeeOutboundShare         float64
}

// NewPreparation binds a source on its first tick for callers without a world
// at assembly time. Runners with an admitted world use NewPreparationForWorld.
func NewPreparation(inventory *voicefacts.Inventory, profile *WorkloadProfile) func(context.Context, *common.Tick) (*callfacts.Batch, error) {
	if profile != nil {
		copy := *profile
		profile = &copy
	}
	var prepare func(context.Context, *common.Tick) (*callfacts.Batch, error)
	return func(ctx context.Context, tick *common.Tick) (*callfacts.Batch, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if prepare == nil {
			var err error
			prepare, err = NewPreparationForWorld(tick.World, inventory, profile)
			if err != nil {
				return nil, err
			}
		}
		return prepare(ctx, tick)
	}
}

// NewPreparationForWorld validates and binds the population at assembly time.
// A nil profile retains the employee-only default. The scheduler and its
// random streams are not created until the first tick. Errors describe model
// constraints without quoting submitted values.
func NewPreparationForWorld(world *common.World, inventory *voicefacts.Inventory, profile *WorkloadProfile) (func(context.Context, *common.Tick) (*callfacts.Batch, error), error) {
	return NewPreparationForWorldWithEdge(world, inventory, profile, "", EdgeDemand{})
}

// EdgeDemand describes the built consumers of the grouped Teams area.
// Records is true when call-record logs or call metrics are built.
type EdgeDemand struct {
	Records, PSTN, VoiceApps bool
}

// NewPreparationForWorldWithEdge opts the bound source into ready resume cohorts.
func NewPreparationForWorldWithEdge(world *common.World, inventory *voicefacts.Inventory, profile *WorkloadProfile, area common.Area, demand EdgeDemand) (func(context.Context, *common.Tick) (*callfacts.Batch, error), error) {
	if world == nil {
		return nil, fmt.Errorf("Teams call scheduler requires a tenant world")
	}
	p, err := populationFromWorld(world, inventory, profile)
	if err != nil {
		return nil, err
	}
	var plan edgePlan
	edgeEnabled := area != "" && demand != (EdgeDemand{})
	if edgeEnabled {
		plan = planEdge(p, demand)
	}
	var latest time.Time
	var source *scheduler
	var sourceSites map[string]common.Site
	return func(ctx context.Context, tick *common.Tick) (*callfacts.Batch, error) {
		newTick := edgeEnabled && tick.World == world && tick.Now.After(latest)
		if newTick {
			// Include ordinary, muted and cancelled ticks; an admitted edge
			// is never retried as new source work at the same time.
			latest = tick.Now
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if tick.World == nil {
			return nil, fmt.Errorf("Teams call scheduler requires a tenant world")
		}
		if tick.World != world {
			return nil, fmt.Errorf("Teams call scheduler cannot change its bound tenant world")
		}
		if source == nil {
			source = newScheduler(p, ledger.NewEventGUID)
			sourceSites = make(map[string]common.Site, len(world.Sites))
			for _, site := range world.Sites {
				sourceSites[site.ID] = site
			}
		}
		env := environment{}
		if tick.Shape != nil {
			env.arrivalFactor = func(site callfacts.Site, t time.Time) float64 {
				return common.ArrivalFactor(tick.Shape, sourceSites[site.ID], t)
			}
			env.degradation = func(site callfacts.Site, t time.Time) float64 {
				if active, strength := tick.Shape.Eval(t, failuremode.ModeSiteNetworkDegraded, failuremode.SiteScope(site.Name)); active {
					return strength
				}
				return 0
			}
			env.trunkDegradation = func(fqdn string, t time.Time) float64 {
				if active, strength := tick.Shape.Eval(t, failuremode.ModeTrunkSIPFailure, failuremode.TrunkScope(fqdn)); active {
					return strength
				}
				return 0
			}
		}
		batch, work := source.advance(tick.Now, env)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if newTick && tick.FreshArea != nil && tick.FreshArea(area) {
			batch.Edge = plan.sample(source, tick.Now, env)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if work != nil {
			work.observe(tick, len(batch.Versions))
		} else if demand.Records && batch.Edge != nil && len(batch.Edge.Versions) > 0 {
			// Both record projectors consume this fresh cohort. Give them a
			// handoff without adding a scheduled read or binding other families.
			tick.Source(recordCollector)
			tick.Source("")
		}
		return batch, nil
	}, nil
}

// NewProjection returns metadata and the typed logs projector for an enabled
// family. Bind the projector through the prepared bridge before composing it.
func NewProjection() (common.Family, func(context.Context, *common.Tick, *callfacts.Batch) error) {
	return common.Family{
		Collectors: []common.Collector{{Name: recordCollector, Transport: common.TransportGraph, Interval: pollInterval}},
		Signals:    []core.SignalClass{core.OTLPLogs},
	}, Project
}

// Project buffers the three Teams call-record event types from the shared
// accepted versions. The parent emitter stamps the common wire envelope.
func Project(ctx context.Context, tick *common.Tick, batch *callfacts.Batch) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	projectVersions(tick, batch.Versions)
	if tick.AreaMode == common.AreaResumed && batch.Edge != nil {
		projectVersions(tick, batch.Edge.Versions)
	}
	return nil
}

func projectVersions(tick *common.Tick, versions []callfacts.Version) {
	for _, version := range versions {
		for name, record := range ProjectLogs(tick.World.TenantID, version) {
			record.EventName = name
			tick.Emitter.Log(common.TransportGraph, record)
		}
	}
}
