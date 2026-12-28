// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"context"
	"maps"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestRegisteredExchangeInventory(t *testing.T) {
	raw, err := os.ReadFile("../../e2e/fixtures/graph2otel-coverage.yaml")
	if err != nil {
		t.Fatal(err)
	}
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
	start := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	for _, at := range []time.Time{start, start.Add(5 * time.Minute), start.Add(time.Hour)} {
		if err := run.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
	}
	metricFrames, logFrames := metrics.Captured(), logs.Captured()
	const (
		accepted  = "m365.exchange_accepted_domain"
		audit     = "m365.exchange_audit_config"
		connector = "m365.exchange_connector"
		dkim      = "m365.exchange_dkim_config"
		mailbox   = "m365.exchange_mailbox"
		org       = "m365.exchange_org_config"
	)
	fields := map[string][]string{
		accepted:                                 {"exchange_version", "federated_organization_link"},
		audit:                                    {"unified_audit_log_first_opt_in_date"},
		connector:                                {"comment", "when_changed", "when_created"},
		dkim:                                     {"key_creation_time", "last_checked", "rotate_on_date"},
		mailbox:                                  {"issue_warning_quota", "prohibit_send_quota", "prohibit_send_receive_quota", "when_mailbox_created"},
		org:                                      nil,
		"m365.exchange_audit_bypass":             {"identity"},
		"m365.exchange_connection_filter_policy": {"identity"},
		"m365.exchange_outbound_spam_policy":     {"identity"},
		"m365.exchange_remote_domain":            {"domain"},
		"m365.exchange_transport_rule":           {"id", "name"},
		"m365.inbox_rule":                        {"identity", "mailbox_owner_id"},
		"m365.mailbox_delegation":                {"mailbox", "kind", "trustee"},
		"m365.mailbox_usage":                     {"user_principal_name", "last_activity_date"},
	}
	byPoll := map[time.Time]map[[2]string]map[string]any{start: {}, start.Add(time.Hour): {}}
	reports := map[[2]string]map[string]any{}
	var sample otlp.LogResource
	for _, frame := range logFrames {
		for _, r := range frame.Records {
			// Office inventory now shares the Exchange Online transport (issue 915).
			switch r.EventName {
			case "defender.allow_block_list", "defender.mdo_policy", "defender.mdo_rule", "defender.mdo_unreferenced_policy", "defender.quarantine":
				if r.Attrs["tenant_id"] != fixtureTenant || r.Attrs["ingest_transport"] != "exchange_online" || !r.Time.IsZero() {
					t.Fatal("invalid Office inventory route or clock")
				}
				continue
			}
			if r.EventName == "m365.message_trace" {
				if r.Attrs["ingest_transport"] != "exchange_online" || r.Time.IsZero() {
					t.Fatal("message trace requires the Exchange route and source time")
				}
				continue
			}
			required, ok := fields[r.EventName]
			if !ok {
				if r.EventName == "m365.audit" && r.Attrs["ingest_transport"] != "audit_query" {
					t.Error("audit event outside the configured Audit Query feed")
				}
				if r.Attrs["ingest_transport"] == "exchange_online" {
					t.Errorf("held event emitted: %s", r.EventName)
				}
				continue
			}
			route := "exchange_online"
			if r.EventName == "m365.mailbox_usage" {
				route = "graph"
			}
			if r.Attrs["tenant_id"] != fixtureTenant || r.Attrs["ingest_transport"] != route || !r.Time.IsZero() || byPoll[r.ObservedTime] == nil {
				t.Fatalf("%s: wrong tenant, route or clock", r.EventName)
			}
			rows := byPoll[r.ObservedTime]
			row := ""
			switch r.EventName {
			case "m365.exchange_transport_rule":
				row, _ = r.Attrs["id"].(string)
			case "m365.inbox_rule", "m365.mailbox_delegation", "m365.mailbox_usage":
				if !r.ObservedTime.Equal(start) {
					t.Fatalf("%s before next six-hour report", r.EventName)
				}
				rows = reports
				switch r.EventName {
				case "m365.inbox_rule":
					row, _ = r.Attrs["identity"].(string)
				case "m365.mailbox_delegation":
					owner, _ := r.Attrs["mailbox"].(string)
					kind, _ := r.Attrs["kind"].(string)
					row = owner + "/" + kind
				case "m365.mailbox_usage":
					row, _ = r.Attrs["user_principal_name"].(string)
				}
			case accepted, dkim:
				row, _ = r.Attrs["domain"].(string)
				if row != "tenant.example.com" {
					t.Fatal("expected inventory attached to the declared domain")
				}
			case connector:
				row, _ = r.Attrs["direction"].(string)
				if r.Attrs["identity"] != "Fictional "+row+" relay" {
					t.Fatal("unexpected connector identity")
				}
				switch row {
				case "inbound":
					required = append(append([]string(nil), required...), "tls_sender_certificate_name")
					assertExchangeAbsent(t, r, "last_validation_timestamp", "validation_recipients")
				case "outbound":
					required = append(append([]string(nil), required...), "last_validation_timestamp", "validation_recipients")
					assertExchangeAbsent(t, r, "tls_sender_certificate_name")
					if r.Attrs["is_validated"] != "false" || r.Attrs["validation_recipients"] != "relay-validation@tenant.example.com" {
						t.Fatal("validation details must be tenant-bound without claiming the connector is validated")
					}
				default:
					t.Fatal("unexpected Exchange connector direction")
				}
			case mailbox:
				row, _ = r.Attrs["external_directory_object_id"].(string)
				upn, _ := r.Attrs["user_principal_name"].(string)
				if row == "" || !strings.HasSuffix(upn, "@tenant.example.com") {
					t.Fatal("mailbox snapshot not attached to the tenant's directory identity")
				}
				if _, exists := r.Attrs["mailbox_plan"]; exists {
					required = append(append([]string(nil), required...), "mailbox_plan")
				}
			}
			for _, key := range required {
				if value, ok := r.Attrs[key].(string); !ok || value == "" {
					t.Errorf("%s: missing or non-string source property %s", r.EventName, key)
				}
			}
			key := [2]string{r.EventName, row}
			if rows[key] != nil {
				t.Fatalf("duplicate Exchange row: %s", r.EventName)
			}
			rows[key] = r.Attrs
			if r.EventName == accepted {
				sample = frame
				sample.Records = []otlp.LogRecord{r}
			}
		}
	}
	if len(sample.Records) != 1 || !reflect.DeepEqual(byPoll[start], byPoll[start.Add(time.Hour)]) {
		t.Fatal("missing registered Exchange products or configuration history changed with the sampling clock")
	}
	var plans, noPlans int
	for key, row := range byPoll[start] {
		if key[0] == mailbox {
			if _, ok := row["mailbox_plan"]; ok {
				plans++
			} else {
				noPlans++
			}
		}
	}
	if plans == 0 || noPlans == 0 {
		t.Error("expected both assigned and legitimately absent mailbox plans")
	}

	c := pinnedCatalogue(t)
	t.Run("exact_clock_pair", func(t *testing.T) {
		if _, err := observed(c, fixtureTenant, nil, []otlp.LogResource{sample}); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name, want string
			mutate     func(*otlp.LogRecord)
		}{
			{"wrong_route", "transport", func(r *otlp.LogRecord) { r.Attrs["ingest_transport"] = "graph" }},
			{"missing_route", "transport", func(r *otlp.LogRecord) { delete(r.Attrs, "ingest_transport") }},
			{"dated_wrong_route", "transport", func(r *otlp.LogRecord) { r.Attrs["ingest_transport"], r.Time = "graph", r.ObservedTime }},
			{"invented_native_time", "invented source timestamp", func(r *otlp.LogRecord) { r.Time = r.ObservedTime }},
			{"missing_collection_time", "missing collection timestamp", func(r *otlp.LogRecord) { r.ObservedTime = time.Time{} }},
			{"foreign_tenant_positive", "declared tenant", func(r *otlp.LogRecord) { r.Attrs["tenant_id"] = "bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb" }},
			{"usage_wrong_route", "requires graph transport", func(r *otlp.LogRecord) { r.EventName = "m365.mailbox_usage" }},
			{"adjacent_untimed_event", "missing source timestamp", func(r *otlp.LogRecord) {
				r.EventName = "m365.service_health_post"
				r.Attrs["ingest_transport"] = "graph"
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := sample.Records[0]
				r.Attrs = maps.Clone(r.Attrs)
				tc.mutate(&r)
				frame := sample
				frame.Records = []otlp.LogRecord{r}
				if _, err := observed(c, fixtureTenant, nil, []otlp.LogResource{frame}); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("expected %q, got %v", tc.want, err)
				}
			})
		}
	})

	in, err := observed(c, fixtureTenant, metricFrames, logFrames)
	if err != nil {
		t.Fatal(err)
	}
	var removable int
	for _, req := range pinnedRequirements(t) {
		if req.signal.family != "exchange-config" || req.expr != nil {
			continue
		}
		name := req.signal.name
		log := req.signal.kind == "log"
		removable++
		t.Run("remove/"+req.id, func(t *testing.T) {
			if yes, err := in.witness(req); !yes || err != nil {
				t.Fatalf("registered item not witnessed: %t, %v", yes, err)
			}
			var removed capture
			var err error
			if log {
				removed, err = observed(c, fixtureTenant, nil, withoutEvent(logFrames, name))
			} else {
				removed, err = observed(c, fixtureTenant, withoutMetric(metricFrames, name), nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			if yes, err := removed.witness(req); yes || err != nil {
				t.Fatalf("removed item retained its witness: %t, %v", yes, err)
			}
		})
	}
	if removable != 40 {
		t.Fatalf("expected a removal control for each of the 40 Exchange catalogue items, got %d", removable)
	}
}

func assertExchangeAbsent(t *testing.T, r otlp.LogRecord, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, exists := r.Attrs[key]; exists {
			t.Errorf("connector property %s leaked to the wrong direction", key)
		}
	}
}
