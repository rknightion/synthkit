// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"github.com/rknightion/synthkit/internal/construct/slurm"
	"github.com/rknightion/synthkit/internal/core"
)

func registerAIFSlurm(reg *core.Registry) {
	reg.RegisterConstruct(withMetricProducer(core.ConstructReg{
		Kind: "slurm", Doc: "Slurm 25.11 OpenMetrics gauges and controller completion logs for one GPU scheduler",
		Scope: core.ScopeSubstrate, Group: core.GroupIntegration,
		NewConfig: func() any { return &slurm.Config{} }, Build: slurm.New,
		FailureModes: slurm.FailureModes(),
	}, producerPromRW))
}
