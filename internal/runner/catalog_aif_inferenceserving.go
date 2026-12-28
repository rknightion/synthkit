// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"github.com/rknightion/synthkit/internal/construct/inferenceserving"
	"github.com/rknightion/synthkit/internal/core"
)

func registerAIFInferenceserving(reg *core.Registry) {
	reg.RegisterConstruct(withMetricProducer(core.ConstructReg{
		Kind: "inference_serving", Doc: "vLLM v0.30.0 metrics on scheduled H100 HGX pods",
		Scope: core.ScopeSubstrate, Group: core.GroupIntegration,
		NewConfig: func() any { return &inferenceserving.Config{} }, Build: inferenceserving.New,
		FailureModes: inferenceserving.FailureModes(),
	}, producerPromRW))
}
