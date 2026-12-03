// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"encoding/json"
	"fmt"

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
)

// graph2otelConfig keeps family-specific YAML strict while families stay
// isolated from each other and from the parent construct package.
type graph2otelConfig struct {
	// Tenant sets fictional identity and topology shared by the enabled families.
	Tenant                 common.TenantConfig           `yaml:"tenant,omitempty"`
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

// FailureTargets uses the admitted topology also passed to BuildWithTopology.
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

func buildGraph2otel(raw any, fx *fixture.Set) (core.Construct, error) {
	c, ok := raw.(*graph2otelConfig)
	if !ok || c == nil {
		return nil, fmt.Errorf("graph2otel: unexpected config type %T", raw)
	}
	builders := []struct {
		name  string
		build func() (common.Family, error)
	}{
		{"teams-calls", c.TeamsCalls.Build},
		{"teams-call-metrics", c.TeamsCallMetrics.Build},
		{"teams-pstn", c.TeamsPstn.Build},
		{"teams-voiceapps", c.TeamsVoiceapps.Build},
		{"teams-network", c.TeamsNetwork.Build},
		{"teams-phone", c.TeamsPhone.Build},
		{"m365-teams", c.M365Teams.Build},
		{"m365-health", c.M365Health.Build},
		{"selfobs-collectors", c.SelfobsCollectors.Build},
		{"entra-signin", c.EntraSignin.Build},
		{"entra-risk", c.EntraRisk.Build},
		{"entra-directory", c.EntraDirectory.Build},
		{"entra-apps", c.EntraApps.Build},
		{"entra-policy", c.EntraPolicy.Build},
		{"entra-governance", c.EntraGovernance.Build},
		{"intune-devices", c.IntuneDevices.Build},
		{"intune-config", c.IntuneConfig.Build},
		{"intune-updates", c.IntuneUpdates.Build},
		{"intune-analytics", c.IntuneAnalytics.Build},
		{"intune-platform", c.IntunePlatform.Build},
		{"m365-audit", c.M365Audit.Build},
		{"exchange-config", c.ExchangeConfig.Build},
		{"exchange-trace", c.ExchangeTrace.Build},
		{"m365-sharepoint", c.M365Sharepoint.Build},
		{"purview", c.Purview.Build},
		{"defender-device-activity", c.DefenderDeviceActivity.Build},
		{"defender-device-state", c.DefenderDeviceState.Build},
		{"defender-alerts", c.DefenderAlerts.Build},
		{"defender-office", c.DefenderOffice.Build},
		{"defender-tvm", c.DefenderTvm.Build},
		{"mdca", c.Mdca.Build},
		{"selfobs-exporter", c.SelfobsExporter.Build},
	}
	families := make([]common.Family, 0, len(builders))
	for _, b := range builders {
		family, err := b.build()
		if err != nil {
			return nil, fmt.Errorf("graph2otel %s: %w", b.name, err)
		}
		families = append(families, family)
	}
	topology := c.topology
	if topology == nil {
		var err error
		topology, err = graph2otel.ResolveDeclaration(c.Tenant, fx)
		if err != nil {
			return nil, err
		}
	}
	if !c.SelfobsCollectors.Enabled {
		return graph2otel.BuildWithTopology(topology, families, nil)
	}
	// Only the strict synthetic declaration and its admitted tenant go into
	// the fingerprint. Runtime fixtures, destination settings and credentials
	// are not graph2otel declaration fields.
	canonical, err := json.Marshal(struct {
		TenantID    string            `json:"tenant_id"`
		Declaration *graph2otelConfig `json:"declaration"`
	}{TenantID: topology.TenantID(), Declaration: c})
	if err != nil {
		return nil, fmt.Errorf("graph2otel: canonical startup declaration: %w", err)
	}
	// Use the declaration already admitted as the sole process metric writer.
	// A tenant-only build cannot infer uniqueness from its local configuration.
	return graph2otel.BuildWithProcessContext(topology, families, nil, canonical, c.SelfobsExporter.Enabled)
}
