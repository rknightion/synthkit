// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/rknightion/synthkit/internal/construct/graph2otel"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/defender-alerts"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/defender-device-activity"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/defender-device-state"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/defender-office"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/defender-tvm"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/entra-apps"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/entra-directory"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/entra-governance"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/entra-policy"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/entra-risk"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/entra-signin"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/exchange-config"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/exchange-trace"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/intune-analytics"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/intune-config"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/intune-devices"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/intune-platform"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/intune-updates"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/m365-audit"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/m365-health"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/m365-sharepoint"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/m365-teams"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/mdca"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/purview"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/selfobs-collectors"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/selfobs-exporter"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/teams-call-metrics"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/teams-calls"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/teams-network"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/teams-phone"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/teams-pstn"
	"github.com/rknightion/synthkit/internal/construct/graph2otel/teams-voiceapps"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/failuremode"
	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"go.yaml.in/yaml/v4"
)

type graph2otelWorkloadNumber float64

func (n *graph2otelWorkloadNumber) UnmarshalYAML(node *yaml.Node) error {
	var value float64
	if err := node.Decode(&value); err != nil {
		// The decoder can include the entire scalar for malformed explicit tags.
		// Keep the location but never return the rejected value or the decoder error.
		return &yaml.TypeError{Errors: []string{
			fmt.Sprintf("line %d, column %d: teams_call_workload value must be a YAML number", node.Line, node.Column),
		}}
	}
	*n = graph2otelWorkloadNumber(value)
	return nil
}

// graph2otelTeamsCallWorkload is the YAML form of teamscalls.WorkloadProfile.
type graph2otelTeamsCallWorkload struct {
	// Employee starts per seat at that seat's local busy-hour peak.
	EmployeeStartsPerSeatBusyHour graph2otelWorkloadNumber `yaml:"employee_starts_per_seat_busy_hour"`
	// Tenant-wide offered inbound calls per hour at simultaneous local peaks.
	OfferedInboundPerBusyHour graph2otelWorkloadNumber `yaml:"offered_inbound_per_busy_hour"`
	// Fraction of offered inbound calls to assigned service numbers, from 0 to 1.
	ServiceInboundShare graph2otelWorkloadNumber `yaml:"service_inbound_share"`
	// Fraction of employee starts by assigned subscribers that are outbound phone calls, from 0 to 1.
	EmployeeOutboundShare graph2otelWorkloadNumber `yaml:"employee_outbound_share"`
}

func (c *graph2otelTeamsCallWorkload) profile() *teamscalls.WorkloadProfile {
	if c == nil {
		return nil
	}
	return &teamscalls.WorkloadProfile{
		EmployeeStartsPerSeatBusyHour: float64(c.EmployeeStartsPerSeatBusyHour),
		OfferedInboundPerBusyHour:     float64(c.OfferedInboundPerBusyHour),
		ServiceInboundShare:           float64(c.ServiceInboundShare),
		EmployeeOutboundShare:         float64(c.EmployeeOutboundShare),
	}
}

