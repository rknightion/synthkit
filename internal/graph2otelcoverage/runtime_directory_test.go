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

const directoryTenant = "dddddddd-dddd-8ddd-addd-dddddddddddd"

// At 752c2ae these Graph mappers leave Event.Timestamp unset, including
// twins carrying assessment, decision or credential dates as attributes.
func entraSnapshot(name string) bool {
	switch name {
	case "entra.deleted_item", "entra.domain", "entra.license_group_error", "entra.user_registration",
		"entra.privileged_group", "entra.app_signin_activity", "entra.directory_sync_error":
		return true
	case "entra.risky_agent", "entra.risky_service_principal", "entra.risky_user":
		return true
	case "entra.agent_blueprint", "entra.agent_blueprint_principal", "entra.agent_identity",
		"entra.app_credential", "entra.application", "entra.consent_grant",
		"entra.federated_identity_credential", "entra.service_principal":
		return true
	case "entra.auth_method_configuration", "entra.auth_methods_policy", "entra.auth_strength_policy",
		"entra.conditional_access_policy", "entra.cross_tenant_access_default", "entra.cross_tenant_access_policy",
		"entra.gsa_filtering_policy", "entra.gsa_forwarding_profile", "entra.named_location",
		"entra.related_tenant", "entra.tenant_policy":
		return true
	case "entra.access_review", "entra.access_review_decision", "entra.access_review_instance",
		"entra.directory_recovery_job", "entra.directory_recovery_snapshot", "entra.pim_alert",
		"entra.pim_role_policy", "entra.recommendation", "entra.role_definition",
		"entra.role_member", "entra.secure_score_control", "entra.secure_score_control_profile":
		return true
	}
	return false
}

// The eight-seat coverage tenant is cloud-only. Take a separate registered
// snapshot of an established hybrid tenant for the complete directory census,
// including rare assignment conflicts and retired application registrations.
func captureDirectory(t *testing.T, cat catalogue, start time.Time) (capture, capture) {
	t.Helper()
	ms, ls := captureEntraFrames(t, []byte(`name: directory-census
environments:
  - name: prod
integrations:
  graph2otel:
    selfobs_collectors: {enabled: true}
    tenant:
      id: `+directoryTenant+`
      user_count: 2000
      sites:
        - {name: West, country: GB, time_zone: UTC, subnets: [192.0.2.0/24, "2001:db8::/64"]}
        - {name: East, country: GB, time_zone: UTC, subnets: [198.51.100.0/24]}
    entra_apps: {enabled: true}
    entra_policy: {enabled: true}
    entra_directory: {enabled: true}
`), start)
	census, err := observed(cat, directoryTenant, ms, ls)
	if err != nil {
		t.Fatal(err)
	}

	const metric = "entra.app.credential.signin.stale.total"
	const event = "entra.directory_sync_error"
	without, err := observed(cat, directoryTenant, withoutMetric(ms, metric), withoutEvent(ls, event))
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

// This override affects the catalogue alone. Each dashboard attempt uses
// its own intact capture, including its own tenant picker.
func withDirectoryCensus(census capture, fallback inputWitness) inputWitness {
	return func(r requirement) (bool, error) {
		// The small tenant has a single ownerless pilot and only IPv4.
		if r.expr == nil && (r.signal.family == "entra-directory" || r.signal.name == "entra.agent_identity" || r.signal.name == "entra.named_location") {
			return census.witness(r)
		}
		return fallback(r)
	}
}

func captureEntraFrames(t *testing.T, raw []byte, ticks ...time.Time) ([]otlp.MetricResource, []otlp.LogResource) {
	t.Helper()
	reg := runner.Catalog()
	bp, err := blueprint.Load(raw, reg)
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
	for _, now := range ticks {
		if err := run.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}

	}
	return metrics.Captured(), logs.Captured()
}
