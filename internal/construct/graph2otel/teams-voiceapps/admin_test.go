// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"strings"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestVoiceAdminPollRepeatsStableConfigTwinsAndDedupesDiagnostics(t *testing.T) {
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	const account = "a0000003-0000-4000-8000-000000000000"
	const queueAccount = "a0000004-0000-4000-8000-000000000000"
	const agent = "a0000005-0000-4000-8000-000000000000"
	snapshot := adminSnapshot{
		attendants:  []attendantConfig{{id: testAA, name: "Front Desk", account: account, queueAccounts: []string{queueAccount}}},
		queues:      []queueConfig{{id: testCQ, name: "Support", account: queueAccount, routing: new(3), agents: []queueAgent{{id: agent, optedIn: true}}, timeout: 45 * time.Second, overflow: 9}},
		diagnostics: []queueDiagnostic{{"Warning", "Example diagnostic"}, {"Error", "Example diagnostic"}, {"Warning", "Example diagnostic"}},
	}
	var got []observation
	var metrics []otlp.Metric
	p := adminPoll{}
	step := func(now time.Time) {
		p.poll(now, snapshot, func(name string, r otlp.LogRecord) { got = append(got, observation{name, r}) }, func(m otlp.Metric) { metrics = append(metrics, m) }, func(common.CompletedPoll) {})
	}
	step(at)
	step(at.Add(59 * time.Minute))
	if len(got) != 4 || len(metrics) != 2 || !metrics[1].Numbers[0].Time.Equal(at.Add(59*time.Minute)) {
		t.Fatalf("logs are poll-driven and the gauge must stand between polls: %v, %v", got, metrics)
	}
	aa, cq := got[0], got[1]
	if aa.name != "teams.auto_attendant" || aa.record.Body != "auto attendant Front Desk" || cq.name != "teams.call_queue" || cq.record.Body != "call queue Support" || !aa.record.Time.IsZero() || !cq.record.Time.IsZero() {
		t.Fatalf("incorrect snapshot envelope: %+v", got)
	}
	a, q := aa.record.Attrs, cq.record.Attrs
	if a["auto_attendant_id"] != testAA || a["auto_attendant_application_instances"] != account || a["auto_attendant_menu_target_ids"] != queueAccount || a["auto_attendant_menu_option_target_types"] != "ApplicationEndpoint,none" {
		t.Fatalf("lost positional menu or account link: %v", a)
	}
	if q["call_queue_id"] != testCQ || q["call_queue_routing_method"] != "LongestIdle" || q["call_queue_routing_method_raw"] != int64(3) || q["call_queue_agent_opt_in_count"] != int64(1) || q["call_queue_timeout_threshold_seconds"] != int64(45) || q["call_queue_agent_ids"] != agent {
		t.Fatalf("incorrect queue config: %v", q)
	}
	m := metrics[0]
	if m.Name != "teams.call_queue.count" || m.Unit != "{call_queue}" || m.Kind != otlp.MetricGauge || len(m.Numbers) != 1 || m.Numbers[0].Attrs["routing_method"] != "LongestIdle" || m.Numbers[0].Value != 1 {
		t.Fatalf("incorrect queue count: %+v", m)
	}
	for i, sev := range []otlp.Severity{otlp.SeverityWarn, otlp.SeverityError} {
		d := got[i+2]
		if d.name != "teams.call_queue_diagnostic" || d.record.Severity != sev || d.record.Body != "Example diagnostic" || d.record.Attrs["call_queue_diagnostic_count"] != int64(2-i) || !d.record.Time.IsZero() {
			t.Fatalf("incorrect diagnostic: %+v", d)
		}
	}
	step(at.Add(time.Hour))
	step(at.Add(3 * time.Hour))
	if len(got) != 12 || len(metrics) != 4 || !metrics[3].Numbers[0].Time.Equal(at.Add(3*time.Hour)) {
		t.Fatalf("missing/burst-replayed polls: %v", metrics)
	}
	for i, event := range []observation{aa, cq} {
		hash, ok := event.record.Attrs["config_sha256"].(string)
		if !ok || len(hash) != 64 || strings.Trim(hash, "0123456789abcdef") != "" || event.record.Attrs["config_hash_version"] != int64(1) || got[4+i].record.Attrs["config_sha256"] != hash || got[8+i].record.Attrs["config_sha256"] != hash {
			t.Fatalf("unchanged twin has an unstable hash: %v", event)
		}
	}
	snapshot.queues[0].timeout += time.Second
	step(at.Add(4 * time.Hour))
	if got[13].record.Attrs["config_sha256"] == q["config_sha256"] {
		t.Fatal("changing an exported queue setting did not change its hash")
	}
	snapshot.queues = nil
	step(at.Add(4*time.Hour + time.Minute))
	if len(metrics) != 6 || metrics[5].Numbers[0].Value != 1 {
		t.Fatal("unpolled inventory replaced the admitted queue census")
	}
	step(at.Add(5 * time.Hour))
	step(at.Add(5*time.Hour + time.Minute))
	if len(metrics) != 6 {
		t.Fatal("admitted empty queue census must clear old points without inventing zeros")
	}
}
