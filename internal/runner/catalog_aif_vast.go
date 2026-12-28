// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"github.com/rknightion/synthkit/internal/construct/vast"
	"github.com/rknightion/synthkit/internal/core"
)

func registerAIFVast(reg *core.Registry) {
	reg.RegisterConstruct(withMetricProducer(core.ConstructReg{
		Kind: "vast", Doc: "VAST 4.2 to 4.4 external exporter. Select storage with gpu_storage_clusters.",
		Scope: core.ScopeSubstrate, Group: core.GroupIntegration,
		NewConfig: func() any { return &vast.Config{} }, Build: vast.New,
		FailureModes: vast.FailureModes(),
	}, producerPromRW))
}