// graph2otelConfig keeps family-specific YAML strict while families stay
// isolated from each other and from the parent construct package.
type graph2otelConfig struct {
	// Tenant sets fictional identity and topology shared by the enabled families.
	Tenant common.TenantConfig `yaml:"tenant,omitempty"`
	// DeviceCount selects the first users in census order for Intune and Defender device families.
	// Defaults to one primary workstation per user to model an individually assigned fleet. Zero selects none.
	DeviceCount *int `yaml:"device_count,omitempty" json:",omitempty"`
	// Voice assigns existing tenant reservations and declares shared app and SIP inventory.
	Voice *voicefacts.Declaration `yaml:"voice,omitempty" json:",omitempty"`
	// TeamsCallWorkload sets literal demand for enabled call-derived families. Omit for employee-only defaults.
	TeamsCallWorkload      *graph2otelTeamsCallWorkload  `yaml:"teams_call_workload,omitempty" json:",omitempty"`
	TeamsCalls             teamscalls.Config             `yaml:"teams_calls,omitempty"`
	TeamsCallMetrics       teamscallmetrics.Config       `yaml:"teams_call_metrics,omitempty"`
	TeamsPstn              teamspstn.Config              `yaml:"teams_pstn,omitempty"`
	TeamsVoiceapps         teamsvoiceapps.Config         `yaml:"teams_voiceapps,omitempty"`
	TeamsNetwork           teamsnetwork.Config           `yaml:"teams_network,omitempty"`
	TeamsPhone             teamsphone.Config             `yaml:"teams_phone,omitempty"`
	M365Teams              m365teams.Config              `yaml:"m365_teams,omitempty"`
	M365Health             m365health.Config             `yaml:"m365_health,omitempty"`
	SelfobsCollectors      selfobscollectors.Config      `yaml:"selfobs_collectors,omitempty"`
	EntraSignin            entrasignin.Config            `yaml:"entra_signin,omitempty"`
	EntraRisk              entrarisk.Config              `yaml:"entra_risk,omitempty"`
	EntraDirectory         entradirectory.Config         `yaml:"entra_directory,omitempty"`
	EntraApps              entraapps.Config              `yaml:"entra_apps,omitempty"`
	EntraPolicy            entrapolicy.Config            `yaml:"entra_policy,omitempty"`
	EntraGovernance        entragovernance.Config        `yaml:"entra_governance,omitempty"`
	IntuneDevices          intunedevices.Config          `yaml:"intune_devices,omitempty"`
	IntuneConfig           intuneconfig.Config           `yaml:"intune_config,omitempty"`
	IntuneUpdates          intuneupdates.Config          `yaml:"intune_updates,omitempty"`
	IntuneAnalytics        intuneanalytics.Config        `yaml:"intune_analytics,omitempty"`
	IntunePlatform         intuneplatform.Config         `yaml:"intune_platform,omitempty"`
	M365Audit              m365audit.Config              `yaml:"m365_audit,omitempty"`
	ExchangeConfig         exchangeconfig.Config         `yaml:"exchange_config,omitempty"`
	ExchangeTrace          exchangetrace.Config          `yaml:"exchange_trace,omitempty"`
	M365Sharepoint         m365sharepoint.Config         `yaml:"m365_sharepoint,omitempty"`
	Purview                purview.Config                `yaml:"purview,omitempty"`
	DefenderDeviceActivity defenderdeviceactivity.Config `yaml:"defender_device_activity,omitempty"`
	DefenderDeviceState    defenderdevicestate.Config    `yaml:"defender_device_state,omitempty"`
	DefenderAlerts         defenderalerts.Config         `yaml:"defender_alerts,omitempty"`
	DefenderOffice         defenderoffice.Config         `yaml:"defender_office,omitempty"`
	DefenderTvm            defendertvm.Config            `yaml:"defender_tvm,omitempty"`
	Mdca                   mdca.Config                   `yaml:"mdca,omitempty"`
	SelfobsExporter        selfobsexporter.Config        `yaml:"selfobs_exporter,omitempty"`

	topology *common.TenantTopology
}

// ResolveIntegration prepares the one declaration's topology for both set
// admission and Build. It runs after the final seed is resolved.
func (c *graph2otelConfig) ResolveIntegration(fx *fixture.Set) error {
	topology, err := graph2otel.ResolveDeclaration(c.Tenant, fx)
	if err != nil {
		return err
	}
	c.topology = topology
	return nil
}

// FailureTargets projects the same admitted topology that Build materialises.
func (c *graph2otelConfig) FailureTargets() []failuremode.Target {
	if c.topology == nil {
		return nil
	}
	return c.topology.FailureTargets()
}

// IdentityClaims guards both tenant series and the unlabelled process metrics.
func (c *graph2otelConfig) IdentityClaims() [][2]string {
	var claims [][2]string
	if c.topology != nil {
		claims = append(claims, [2]string{"graph2otel tenant", c.topology.TenantID()})
	}
	if c.SelfobsExporter.Enabled {
		claims = append(claims, [2]string{"graph2otel process writer", graph2otel.Kind})
	}
	return claims
}

func registerGraph2otel(reg *core.Registry) {
	reg.RegisterConstruct(core.ConstructReg{
		Kind: graph2otel.Kind, Doc: "Graph2otel exporter with a shared fictional tenant and explicitly enabled signal families",
		Scope: core.ScopeSubstrate, Group: core.GroupIntegration,
		NewConfig: func() any { return &graph2otelConfig{} },
		Build:     buildGraph2otel, OTLPMetricProducer: fixedMetricProducer(producerOTLPNative),
		FailureModes: []failuremode.Mode{
			{Name: failuremode.ModeSiteNetworkDegraded, Axis: failuremode.AxisSite, Help: "Degrade synthetic call network quality at the selected tenant site"},
			{Name: failuremode.ModeTrunkSIPFailure, Axis: failuremode.AxisTrunk, Help: "Increase synthetic SIP failures on the selected Direct Routing trunk"},
		},
	})
}

