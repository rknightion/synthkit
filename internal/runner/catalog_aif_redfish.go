// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"github.com/rknightion/synthkit/internal/construct/redfish"
	"github.com/rknightion/synthkit/internal/core"
)

func registerAIFRedfish(reg *core.Registry) {
	reg.RegisterConstruct(withMetricProducer(core.ConstructReg{
		Kind: "redfish", Doc: "SAPCC Redfish exporter metrics and iDRAC syslog for H100 HGX nodes",
		Scope: core.ScopeSubstrate, Group: core.GroupIntegration,
		NewConfig: func() any { return &redfish.Config{} }, Build: redfish.New,
		FailureModes: redfish.FailureModes(),
	}, producerPromRW))
}
