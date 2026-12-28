// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"context"
	"io/fs"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Pinned directory mappers leave Event.Timestamp unset for inventory twins.
func directorySnapshot(name string) bool {
	switch name {
	case "entra.deleted_item", "entra.domain", "entra.license_group_error", "entra.user_registration",
		"entra.privileged_group", "entra.app_signin_activity", "entra.directory_sync_error":
		return true
	}
	return false
}

// The eight-seat coverage tenant is cloud-only. Take a separate registered
// snapshot of an established hybrid tenant for the complete directory census,
// including rare assignment conflicts and retired application registrations.
func captureDirectory(t *testing.T, cat catalogue, start time.Time) (capture, capture) {
	t.Helper()
	const tenant = "dddddddd-dddd-8ddd-addd-dddddddddddd"
	reg := runner.Catalog()
	bp, err := blueprint.Load([]byte(`name: directory-census
environments:
  - name: prod
integrations:
  graph2otel:
    tenant: {id: `+tenant+`, user_count: 2000}
    entra_directory: {enabled: true}
`), reg)
	if err != nil {
		t.Fatal(err)
	}
	metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
	metrics.Capture, logs.Capture = true, true
	run := runner.New(runner.Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, runner.Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	if err := run.RunOnce(t.Context(), start); err != nil {
		t.Fatal(err)
	}
	ms, ls := metrics.Captured(), logs.Captured()
	census, err := observed(cat, tenant, ms, ls)
	if err != nil {
		t.Fatal(err)
	}

	const metric = "entra.app.credential.signin.stale.total"
	const event = "entra.directory_sync_error"
	without, err := observed(cat, tenant, withoutMetric(ms, metric), withoutEvent(ls, event))
	if err != nil {
		t.Fatal(err)
	}
	return census, without
}

func checkDirectoryRemoval(t *testing.T, pending fs.FS, reqs []requirement, baseline inputWitness, without capture) {
	t.Helper()
	problems := checkPending(pending, reqs, withDirectoryCensus(without, baseline))
	if len(problems) != 2 || problems[0].Error() != "catalogue/metric/entra.app.credential.signin.stale.total: uncovered and not pending in entra-directory.json" ||
		problems[1].Error() != "catalogue/log/entra.directory_sync_error: uncovered and not pending in entra-directory.json" {
		t.Fatalf("removing directory gauge and event: %v", problems)
	}
	t.Logf("directory removal correctly failed: %v", problems)
}

// Keep dashboard selectors on their original fixture. Never combine two
// tenants' log keys, picker options or native series to satisfy a requirement.
func withDirectoryCensus(census capture, fallback inputWitness) inputWitness {
	return func(r requirement) (bool, error) {
		if r.signal.family == "entra-directory" && r.expr == nil {
			return census.witness(r)
		}
		return fallback(r)
	}
}
