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
	if !c.TeamsCalls.Enabled && !c.TeamsCallMetrics.Enabled && !c.TeamsPstn.Enabled && !c.TeamsVoiceapps.Enabled {
		return families, nil, nil
	}
	source, err := teamscalls.NewPreparationForWorld(world, voice, profile)
	if err != nil {
		return nil, nil, graph2otelAuthoringError("graph2otel teams_call_workload: " + err.Error())
	}
	bridge := common.NewPrepared(source)
	if c.TeamsCalls.Enabled {
		family, project := teamscalls.NewProjection()
		family.Emit = bridge.Project(project)
		families = append(families, withCallCollectorIntervals(family))
	}
	if c.TeamsCallMetrics.Enabled {
		family, err := c.TeamsCallMetrics.Build()
		if err != nil {
			return nil, nil, fmt.Errorf("graph2otel teams-call-metrics: %w", err)
		}
		family.Emit = bridge.Project(teamscallmetrics.NewProjector())
		families = append(families, withCallCollectorIntervals(family))
	}
	if c.TeamsPstn.Enabled {
		family, project := teamspstn.NewReportFamily()
		family.Emit = bridge.Project(project)
		families = append(families, family)
	}
	if c.TeamsVoiceapps.Enabled {
		family, project := teamsvoiceapps.NewProjection(voice, nil, nil)
		family.Emit = bridge.Project(project)
		families = append(families, withCallCollectorIntervals(family))
	}
	return families, bridge.Prepare, nil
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
		return emit(ctx, tick)
	}
	return f
}
