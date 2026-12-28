// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"github.com/rknightion/synthkit/internal/construct/bcm"
	"github.com/rknightion/synthkit/internal/core"
)

func registerAIFBcm(reg *core.Registry) {
	reg.RegisterConstruct(withMetricProducer(core.ConstructReg{
		Kind: "bcm", Doc: "Base Command Manager CMDaemon exporter for selected GPU pools",
		Scope: core.ScopeSubstrate, Group: core.GroupIntegration,
		NewConfig: func() any { return &bcm.Config{} }, Build: bcm.New,
		FailureModes: bcm.FailureModes(),
	}, producerPromRW))
}
