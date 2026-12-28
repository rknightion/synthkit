// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"context"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// The small shared fixture seldom encounters an investigation. Observe a larger
// office at normal volume, keeping its entire witness separate from other tenants.
func captureDefenderAlerts(t *testing.T, c catalogue) func(inputWitness) inputWitness {
	t.Helper()
	const tenant = "dddddddd-dddd-8ddd-addd-dddddddddddd"
	const raw = `name: graph2otel-defender-alerts
environments:
  - name: prod
integrations:
  graph2otel:
    selfobs_collectors: {enabled: true}
    tenant:
      id: ` + tenant + `
      domain: office.example.org
      user_count: 1000
    defender_alerts: {enabled: true}
`
	reg := runner.Catalog()
	bp, err := blueprint.Load([]byte(raw), reg)
	if err != nil {
		t.Fatal(err)
	}
	metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
	metrics.Capture, logs.Capture = true, true
	run := runner.New(runner.Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, runner.Options{SendShards: 1, SendDrainDeadline: time.Second})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	}()
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	start := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	for day := range 5 {
		for poll := range 32 {
			at := start.AddDate(0, 0, day).Add(time.Duration(poll) * 15 * time.Minute)
			if err := run.RunOnce(ctx, at); err != nil {
				t.Fatalf("Defender poll at %s: %v", at, err)
			}
		}
	}
	frames := logs.Captured()
	checkStartup(t, tenant, start, frames)
	counts := map[string]int{}
	for _, frame := range withoutEvent(frames, "graph2otel.startup") {
		for _, row := range frame.Records {
			if row.Attrs["ingest_transport"] != "blob" || row.Time.IsZero() || !row.Time.Before(row.ObservedTime) {
				t.Fatalf("%s: wrong Defender route or event clock", row.EventName)
			}
			counts[row.EventName]++
		}
	}
	t.Logf("registered Defender office event counts: %v", counts)
	obs, err := observed(c, tenant, metrics.Captured(), frames)
	if err != nil {
		t.Fatal(err)
	}
	return func(other inputWitness) inputWitness {
		bound := obs.fixtureWitness(c, tenant)
		return func(r requirement) (bool, error) {
			if r.signal.family == "defender-alerts" {
				if ok, err := bound(r); r.expr == nil || ok || err != nil {
					return ok, err
				}
			}
			return other(r)
		}
	}
}
