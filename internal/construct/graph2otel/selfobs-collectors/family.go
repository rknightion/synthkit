// SPDX-License-Identifier: AGPL-3.0-only

// Package selfobscollectors owns the graph2otel selfobs-collectors family.
package selfobscollectors

import (
	"context"
	"fmt"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Config gates the selfobs-collectors family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant selfobs-collectors family.
func (c Config) Build() (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	// Model the dev build from graph2otel a9f64b76: its go.mod and Dockerfile
	// select Go 1.27.5. The gauge and startup log describe that exporter,
	// not the Go runtime executing Synthkit.
	build := buildIdentity{version: "dev", goVersion: "go1.27.5"}
	var health *projection
	var startup otlp.LogRecord // Immutable process identity; the emitter owns the one-shot offer.
	return common.Family{
		Signals: []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		AccountPolls: func(tick *common.Tick) error {
			if health == nil {
				specs := make([]collectorSpec, 0, len(tick.Collectors))
				for _, c := range tick.Collectors {
					specs = append(specs, collectorSpec{name: c.Name, transport: string(c.Transport), interval: c.Interval})
				}
				health = newProjection(tick.World.TenantID, tick.Process.Started, specs)
			}
			// Reject malformed or duplicate observations without dropping other
			// collectors' completed runs. Keep only the first diagnostic.
			var firstErr error
			for _, poll := range tick.Polls.Completed() {
				if err := health.observePoll(tick.Now, poll, tick.CollectorActive(poll.Collector)); err != nil && firstErr == nil {
					firstErr = fmt.Errorf("collector health: %w", err)
				}
			}
			return firstErr
		},
		AfterPolls: func(_ context.Context, tick *common.Tick) error {
			for _, c := range tick.Collectors {
				// The emitter already deduplicates intervals from registration
				// stubs and this enabled-roster snapshot.
				if tick.CollectorActive(c.Name) {
					tick.Emitter.CollectorInterval(c)
				}
			}
			for _, m := range health.metrics(tick.Now, tick.CollectorActive) {
				tick.Emitter.Metric(m)
			}
			if tick.Process.PublishBuildInfo {
				tick.Emitter.ProcessMetric(build.info(tick.Now))
			}
			if startup.EventName == "" {
				startup, _ = build.startup(tick.World.TenantID, tick.Process.Started, tick.Process.CanonicalConfig)
			}
			if startup.EventName != "" {
				tick.Emitter.StartupLog(startup)
			}
			return nil
		},
	}, nil
}
