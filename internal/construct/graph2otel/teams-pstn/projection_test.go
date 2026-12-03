// SPDX-License-Identifier: AGPL-3.0-only

package teamspstn

import (
	"maps"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestAssignedReportRecords(t *testing.T) {
	count := 4
	world, err := common.NewWorld("report-fixture", common.TenantConfig{
		Domain:    "example.org",
		UserCount: &count,
		Sites:     []common.SiteConfig{{Name: "office", Country: "GB", TimeZone: "UTC", PhoneCount: 5}},
		Trunks:    []common.TrunkConfig{{Name: "edge", Site: "office", FQDN: "edge.example.org"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	pool := world.PhoneRanges[0]
	inv, err := voicefacts.New(world, voicefacts.Spec{
		Numbers: []voicefacts.NumberSpec{
			{E164: pool.Numbers[0], Route: callfacts.OperatorConnect, SubscriberID: world.Users[0].ID},
			{E164: pool.Numbers[1], Route: callfacts.CallingPlan, AppKey: "desk"},
			{E164: pool.Numbers[2], Route: callfacts.DirectRouting, AppKey: "queue"},
			{E164: pool.Numbers[3], Route: callfacts.CallingPlan, SubscriberID: world.Users[1].ID},
		},
		Attendants: []voicefacts.AttendantSpec{{Key: "desk", Name: "Example Desk", SiteID: pool.SiteID}},
		Queues:     []voicefacts.QueueSpec{{Key: "queue", Name: "Example Queue", SiteID: pool.SiteID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	subs, services := inv.Subscribers(), inv.ServiceNumbers()
	sub, planSub := subs[0], subs[1]
	start := time.Date(2026, 1, 12, 14, 0, 0, 0, time.UTC)
	end, finished := start.Add(90*time.Second), start.Add(20*time.Minute)
	caller := "+12025550100"
	userIdentity := callfacts.Identity{ID: sub.User.ID, DisplayName: sub.User.DisplayName, UPN: sub.User.UPN}
	planIdentity := callfacts.Identity{ID: planSub.User.ID, DisplayName: planSub.User.DisplayName, UPN: planSub.User.UPN}
	serviceFact := func(service voicefacts.ServiceNumber, reportID string) *callfacts.PhoneCall {
		return &callfacts.PhoneCall{
			Route: service.Number.Route, Inbound: true, From: caller, To: service.Number.E164, ReportID: reportID,
			IsServiceNumber: true, Subscriber: userIdentity,
			ResourceAccount: callfacts.Identity{ID: service.Account.ID, DisplayName: service.Account.DisplayName, UPN: service.Account.UPN},
		}
	}
	failed := serviceFact(services[1], "failed-row")
	failed.TrunkFQDN, failed.RoutingCorrelationID = world.Trunks[0].FQDN, "dr-correlation"
	failed.RoutingResult = &callfacts.RoutingResult{SIPCode: 503, Phrase: "Service Unavailable"}
	batch := &callfacts.Batch{Calls: []*callfacts.Call{
		{ID: "subscriber-call", Start: start, End: end, Phone: &callfacts.PhoneCall{
			Route: sub.Number.Route, Inbound: true, From: caller, To: sub.Number.E164, ReportID: "subscriber-row", Subscriber: userIdentity,
		}},
		{ID: "service-call", Start: start, End: end, Phone: serviceFact(services[0], "service-row")},
		{ID: "plan-call", Start: start, End: end, Phone: &callfacts.PhoneCall{
			Route: planSub.Number.Route, Inbound: true, From: caller, To: planSub.Number.E164, ReportID: "plan-row", Subscriber: planIdentity,
		}},
		{ID: "not-a-record-join", Start: start, End: end, Phone: failed},
		{ID: "non-phone", Start: start, End: end},
		{ID: "unclassified", Start: start, End: end, Phone: &callfacts.PhoneCall{ReportID: "unknown"}},
		{ID: "no-routing-result", Start: start, End: end, Phone: serviceFact(services[1], "no-result")},
	}}
	rows := SelectReports(batch)
	if len(rows.PSTN) != 3 || len(rows.DirectRouting) != 1 {
		t.Fatalf("expected three PSTN records and one independent routing attempt, got %+v", rows)
	}
	usage := []struct{ row, inventory, route string }{
		{"subscriber-row", "Subscriber", "operator_connect"},
		{"service-row", "Service", "calling_plan"},
		{"plan-row", "Subscriber", "calling_plan"},
	}
	for i, r := range rows.PSTN {
		if !r.SourceTime().Equal(start) || !r.ReadyAt().Equal(end) {
			t.Fatal("PSTN record lost source or completion time")
		}
		want := usage[i]
		if attrs := r.log.Attrs; attrs["id"] != want.row || attrs["inventory_type"] != want.inventory || r.dims.connectivity != want.route {
			t.Errorf("typed PSTN row does not match %v: %+v", want, r)
		}
		if _, present := r.log.Attrs["license_capability"]; present {
			t.Errorf("typed %s: unsupported license_capability appeared", want.row)
		}
	}
	if r := rows.DirectRouting[0]; !r.SourceTime().Equal(start) || !r.ReadyAt().Equal(end) {
		t.Fatal("routing attempt lost invite or failure time")
	}
	capture := newReportCapture(t)
	p := NewProjection(start)
	p.AcceptPSTN(rows.PSTN, capture)
	p.AcceptDirectRouting(finished, rows.DirectRouting, capture)
	p.Export(finished, capture)
	if len(capture.logs) != 5 {
		t.Fatalf("want four source rows and one poll summary, got %+v", capture.logs)
	}
	for i, want := range []struct {
		event, row, call, number, kind string
		identity                       callfacts.Identity
	}{
		{"teams.pstn_call", "subscriber-row", "subscriber-call", sub.Number.E164, "user_in", userIdentity},
		{"teams.pstn_call", "service-row", "service-call", services[0].Number.E164, "ucap_in", callfacts.Identity{ID: services[0].Account.ID, DisplayName: services[0].Account.DisplayName, UPN: services[0].Account.UPN}},
		{"teams.pstn_call", "plan-row", "plan-call", planSub.Number.E164, "user_in", planIdentity},
		{"teams.direct_routing_call", "failed-row", "", services[1].Number.E164, "ByotInUcap", callfacts.Identity{ID: services[1].Account.ID, DisplayName: services[1].Account.DisplayName, UPN: services[1].Account.UPN}},
	} {
		log := capture.logs[i]
		if log.EventName != want.event || !log.Time.Equal(start) {
			t.Fatalf("wrong source event: %+v", log)
		}
		for key, value := range map[string]any{"id": want.row, "caller_number": caller, "callee_number": want.number, "call_type": want.kind,
			"user_id": want.identity.ID, "user_display_name": want.identity.DisplayName, "user_principal_name": want.identity.UPN} {
			if got := log.Attrs[key]; got != value {
				t.Errorf("%s: %s = %v, want %v", want.row, key, got, value)
			}
		}
		if want.call != "" && log.Attrs["call_id"] != want.call {
			t.Errorf("%s lost its PSTN call-record ID", want.row)
		}
	}
	for i, want := range usage {
		attrs := capture.logs[i].Attrs
		if attrs["inventory_type"] != want.inventory || attrs["connectivity_type"] != want.route {
			t.Errorf("native %s: wrong inventory or route: %v", want.row, attrs)
		}
		if _, present := attrs["license_capability"]; present {
			t.Errorf("native %s: unsupported license_capability appeared", want.row)
		}
		if attrs["duration_seconds"] != float64(90) || attrs["start_time"] != start.Format(time.RFC3339) || attrs["end_time"] != end.Format(time.RFC3339) {
			t.Errorf("PSTN connected time disagrees with its source: %v", attrs)
		}
		assertAbsent(t, attrs, "call_duration_source")
	}
	dr := capture.logs[3].Attrs
	for key, want := range map[string]any{"successful_call": false, "final_sip_code": float64(503), "final_sip_code_phrase": "Service Unavailable",
		"duration_seconds": float64(0), "correlation_id": "dr-correlation", "trunk_fqdn": world.Trunks[0].FQDN,
		"invite_time": start.Format(time.RFC3339), "failure_time": end.Format(time.RFC3339)} {
		if got := dr[key]; got != want {
			t.Errorf("failed routing row: %s = %v, want %v", key, got, want)
		}
	}
	assertAbsent(t, dr, "start_time", "end_time", "call_id", "call_end_sub_reason")
	capture.point(t, "teams.pstn.minutes", "min", 4.5, start, finished, nil)
	calls := capture.metrics["teams.pstn.calls"]
	if calls.Kind != otlp.MetricSum || !calls.Monotonic || calls.Unit != "{call}" || len(calls.Numbers) != 3 {
		t.Fatalf("want exactly three cumulative usage counter series, got %+v", calls)
	}
	for i, want := range []map[string]any{
		{"call_type": "ucap_in", "connectivity_type": "calling_plan"},
		{"call_type": "user_in", "connectivity_type": "calling_plan"},
		{"call_type": "user_in", "connectivity_type": "operator_connect"},
	} {
		if pt := calls.Numbers[i]; pt.Value != 1 || !pt.Start.Equal(start) || !pt.Time.Equal(finished) || !maps.Equal(pt.Attrs, want) {
			t.Errorf("wrong PSTN usage point: %+v, want labels %+v", pt, want)
		}
	}
}

func TestReportIdentityFieldsStayOptional(t *testing.T) {
	start := time.Date(2026, 1, 12, 14, 0, 0, 0, time.UTC)
	end := start.Add(time.Minute)
	rows := SelectReports(&callfacts.Batch{Calls: []*callfacts.Call{
		{Start: start, End: end, Phone: &callfacts.PhoneCall{
			Route: callfacts.CallingPlan, ReportID: "sparse-service", IsServiceNumber: true,
			ResourceAccount: callfacts.Identity{ID: "account-1"},
			Subscriber:      callfacts.Identity{ID: "other-1", UPN: "other@example.org", DisplayName: "Example Other"},
		}},
		{Start: start, End: end, Phone: &callfacts.PhoneCall{
			Route: callfacts.OperatorConnect, ReportID: "sparse-user",
			Subscriber:      callfacts.Identity{UPN: "subscriber@example.org"},
			ResourceAccount: callfacts.Identity{ID: "other-2", DisplayName: "Example Other"},
		}},
	}})
	p := NewProjection(start)
	capture := newReportCapture(t)
	p.AcceptPSTN(rows.PSTN, capture)
	if len(capture.logs) != 2 {
		t.Fatalf("want two sparse source rows, got %+v", capture.logs)
	}
	if attrs := capture.logs[0].Attrs; attrs["id"] != "sparse-service" || attrs["user_id"] != "account-1" {
		t.Errorf("lost sparse account identity: %+v", attrs)
	} else {
		assertAbsent(t, attrs, "user_principal_name", "user_display_name")
	}
	if attrs := capture.logs[1].Attrs; attrs["id"] != "sparse-user" || attrs["user_principal_name"] != "subscriber@example.org" {
		t.Errorf("lost sparse subscriber identity: %+v", attrs)
	} else {
		assertAbsent(t, attrs, "user_id", "user_display_name")
	}
}

func TestDirectRoutingSnapshotFromAcceptedAttempts(t *testing.T) {
	start := time.Date(2026, 1, 12, 14, 0, 0, 0, time.UTC)
	end, finished := start.Add(3*time.Second), start.Add(20*time.Minute)
	makeCall := func(id, trunk string, success bool, code int) *callfacts.Call {
		return &callfacts.Call{Start: start, End: end, Phone: &callfacts.PhoneCall{
			Route: callfacts.DirectRouting, ReportID: id, TrunkFQDN: trunk,
			RoutingResult: &callfacts.RoutingResult{SIPCode: code, Successful: success},
		}}
	}
	rows := SelectReports(&callfacts.Batch{Calls: []*callfacts.Call{
		makeCall("failure", " Edge.Example.Test. ", false, 503),
		makeCall("busy", "edge.example.test", false, 486),
		makeCall("source-success", "sibling.example.test", true, 403),
	}})
	p := NewProjection(start)
	capture := newReportCapture(t)
	p.Export(finished, capture)
	if len(capture.logs)+len(capture.metrics) != 0 {
		t.Fatal("selection alone published reports")
	}
	p.AcceptDirectRouting(finished, rows.DirectRouting, capture)
	p.Export(finished, capture)
	if len(capture.logs) != 5 {
		t.Fatalf("want three attempts and two trunk summaries: %+v", capture.logs)
	}
	success := capture.logs[2]
	if success.EventName != "teams.direct_routing_call" || !success.Time.Equal(start) || success.Attrs["successful_call"] != true ||
		success.Attrs["final_sip_code"] != float64(403) || success.Attrs["duration_seconds"] != float64(3) ||
		success.Attrs["start_time"] != start.Format(time.RFC3339) || success.Attrs["end_time"] != end.Format(time.RFC3339) {
		t.Fatalf("connected row disagrees with source success: %+v", success)
	}
	assertAbsent(t, success.Attrs, "call_id", "invite_time", "failure_time", "user_id", "call_end_sub_reason")
	polls := capture.logs[3:]
	if polls[0].Body == polls[1].Body {
		t.Fatal("trunk summaries have indistinguishable bodies")
	}
	gauge := capture.metrics["teams.direct_routing.network_effectiveness_ratio"]
	if gauge.Kind != otlp.MetricGauge || gauge.Unit != "1" || len(gauge.Numbers) != 2 {
		t.Fatalf("want two trunk ratio points, got %+v", gauge)
	}
	for i, want := range []struct {
		trunk                           string
		attempts, effective, success4xx int64
	}{{"edge.example.test", 2, 1, 0}, {"sibling.example.test", 1, 1, 1}} {
		attrs := map[string]any{"trunk_fqdn": want.trunk, "poll_attempts": want.attempts, "effective_attempts": want.effective, "source_success_sip_4xx": want.success4xx}
		if poll := polls[i]; poll.EventName != "teams.direct_routing_poll" || !poll.Time.Equal(finished) || !maps.Equal(poll.Attrs, attrs) {
			t.Errorf("wrong accepted-window summary: %+v, want %+v", poll, attrs)
		}
		if pt := gauge.Numbers[i]; pt.Value != float64(want.effective)/float64(want.attempts) || !pt.Time.Equal(finished) || !pt.Start.IsZero() ||
			!maps.Equal(pt.Attrs, map[string]any{"trunk_fqdn": want.trunk}) {
			t.Errorf("gauge disagrees with accepted-window summary: %+v", pt)
		}
	}
	later := newReportCapture(t)
	p.Export(finished.Add(time.Minute), later)
	if len(later.logs) != 0 || len(later.metrics["teams.direct_routing.network_effectiveness_ratio"].Numbers) != 2 {
		t.Fatalf("export between accepted windows lost the snapshot or repeated logs: %+v", later)
	}
	empty := newReportCapture(t)
	p.AcceptDirectRouting(finished.Add(5*time.Minute), nil, empty)
	p.Export(finished.Add(5*time.Minute), empty)
	if _, present := empty.metrics["teams.direct_routing.network_effectiveness_ratio"]; present || len(empty.logs) != 0 || len(empty.metrics) != 1 {
		t.Fatalf("empty window retained a snapshot or published unrelated data: %+v", empty)
	}
	calls := empty.metrics["teams.direct_routing.calls"]
	if calls.Kind != otlp.MetricSum || !calls.Monotonic || calls.Unit != "{call}" || len(calls.Numbers) != 3 {
		t.Fatalf("want three cumulative attempt series after empty window, got %+v", calls)
	}
	for i, attrs := range []map[string]any{
		{"trunk_fqdn": "edge.example.test", "outcome": "busy", "sip_class": "4xx"},
		{"trunk_fqdn": "edge.example.test", "outcome": "failed", "sip_class": "5xx"},
		{"trunk_fqdn": "sibling.example.test", "outcome": "answered", "sip_class": "4xx"},
	} {
		if pt := calls.Numbers[i]; pt.Value != 1 || !pt.Start.Equal(start) || !pt.Time.Equal(finished.Add(5*time.Minute)) || !maps.Equal(pt.Attrs, attrs) {
			t.Errorf("wrong cumulative attempt point: %+v, want %+v", pt, attrs)
		}
	}
}

func assertAbsent(t *testing.T, attrs map[string]any, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if _, present := attrs[key]; present {
			t.Errorf("unsupported %s appeared: %+v", key, attrs)
		}
	}
}

type reportCapture struct {
	common.Emitter
	t       *testing.T
	logs    []otlp.LogRecord
	metrics map[string]otlp.Metric
}

func newReportCapture(t *testing.T) *reportCapture {
	return &reportCapture{t: t, metrics: make(map[string]otlp.Metric)}
}

func (r *reportCapture) Log(transport common.Transport, record otlp.LogRecord) {
	r.t.Helper()
	if transport != common.TransportGraph || record.Severity != otlp.SeverityInfo {
		r.t.Fatalf("wrong phone report envelope: %s %+v", transport, record)
	}
	r.logs = append(r.logs, record)
}

func (r *reportCapture) Metric(m otlp.Metric) { r.metrics[m.Name] = m }

func (r *reportCapture) point(t *testing.T, name, unit string, value float64, start, end time.Time, attrs map[string]any) {
	t.Helper()
	m := r.metrics[name]
	kind := otlp.MetricSum
	if start.IsZero() {
		kind = otlp.MetricGauge
	}
	if m.Unit != unit || m.Kind != kind || m.Monotonic != (kind == otlp.MetricSum) || m.Temporality != otlp.TemporalityCumulative || len(m.Numbers) != 1 {
		t.Fatalf("%s: bad metric shape: %+v", name, m)
	}
	p := m.Numbers[0]
	if p.Value != value || !p.Start.Equal(start) || !p.Time.Equal(end) || !maps.Equal(p.Attrs, attrs) {
		t.Fatalf("%s: bad point: %+v", name, p)
	}
}
