// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"github.com/rknightion/synthkit/internal/construct/spectrumx"
	"github.com/rknightion/synthkit/internal/core"
)

func registerAIFSpectrumx(reg *core.Registry) {
	reg.RegisterConstruct(core.ConstructReg{
		Kind: "spectrumx", Doc: "Spectrum-X Cumulus 5.16 switch gauges and syslog, direct or via NetQ 5.3",
		Scope: core.ScopeSubstrate, Group: core.GroupIntegration,
		NewConfig: func() any { return &spectrumx.Config{} }, Build: spectrumx.New,
		FailureModes: spectrumx.FailureModes(), OTLPMetricProducer: fixedMetricProducer(producerOTLPNative),
	})
}