// graph2otelAuthoringError carries only the summaries of the two validators
// whose errors exclude authored values. It never wraps a general Build error.
type graph2otelAuthoringError string

func (e graph2otelAuthoringError) Error() string { return string(e) }

// Graph2otelAuthoringSummary returns an explicitly safe authoring diagnostic,
// not the text of the surrounding runner or construct error.
func Graph2otelAuthoringSummary(err error) string {
	var summary graph2otelAuthoringError
	if errors.As(err, &summary) {
		return summary.Error()
	}
	return ""
}

const (
	graphAreaEntraSignin     common.Area = "entra-signin"
	graphAreaExchangeConfig  common.Area = "exchange-config"
	graphAreaM365Teams       common.Area = "m365-teams"
	graphAreaTeamsCallsVoice common.Area = "teams-calls-voice"
	graphAreaTeamsPhone      common.Area = "teams-phone"
)

func bindGraph2otelRuntimeArea(area common.Area, build func() (common.Family, error)) (common.Family, error) {
	f, err := build()
	if err != nil || !f.RuntimeObservable {
		return f, err
	}
	if !slices.Contains(f.Signals, core.OTLPMetrics) || !slices.Contains(f.Signals, core.OTLPLogs) {
		return common.Family{}, fmt.Errorf("runtime area %q requires both native signal classes", area)
	}
	// BuildWithWorld validates labelled emitters, including duplicate areas and
	// the exclusion of scheduled log witnesses and poll observers.
	f.Area = area
	return f, nil
}

type graph2otelAreaBinding struct {
	families []common.Family
	prepare  common.Prepare
}

func buildGraph2otel(raw any, fx *fixture.Set) (core.Construct, error) {
	c, ok := raw.(*graph2otelConfig)
	if !ok || c == nil {
		return nil, fmt.Errorf("graph2otel: unexpected config type %T", raw)
	}
	topology := c.topology
	if topology == nil {
		var err error
		topology, err = graph2otel.ResolveDeclaration(c.Tenant, fx)
		if err != nil {
			return nil, err
		}
	}
	world := topology.NewWorld()
	count := 0
	if c.DeviceCount != nil {
		count = *c.DeviceCount
	} else if c.IntuneDevices.Enabled || c.IntuneConfig.Enabled || c.IntuneUpdates.Enabled ||
		c.IntuneAnalytics.Enabled || c.IntunePlatform.Enabled || c.DefenderDeviceActivity.Enabled || c.DefenderDeviceState.Enabled || c.DefenderTvm.Enabled {
		count = len(world.Users)
	}
	roster, err := devicefacts.NewRoster(world, count)
	if err != nil {
		return nil, fmt.Errorf("graph2otel device_count: %w", err)
	}
	return buildGraph2otelWithRoster(c, world, roster)
}

