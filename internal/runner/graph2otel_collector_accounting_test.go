// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/construct/graph2otel"
	m365audit "github.com/rknightion/synthkit/internal/construct/graph2otel/m365-audit"
	selfobsexporter "github.com/rknightion/synthkit/internal/construct/graph2otel/selfobs-exporter"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Obtain the roster from a real runner. The two M365 audit feeds are mutually
// exclusive, so add the alternate registration to the stock declaration.
func accountingRoster(t *testing.T) map[string]common.Collector {
	t.Helper()
	raw, err := os.ReadFile("../../blueprints/graph2otel-small-tenant.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := Catalog()
	bp, err := blueprint.Load(raw, reg)
	if err != nil {
		t.Fatal(err)
	}
	roster := map[string]common.Collector{}
	for _, frame := range captureGraph2otelSet(t, reg, bp) {
		for _, m := range frame.Metrics {
			for _, p := range m.Numbers {
				name, _ := p.Attrs[entraCollectorKey].(string)
				c := roster[name]
				switch m.Name {
				case "graph2otel.collector.availability":
					c.Name = name
					c.Transport = common.Transport(p.Attrs["collector.transport"].(string))
				case "graph2otel.collector.expected_interval":
					c.Interval = time.Duration(p.Value) * time.Second
				default:
					continue
				}
				roster[name] = c
			}
		}
	}
	activity, err := m365audit.NewProjection(common.TransportO365Activity)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range activity.Collectors {
		roster[c.Name] = c
	}
	if len(roster) != 178 {
		t.Fatalf("got %d collectors, want 177 stock plus activity", len(roster))
	}
	return roster
}

// Independent inventory of WindowCollector registrations at graph2otel
// a9f64b76 (internal/collectors). Blob offset readers are snapshots here.
func startsWithBackfill(name string) bool {
	switch name {
	case "entra.directory_audits", "entra.network_access_traffic", "entra.provisioning", "entra.signins.interactive",
		"entra.agent_risk_detections", "entra.risk_detections", "entra.service_principal_risk_detections",
		"entra.security_alerts", "entra.security_incidents", "intune.audit_events", "intune.autopilot_events",
		"intune.enrollment_events", "m365.activity", "m365.unified_audit", "m365.message_trace",
		"mdca.discovery_parse", "teams.call_records", "teams.pstn_calls", "teams.direct_routing_calls", "teams.voice_apps":
		return true
	}
	return false
}

// Count the single-page client operations rather than inferring requests
// from log volume. Blob and VAAC have no modelled HTTP duration instrument.
func requestsPerRead(c common.Collector) int {
	switch c.Transport {
	case common.TransportBlob, common.TransportVAAC:
		return 0
	case common.TransportAuditQuery, common.TransportReportExport:
		return 2
	}
	switch c.Name {
	case "entra.agreements", "entra.conditional_access", "entra.related_tenants", "entra.directory_recovery", "entra.secure_score", "entra.pim_role_policies", "entra.credential_expiry", "entra.consent", "entra.licensing", "entra.risk", "intune.devices", "intune.gpo_analytics", "intune.remediation_run_states", "intune.windows_updates", "purview.retention_labels", "mdca.cloud_discovery":
		return 2
	case "entra.app_ownership", "entra.cross_tenant_access", "entra.pim_alerts", "entra.signin_activity", "intune.config_profiles", "intune.mobile_apps", "intune.apple_tokens", "intune.certificates", "intune.cloud_pki", "intune.rbac", "m365.collaboration_activity", "m365.teams_usage":
		return 3
	case "entra.agent_governance", "intune.autopilot", "intune.connectors", "intune.scripts", "m365.storage":
		return 4
	case "entra.directory_counts", "entra.deleted_items", "intune.compliance":
		return 5
	case "entra.gsa", "entra.tenant_policy", "intune.app_protection", "intune.settings_catalog":
		return 6
	case "entra.roles", "intune.updates":
		return 7
	case "entra.groups", "intune.endpoint_analytics":
		return 11
	case "entra.users":
		return 12
	case "entra.devices":
		return 15
	case "entra.service_activity":
		return 19
	case "defender.mdo_rules":
		return 17 // The ten rule cmdlets and an independent policy walk.
	case "defender.allow_block_list":
		return 5 // Sender, URL, file hash, IP and spoof.
	case "defender.mdo_policies":
		return 7
	case "teams.network_topology":
		return 3
	case "m365.exchange_connectors", "m365.mailbox_delegation",
		"teams.sip_device_policy", "defender.exposure_graph", "defender.secure_config":
		return 2
	}
	return 1
}

type collectorVolume struct {
	source, logs, metrics int
}

type accountingStep struct {
	name                       string
	mode                       common.AreaMode
	poll                       common.PollResult
	rows, dropped, logs, fresh int
}

// The five public runtime areas cannot select every collector independently.
// Replay known source observations for every registration through the same
// area selection, stamping, cache, accounting and OTLP flush as a real family.
func TestGraph2otelCollectorAccounting(t *testing.T) {
	roster := accountingRoster(t)
	for _, name := range slices.Sorted(maps.Keys(roster)) {
		c := roster[name]
		t.Run(name, func(t *testing.T) {
			first := accountingStep{"first read", common.AreaNormal, common.PollSuccess, 3, 0, 2, 2}
			muted := accountingStep{"muted read", common.AreaMuted, common.PollSuccess, 3, 0, 2, 2}
			partial := accountingStep{"resume on poll", common.AreaResumed, common.PollPartial, 1, 1, 2, 1}
			steps := []accountingStep{
				{"mute later", common.AreaMuted, common.PollEmpty, 0, 0, 0, 0},
				{"resume between polls", common.AreaResumed, "", 0, 0, 1, 1},
				{"cached", common.AreaNormal, "", 0, 0, 0, 0},
				{"empty poll", common.AreaNormal, common.PollEmpty, 0, 0, 0, 0},
				muted, partial,
			}
			checkCollectorSteps(t, c, append([]accountingStep{first}, steps...))
			checkCollectorSteps(t, c, append([]accountingStep{muted, partial}, steps...))
		})
	}
}

func checkCollectorSteps(t *testing.T, c common.Collector, steps []accountingStep) {
	t.Helper()
	const area common.Area = "accounting"
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var step accountingStep
	// One row can fan out to several offers. A partial update refreshes
	// only the first of two retained series. Neither is fresh on empty reads.
	producer := common.Family{Area: area, RuntimeObservable: true, Collectors: []common.Collector{c},
		Signals: []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit: func(_ context.Context, tick *common.Tick) error {
			if tick.AreaMode != step.mode {
				t.Fatalf("%s: wrong area mode", step.name)
			}
			if step.poll != "" {
				tick.RecordCompletedPoll(common.CompletedPoll{Collector: c.Name, Finished: tick.Now, Result: step.poll})
			}
			if step.rows+step.logs+step.fresh > 0 {
				tick.Source(c.Name)
				tick.Rows(step.rows)
				if h := tick.Polls.Offered(); h != nil {
					h.Dropped = step.dropped
				}
			}
			for range step.logs {
				tick.Emitter.Log(c.Transport, otlp.LogRecord{EventName: "m365.message_trace", Time: tick.Now})
			}
			m := otlp.Metric{Name: "m365.message_trace.messages", Kind: otlp.MetricSum, Monotonic: true, Temporality: otlp.TemporalityCumulative}
			for _, status := range []string{"Delivered", "Failed"} {
				m.Numbers = append(m.Numbers, otlp.NumberPoint{Start: start, Time: tick.Now, Value: 1, Attrs: map[string]any{"status": status}})
			}
			tick.EmitCumulative(m, []bool{step.fresh >= 1, step.fresh == 2})
			return nil
		},
	}
	observer, err := (selfobsexporter.Config{Enabled: true}).Build()
	if err != nil {
		t.Fatal(err)
	}
	tenant := &common.World{TenantID: "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"}
	x, err := graph2otel.BuildWithWorld(tenant, []common.Family{producer, observer}, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]collectorVolume{}
	var fetched, emitted, dropped, requests int
	for i, current := range steps {
		step = current
		selection := common.AreaSelection{}
		if step.mode == common.AreaMuted {
			selection.Muted = []common.Area{area}
		}
		if step.mode == common.AreaResumed {
			selection.Resumed = []common.Area{area}
		}
		var wireLogs, wireMetrics int
		var batch []otlp.Metric
		w := &core.World{
			OTLPLogs: graphAreaLogSink(func(_ context.Context, rs []otlp.LogResource) error {
				for _, r := range rs {
					wireLogs += len(r.Records)
				}
				return nil
			}),
			OTLPMetrics: otlpMetricWriterFunc(func(_ context.Context, rs []otlp.MetricResource) error {
				for _, r := range rs {
					batch = append(batch, r.Metrics...)
				}
				return nil
			}),
		}
		if err := x.(graph2otelAreaExporter).TickWithAreas(t.Context(), start.Add(time.Duration(i)*time.Minute), w, selection); err != nil {
			t.Fatal(err)
		}
		got := map[string]collectorVolume{}
		var gotRequests int
		outcomes := map[string]int{}
		for _, m := range batch {
			if m.Name == "m365.message_trace.messages" {
				wireMetrics += len(m.Numbers)
			}
			if strings.HasSuffix(m.Name, ".http.client.request.duration") {
				for _, h := range m.Histograms {
					gotRequests += int(h.Count)
				}
			}
			for _, p := range m.Numbers {
				switch m.Name {
				case "graph2otel.record.outcomes":
					outcomes[p.Attrs["outcome"].(string)] += int(p.Value)
				case "graph2otel.ingest.source_records", "graph2otel.ingest.emitted_points":
					if p.Attrs[entraCollectorKey] != c.Name || p.Attrs["ingest_transport"] != string(c.Transport) {
						t.Fatalf("%s: wrong attribution %v", step.name, p.Attrs)
					}
					phase := p.Attrs["traffic_class"].(string)
					v := got[phase]
					switch p.Attrs["signal"] {
					case "log":
						v.logs += int(p.Value)
					case "metric":
						v.metrics += int(p.Value)
					default:
						v.source += int(p.Value)
					}
					got[phase] = v
				}
			}
		}
		if step.mode == common.AreaMuted {
			if len(got)+len(outcomes)+wireLogs+wireMetrics+gotRequests != 0 {
				t.Errorf("%s: muted output %v %v, %d logs, %d metrics, %d requests", step.name, got, outcomes, wireLogs, wireMetrics, gotRequests)
			}
			continue
		}
		phase := "steady_state"
		if i == 0 && startsWithBackfill(c.Name) {
			phase = "cold_start_backfill"
		}
		if step.poll != "" || step.logs+step.fresh > 0 {
			v := want[phase]
			v.source += step.rows + step.dropped
			v.logs += step.logs
			v.metrics += step.fresh
			want[phase] = v
		}
		if step.poll != "" {
			requests += requestsPerRead(c)
			fetched += step.rows + step.dropped
			emitted += step.rows
			dropped += step.dropped
		}
		if wireLogs != step.logs || wireMetrics != 2 || !maps.Equal(got, want) || requests != gotRequests ||
			outcomes["fetched"] != fetched || outcomes["mapped"] != emitted || outcomes["emitted"] != emitted || outcomes["dropped"] != dropped {
			t.Fatalf("%s: wire %d logs/%d points, volume %+v requests %d outcomes %v, want %d logs/2 points, volume %+v requests %d fetched %d emitted %d dropped %d", step.name, wireLogs, wireMetrics, got, gotRequests, outcomes, step.logs, want, requests, fetched, emitted, dropped)
		}
	}
}
