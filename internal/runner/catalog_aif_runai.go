// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"github.com/rknightion/synthkit/internal/construct/runai"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
)

func registerAIFRunai(reg *core.Registry) {
	reg.RegisterConstruct(withMetricProducer(core.ConstructReg{
		Kind: "runai", Doc: "Run:ai v2.17 scheduler allocation and project queues on Kubernetes",
		Scope: core.ScopeSubstrate, Group: core.GroupIntegration,
		NewConfig: func() any { return &runai.Config{} }, Build: runai.New,
		FailureModes: fixture.GPUFailureModes("runai"),
	}, producerPromRW))
}