func buildGraph2otelWithRoster(c *graph2otelConfig, world *common.World, roster []devicefacts.Device) (core.Construct, error) {
	// Admit the whole read-only slice before binding any family. Individual
	// projections can check only the subset of product keys they consume.
	if err := devicefacts.ValidateRoster(world, roster); err != nil {
		return nil, err
	}
	var voice *voicefacts.Inventory
	if c.Voice != nil {
		var err error
		voice, err = voicefacts.NewFromDeclaration(world, *c.Voice)
		if err != nil {
			return nil, graph2otelAuthoringError("graph2otel voice declaration: " + err.Error())
		}
	}
	families, teamsPrepare, err := buildGraph2otelCalls(c, world, voice, c.TeamsCallWorkload.profile())
	if err != nil {
		return nil, err
	}
	type familyBuilder struct {
		name  string
		build func() (common.Family, error)
	}
	appendFamilies := func(builders ...familyBuilder) error {
		for _, b := range builders {
			family, err := b.build()
			if err != nil {
				return fmt.Errorf("graph2otel %s: %w", b.name, err)
			}
			families = append(families, family)
		}
		return nil
	}
	if err := appendFamilies(
		familyBuilder{"teams-network", c.TeamsNetwork.Build},
		familyBuilder{string(graphAreaM365Teams), func() (common.Family, error) {
			return bindGraph2otelRuntimeArea(graphAreaM365Teams, c.M365Teams.Build)
		}},
		familyBuilder{"m365-health", c.M365Health.Build},
		familyBuilder{"selfobs-collectors", c.SelfobsCollectors.Build},
	); err != nil {
		return nil, err
	}
	var apps directoryfacts.ApplicationInventory
	if c.EntraDirectory.Enabled || c.EntraRisk.Enabled || c.EntraApps.Enabled || c.EntraGovernance.Enabled || c.DefenderTvm.Enabled {
		apps, err = directoryfacts.NewApplicationInventory(world)
		if err != nil {
			return nil, fmt.Errorf("graph2otel Entra applications: %w", err)
		}
	}
	entra, err := bindGraph2otelEntra(c, &apps)
	if err != nil {
		return nil, err
	}
	families = append(families, entra.families...)
	messages := graphMessageSource(world, c.DefenderOffice.Enabled)
	if err := appendFamilies(
		familyBuilder{"intune-devices", func() (common.Family, error) { return c.IntuneDevices.BuildWithRoster(world, roster) }},
		familyBuilder{"intune-config", func() (common.Family, error) { return c.IntuneConfig.BuildWithRoster(world, roster) }},
		familyBuilder{"intune-updates", func() (common.Family, error) { return c.IntuneUpdates.BuildWithRoster(world, roster) }},
		familyBuilder{"intune-analytics", func() (common.Family, error) { return c.IntuneAnalytics.BuildWithRoster(world, roster) }},
		familyBuilder{"intune-platform", func() (common.Family, error) { return c.IntunePlatform.BuildWithRoster(world, roster) }},
		familyBuilder{"m365-audit", c.M365Audit.Build},
		familyBuilder{string(graphAreaExchangeConfig), func() (common.Family, error) {
			return bindGraph2otelRuntimeArea(graphAreaExchangeConfig, func() (common.Family, error) { return c.ExchangeConfig.Build(world) })
		}},
		familyBuilder{"exchange-trace", func() (common.Family, error) {
			return c.ExchangeTrace.Build(messages)
		}},
		familyBuilder{"m365-sharepoint", c.M365Sharepoint.Build},
		familyBuilder{"purview", c.Purview.Build},
		familyBuilder{"defender-device-activity", func() (common.Family, error) { return c.DefenderDeviceActivity.BuildWithRoster(world, roster) }},
		familyBuilder{"defender-device-state", func() (common.Family, error) { return c.DefenderDeviceState.BuildWithRoster(world.TenantID, roster) }},
		familyBuilder{"defender-alerts", c.DefenderAlerts.Build},
		familyBuilder{"defender-office", func() (common.Family, error) {
			return c.DefenderOffice.BuildWithEpisodes(officeEpisodes(messages))
		}},
		familyBuilder{"defender-tvm", func() (common.Family, error) { return c.DefenderTvm.BuildWithFacts(world.TenantID, roster, &apps) }},
		familyBuilder{"mdca", func() (common.Family, error) { return c.Mdca.Build(world.TenantID) }},
		familyBuilder{"selfobs-exporter", c.SelfobsExporter.Build},
	); err != nil {
		return nil, err
	}
	if !c.SelfobsCollectors.Enabled {
		return graph2otel.BuildWithWorld(world, families, teamsPrepare, nil, false)
	}
	// Hash the effective declaration, not a workload with no call consumer.
	// Do not mutate the admitted config or hash runtime fixture data.
	effective := *c
	if teamsPrepare == nil {
		effective.TeamsCallWorkload = nil
	}
	canonical, err := json.Marshal(struct {
		TenantID    string            `json:"tenant_id"`
		Declaration *graph2otelConfig `json:"declaration"`
	}{TenantID: world.TenantID, Declaration: &effective})
	if err != nil {
		return nil, fmt.Errorf("graph2otel: canonical startup declaration: %w", err)
	}
	// Use the declaration already admitted as the sole process metric writer.
	// A tenant-only build cannot infer uniqueness from its local configuration.
	return graph2otel.BuildWithWorld(world, families, teamsPrepare, canonical, c.SelfobsExporter.Enabled)
}
