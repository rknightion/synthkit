// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"fmt"
	"slices"

	teamscallmetrics "github.com/rknightion/synthkit/internal/construct/graph2otel/teams-call-metrics"
	teamscalls "github.com/rknightion/synthkit/internal/construct/graph2otel/teams-calls"
	teamspstn "github.com/rknightion/synthkit/internal/construct/graph2otel/teams-pstn"
	teamsvoiceapps "github.com/rknightion/synthkit/internal/construct/graph2otel/teams-voiceapps"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
)

// buildGraph2otelCalls replaces the call and phone registration stubs. The
// caller supplies the exporter's world and its single resolved voice inventory.
func buildGraph2otelCalls(c *graph2otelConfig, world *common.World, voice *voicefacts.Inventory, profile *teamscalls.WorkloadProfile) ([]common.Family, common.Prepare, error) {
	var families []common.Family
	if c.TeamsPhone.Enabled {
		family, err := bindGraph2otelRuntimeArea(graphAreaTeamsPhone, func() (common.Family, error) {
			return c.TeamsPhone.BuildWithInventory(world, voice)
		})
		if err != nil {
			return nil, nil, fmt.Errorf("graph2otel teams-phone: %w", err)
		}
		families = append(families, family)
	}
	// Match the business projectors installed below, not the interval gauges
	// or the signal classes they add to the grouped family.
	demand := teamscalls.EdgeDemand{
		Records:   c.TeamsCalls.Enabled || c.TeamsCallMetrics.Enabled,
		PSTN:      c.TeamsPstn.Enabled,
		VoiceApps: c.TeamsVoiceapps.Enabled,
	}
	if !demand.Records && !demand.PSTN && !demand.VoiceApps {
		return families, nil, nil
	}
	source, err := teamscalls.NewPreparationForWorldWithEdge(world, voice, profile, graphAreaTeamsCallsVoice, demand)
	if err != nil {
		return nil, nil, graph2otelAuthoringError("graph2otel teams_call_workload: " + err.Error())
	}
	bridge := common.NewPrepared(source)
	var projections []common.Family
	if c.TeamsCalls.Enabled {
		family, project := teamscalls.NewProjection()
		family.Emit = bridge.Project(project)
		projections = append(projections, withCallCollectorIntervals(family))
	}
	if c.TeamsCallMetrics.Enabled {
		family, err := c.TeamsCallMetrics.Build()
		if err != nil {
			return nil, nil, fmt.Errorf("graph2otel teams-call-metrics: %w", err)
		}
		family.Emit = bridge.Project(teamscallmetrics.NewProjector())
		projections = append(projections, withCallCollectorIntervals(family))
	}
	if demand.PSTN {
		family, project := teamspstn.NewReportFamily()
		family.Emit = bridge.Project(project)
		projections = append(projections, family)
	}
	if demand.VoiceApps {
		family, project := teamsvoiceapps.NewProjection(voice, nil, nil)
		family.Emit = bridge.Project(project)
		projections = append(projections, withCallCollectorIntervals(family))
	}
	group, err := groupGraph2otelCalls(projections)
	if err != nil {
		return nil, nil, err
	}
	return append(families, group), bridge.Prepare, nil
}

// The prepared batch is shared, but only enabled projections contribute
// output metadata. In particular call metrics can stand alone without logs.
func groupGraph2otelCalls(projections []common.Family) (common.Family, error) {
	group := common.Family{Area: graphAreaTeamsCallsVoice, RuntimeObservable: true}
	for _, f := range projections {
		if f.Emit == nil || f.Area != "" || !f.NativeLogSchedule.IsZero() || f.AccountPolls != nil || f.AfterPolls != nil {
			return common.Family{}, fmt.Errorf("graph2otel %s: expected an unassigned emitting projection", group.Area)
		}
		for _, collector := range f.Collectors {
			// Keep conflicting descriptors visible to BuildWithWorld's validation.
			if !slices.Contains(group.Collectors, collector) {
				group.Collectors = append(group.Collectors, collector)
			}
		}
		for _, signal := range f.Signals {
			if !slices.Contains(group.Signals, signal) {
				group.Signals = append(group.Signals, signal)
			}
		}
	}
	group.Emit = func(ctx context.Context, tick *common.Tick) error {
		for _, f := range projections {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := f.Emit(ctx, tick); err != nil {
				return err
			}
		}
		return nil
	}
	return group, nil
}

// Preserve the configuration gauge the stubs supplied. The emitter deduplicates
// it by logical collector, and it does not claim any poll ran. The PSTN projector
// already reports its intervals and does not need this wrapper.
func withCallCollectorIntervals(f common.Family) common.Family {
	if !slices.Contains(f.Signals, core.OTLPMetrics) {
		f.Signals = append(f.Signals, core.OTLPMetrics)
	}
	emit, collectors := f.Emit, f.Collectors
	f.Emit = func(ctx context.Context, tick *common.Tick) error {
		for _, collector := range collectors {
			tick.Emitter.CollectorInterval(collector)
		}
		if len(collectors) == 1 {
			tick.FreshSource(collectors[0].Name)
		}
		return emit(ctx, tick)
	}
	return f
}
