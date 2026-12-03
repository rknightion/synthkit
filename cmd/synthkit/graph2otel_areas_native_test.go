// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

const (
	areaWriter = "00000000-0000-4000-8000-000000000001"
	areaPeer   = "00000000-0000-4000-8000-000000000002"
	areaUsers  = 24
	areaSum    = "entra.signin.count"
	areaHist   = "entra.graph_activity.request.duration"
	areaBoxes  = "m365.exchange.mailboxes"
)

func TestGraph2otelAreaNativeDelivery(t *testing.T) {
	var mu sync.Mutex
	var received []*b1Wire
	held, release := make(chan struct{}), make(chan struct{})
	var heldFirst atomic.Bool
	var releaseOnce sync.Once
	allowReply := func() { releaseOnce.Do(func() { close(release) }) }
	defer allowReply()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		batch, err := readAreaBatch(r)
		if err != nil {
			t.Error(err)
			http.Error(w, "invalid OTLP export", http.StatusBadRequest)
			return
		}
		mu.Lock()
		received = append(received, batch)
		mu.Unlock()
		// A decoded Entra record from the selected tenant proves that its tick
		// was admitted. Keep only the first such request in flight.
		if !heldFirst.Load() && batchHasSelectedEntra(batch) && heldFirst.CompareAndSwap(false, true) {
			close(held)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK) // empty success response protobuf
	}))
	t.Cleanup(server.Close)

	reg := runner.Catalog()
	var loaded []*blueprint.Resolved
	for i, tenant := range []string{areaWriter, areaPeer} {
		raw := fmt.Sprintf(`name: area-example-%d
environments: [{name: test}]
integrations:
  graph2otel:
    tenant:
      id: %s
      display_name: Example Tenant %d
      domain: area-%d.example.com
      user_count: %d
    entra_signin: {enabled: true}
    exchange_config: {enabled: true}
    selfobs_collectors: {enabled: true}
    selfobs_exporter: {enabled: %t}
`, i, tenant, i, i, areaUsers, i == 0)
		bp, err := blueprint.Load([]byte(raw), reg)
		if err != nil {
			t.Fatal(err)
		}
		loaded = append(loaded, bp)
	}
	if err := blueprint.ValidateSet(loaded); err != nil {
		t.Fatal(err)
	}
	r := runner.New(runner.Sinks{
		OTLPMetrics: otlp.NewMetrics(server.URL, "", "", false),
		OTLPLogs:    otlp.NewLogs(server.URL, "", "", false),
	}, reg, runner.Options{SendDeadline: 3 * time.Second, SendDrainDeadline: 5 * time.Second, SendShards: 2})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.JoinQueues(ctx); err != nil {
			t.Error(err)
		}
	})
	for _, bp := range loaded {
		if err := r.AddBlueprint(bp); err != nil {
			t.Fatal(err)
		}
	}

	const sentinel = "example-area-test"
	handler := control.NewHandler(control.NewStore(""), nil, sentinel, r)
	request := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, "/control/graph2otel/areas", strings.NewReader(body))
		req.SetBasicAuth("control", sentinel)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	decode := func(rec *httptest.ResponseRecorder, dst any) {
		t.Helper()
		if rec.Code != http.StatusOK {
			t.Fatalf("real area request: HTTP %d: %s", rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
			t.Fatal(err)
		}
	}
	bodyFor := func(area string, enabled bool) string {
		return fmt.Sprintf(`{"blueprint":%q,"area":%q,"enabled":%t}`, loaded[0].Name, area, enabled)
	}
	// Use the wire contract so this test also builds before either area candidate.
	type row struct {
		Blueprint, Area  string
		RequestedEnabled *bool `json:"requested_enabled"`
		EffectiveEnabled *bool `json:"effective_enabled"`
		Pending          *bool `json:"pending"`
	}
	wantRow := func(got row, area string, requested, effective bool) {
		t.Helper()
		if got.Blueprint != loaded[0].Name || got.Area != area || got.RequestedEnabled == nil || *got.RequestedEnabled != requested ||
			got.EffectiveEnabled == nil || *got.EffectiveEnabled != effective || got.Pending == nil || *got.Pending != (requested != effective) {
			t.Fatalf("area %s: response does not report requested=%t effective=%t and corresponding pending: %+v", area, requested, effective, got)
		}
	}
	set := func(area string, enabled bool) {
		t.Helper()
		var got row
		decode(request(http.MethodPost, bodyFor(area, enabled)), &got)
		wantRow(got, area, enabled, !enabled)
	}
	read := func(area string, enabled bool) {
		t.Helper()
		var rows []row
		decode(request(http.MethodGet, ""), &rows)
		for _, got := range rows {
			if got.Blueprint == loaded[0].Name && got.Area == area {
				wantRow(got, area, enabled, enabled)
				return
			}
		}
		t.Fatalf("GET missing %s/%s", loaded[0].Name, area)
	}

	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var processPoints map[string]*metricspb.NumberDataPoint
	collect := func(minutes int) areaFrame {
		t.Helper()
		now := start.Add(time.Duration(minutes) * time.Minute)
		// RunOnce's real queue flush is the receipt barrier. No sleeps or sink spies.
		mu.Lock()
		batches := received
		received = nil
		mu.Unlock()
		frame, points := collectAreaFrame(t, batches, now, false)
		if processPoints == nil {
			processPoints = points
		} else {
			for _, tenant := range frame {
				if len(tenant.logs["graph2otel.startup"]) != 0 {
					t.Fatalf("minute %d replayed a startup record", minutes)
				}
			}
			for name, before := range processPoints {
				if !sameAreaAttrs(before.GetAttributes(), points[name].GetAttributes()) {
					t.Fatalf("minute %d: process point identity changed for %s", minutes, name)
				}
			}
		}
		return frame
	}

	tick := func(minutes int) areaFrame {
		t.Helper()
		if err := r.RunOnce(t.Context(), start.Add(time.Duration(minutes)*time.Minute)); err != nil {
			t.Fatal(err)
		}
		return collect(minutes)
	}

	baselineDone := make(chan error, 1)
	go func() { baselineDone <- r.RunOnce(t.Context(), start) }()
	select {
	case <-held:
	case err := <-baselineDone:
		t.Fatalf("baseline finished without a selected native log in flight: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("selected native log did not reach the receiver")
	}
	setDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { setDone <- request(http.MethodPost, bodyFor("entra-signin", false)) }()
	var paused *httptest.ResponseRecorder
	select {
	case paused = <-setDone:
	case err := <-baselineDone:
		t.Fatalf("baseline finished before the in-flight receiver replied: %v", err)
	case <-time.After(time.Second):
		t.Fatal("area set waited on an in-flight native write")
	}
	allowReply()
	if err := <-baselineDone; err != nil {
		t.Fatal(err)
	}
	base := collect(0)
	for _, tenant := range []string{areaWriter, areaPeer} {
		base[tenant].wantEntra(t, nil, true)
		base[tenant].wantExchange(t, nil, true, true)
		if len(base[tenant].logs["graph2otel.startup"]) != 1 {
			t.Fatal("baseline missing the tenant startup record")
		}
	}
	t.Log("baseline received two tenants' cumulative Entra sums/histograms, Exchange gauges/mailbox twins, and only the original process writer")

	var pausedRow row
	decode(paused, &pausedRow)
	wantRow(pausedRow, "entra-signin", false, true)
	peer := base[areaPeer]
	for _, minute := range []int{5, 180} {
		off := tick(minute)
		read("entra-signin", false)
		off[areaWriter].wantEntraOff(t)
		off[areaWriter].wantExchange(t, base[areaWriter], true, minute == 180)
		off[areaPeer].wantEntra(t, peer, true)
		off[areaPeer].wantExchange(t, base[areaPeer], true, minute == 180)
		peer = off[areaPeer]
	}
	set("entra-signin", true)
	resumed := tick(181)
	read("entra-signin", true)
	resumed[areaWriter].wantEntra(t, base[areaWriter], true)
	resumed[areaWriter].wantExchange(t, base[areaWriter], true, false)
	resumed[areaPeer].wantExchange(t, base[areaPeer], true, false)

	set("exchange-config", false)
	quiet := tick(182) // same Entra window; no new source work even though it exports again
	read("exchange-config", false)
	quiet[areaWriter].wantEntra(t, resumed[areaWriter], false)
	quiet[areaWriter].wantExchange(t, nil, false, false)
	quiet[areaPeer].wantExchange(t, base[areaPeer], true, false)
	set("exchange-config", true)
	standing := tick(183)
	standing[areaWriter].wantExchange(t, base[areaWriter], true, false)
	read("exchange-config", true)

	set("exchange-config", false)
	longOff := tick(360)
	longOff[areaWriter].wantEntra(t, standing[areaWriter], true)
	longOff[areaWriter].wantExchange(t, nil, false, false)
	longOff[areaPeer].wantExchange(t, base[areaPeer], true, true)
	set("exchange-config", true)
	tick(361)[areaWriter].wantExchange(t, base[areaWriter], true, true)
	read("exchange-config", true)
	tick(362)[areaWriter].wantExchange(t, base[areaWriter], true, false)
}

// Each arm loads the same two tenants. Only the selected area of the writer
// changes in one arm, so unrelated output is compared at the same model time.
func TestGraph2otelTeamsAreaNativeDelivery(t *testing.T) {
	for _, area := range []string{"teams-phone", "m365-teams"} {
		t.Run(area, func(t *testing.T) {
			start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
			changed, set := newTeamsAreaRun(t, start)
			alwaysOn, _ := newTeamsAreaRun(t, start)
			phone := area == "teams-phone"
			due := 360 // Usage is six-hourly; M365 census is also due here.
			if phone {
				due = 60
			}
			observe := func(minute int, enabled bool, runs, last int) *areaTenantFrame {
				t.Helper()
				got, want := changed(minute), alwaysOn(minute)
				got[areaPeer].wantSameTeamsWire(t, want[areaPeer], "")
				f := got[areaWriter]
				f.wantSameTeamsWire(t, want[areaWriter], area)
				f.wantTeamsArea(t, want[areaWriter], area, enabled, runs, start, start.Add(time.Duration(last)*time.Minute))
				return f
			}
			observe(0, true, 1, 0)
			set(area, false)
			observe(1, false, 0, 0)
			set(area, true)
			observe(2, true, 1, 0) // Standing gauges now; source twins not yet due.
			set(area, false)
			if !phone {
				observe(60, false, 0, 0) // Miss a census independently of usage.
			}
			off := observe(due, false, 0, 0)
			if phone {
				var pstn float64
				for _, p := range off.metrics["teams.calls"].GetSum().GetDataPoints() {
					if areaAttr(p.GetAttributes(), "has_pstn").GetStringValue() == "true" {
						pstn += p.GetAsDouble()
					}
				}
				if pstn <= 0 || len(off.logs["teams.call"]) == 0 {
					t.Fatal("Phone pause did not exercise a live shared-inventory call cohort")
				}
			}
			set(area, true)
			observe(due+1, true, 2, due+1) // One current snapshot, not missed polls replayed.
			observe(due+2, true, 2, due+1)
			t.Logf("%s: quiet resume at +2m, hidden at +%dm, one due native snapshot per collector at +%dm", area, due, due+1)
		})
	}
}

func newTeamsAreaRun(t *testing.T, start time.Time) (func(int) areaFrame, func(string, bool)) {
	t.Helper()
	var mu sync.Mutex
	var batches []*b1Wire
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		batch, err := readAreaBatch(req)
		if err != nil {
			t.Error(err)
			http.Error(w, "invalid OTLP export", http.StatusBadRequest)
			return
		}
		mu.Lock()
		batches = append(batches, batch)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	reg := runner.Catalog()
	r := runner.New(runner.Sinks{
		OTLPMetrics: otlp.NewMetrics(server.URL, "", "", false),
		OTLPLogs:    otlp.NewLogs(server.URL, "", "", false),
	}, reg, runner.Options{SendDeadline: 3 * time.Second, SendDrainDeadline: 5 * time.Second, SendShards: 2})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.JoinQueues(ctx); err != nil {
			t.Error(err)
		}
	})
	// One assigned subscriber and one unused reservation; no SIP devices.
	// A fixture-only subscriber workload gives an hour to observe the delayed
	// call projector, using the same voice declaration as the Phone inventory.
	var loaded []*blueprint.Resolved
	for i, id := range []string{areaWriter, areaPeer} {
		bp, err := blueprint.Load(fmt.Appendf(nil, `name: teams-area-%d
environments: [{name: test}]
integrations:
  graph2otel:
    tenant:
      id: %s
      domain: teams-%d.example.com
      user_count: %d
      sites: [{name: office, country: GB, time_zone: UTC, phone_count: 2}]
    voice:
      numbers: [{site: office, slot: 1, route: calling_plan, subscriber: 1}]
    teams_call_workload: {offered_inbound_per_busy_hour: 48}
    teams_calls: {enabled: true}
    teams_call_metrics: {enabled: true}
    teams_phone: {enabled: true}
    m365_teams: {enabled: true}
    selfobs_collectors: {enabled: true}
    selfobs_exporter: {enabled: %t}
`, i, id, i, areaUsers, i == 0), reg)
		if err != nil {
			t.Fatal(err)
		}
		loaded = append(loaded, bp)
	}
	if err := blueprint.ValidateSet(loaded); err != nil {
		t.Fatal(err)
	}
	for _, bp := range loaded {
		if err := r.AddBlueprint(bp); err != nil {
			t.Fatal(err)
		}
	}
	const password = "example-teams-area-test"
	handler := control.NewHandler(control.NewStore(""), nil, password, r)
	set := func(area string, enabled bool) {
		t.Helper()
		name := loaded[0].Name
		body := fmt.Sprintf(`{"blueprint":%q,"area":%q,"enabled":%t}`, name, area, enabled)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/control/graph2otel/areas", strings.NewReader(body))
		req.SetBasicAuth("control", password)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var got control.Graph2otelAreaStatus
		want := control.Graph2otelAreaStatus{Blueprint: name, Area: area, RequestedEnabled: enabled, EffectiveEnabled: !enabled, Pending: true}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); rec.Code != http.StatusOK || err != nil || got != want {
			t.Fatalf("set %s=%t: HTTP %d: %s (want %+v)", area, enabled, rec.Code, rec.Body, want)
		}
	}
	return func(minute int) areaFrame {
		t.Helper()
		now := start.Add(time.Duration(minute) * time.Minute)
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		// RunOnce has flushed the real queues and the receiver has replied.
		mu.Lock()
		received := batches
		batches = nil
		mu.Unlock()
		frame, _ := collectAreaFrame(t, received, now, true)
		return frame
	}, set
}

func teamsAreaOf(name string) string {
	switch {
	case strings.HasPrefix(name, "m365.teams.phone_"), strings.HasPrefix(name, "m365.teams.user_configuration"), strings.HasPrefix(name, "m365.teams.sip_device"),
		name == "teams.phone_numbers", name == "teams.user_configuration", name == "teams.sip_devices":
		return "teams-phone"
	case strings.HasPrefix(name, "m365.teams."), strings.HasPrefix(name, "m365.teams_"), strings.HasPrefix(name, "m365.team_"), name == "m365.team",
		name == "m365.teams", name == "teams.device_usage.users":
		return "m365-teams"
	default:
		return ""
	}
}

func (f *areaTenantFrame) wantSameTeamsWire(t *testing.T, control *areaTenantFrame, except string) {
	t.Helper()
	// Compare native instrument values and identities, not just presence.
	// Shared collector instruments contain points for several areas.
	for _, frame := range []*areaTenantFrame{f, control} {
		other := control
		if frame == control {
			other = f
		}
		for name, m := range frame.metrics {
			if except != "" && teamsAreaOf(name) == except {
				continue
			}
			if !slices.Equal(teamsMetricPoints(t, m, except), teamsMetricPoints(t, other.metrics[name], except)) {
				t.Fatalf("%s tenant %s changed unrelated instrument %s while controlling %q", f.now, f.id, name, except)
			}
		}
		for name, logs := range frame.logs {
			if (except != "" && teamsAreaOf(name) == except) || name == "teams.call_stream" || name == "teams.call_participant" {
				continue
			}
			if !slices.Equal(teamsLogFacts(t, logs), teamsLogFacts(t, other.logs[name])) {
				t.Fatalf("%s tenant %s changed unrelated log facts for %s while controlling %q", f.now, f.id, name, except)
			}
		}
	}
}

func (f *areaTenantFrame) wantTeamsArea(t *testing.T, control *areaTenantFrame, area string, enabled bool, runs int, start, last time.Time) {
	t.Helper()
	for name, m := range f.metrics {
		if teamsAreaOf(name) == area && !enabled {
			t.Fatalf("paused %s still exported %s at %s", area, name, f.now)
		}
		for _, points := range [][]*metricspb.NumberDataPoint{m.GetGauge().GetDataPoints(), m.GetSum().GetDataPoints()} {
			for _, p := range points {
				if !enabled && teamsAreaOf(areaAttr(p.GetAttributes(), "collector").GetStringValue()) == area {
					t.Fatalf("paused %s still exported collector health in %s at %s", area, name, f.now)
				}
			}
		}
	}
	due := enabled && f.now.Equal(last)
	for name := range f.logs {
		if teamsAreaOf(name) == area && !due {
			t.Fatalf("%s exported unexpected source twin %s at %s", area, name, f.now)
		}
	}
	if !enabled {
		return
	}
	phone := area == "teams-phone"
	gauge := "m365.teams.total"
	wantValue, dimensions := float64(1), 3 // One department-sized team at the only site, three visibility buckets.
	event, wantTwins := "m365.team", 1
	collectors := map[string]string{"m365.teams": "success", "m365.teams_usage": "success"}
	if phone {
		gauge, wantValue, dimensions = "m365.teams.phone_numbers.total", 2, 2 // Distinct assigned and unused number buckets.
		event, wantTwins = "m365.teams.phone_number", 2
		collectors = map[string]string{"teams.phone_numbers": "success", "teams.user_configuration": "success", "teams.sip_devices": "empty"}
	}
	for name, m := range control.metrics {
		if teamsAreaOf(name) == area && !slices.Equal(teamsMetricPoints(t, f.metrics[name], ""), teamsMetricPoints(t, m, "")) {
			t.Fatalf("%s at %s: standing points for %s did not match the untreated observation", area, f.now, name)
		}
	}
	points := f.metrics[gauge].GetGauge().GetDataPoints()
	var total float64
	for _, p := range points {
		keys := []string{"tenant_id", "visibility"}
		if phone {
			keys = []string{"tenant_id", "number_type", "assignment_status", "activation_state", "capability"}
		}
		for _, key := range keys {
			if areaAttr(p.GetAttributes(), key).GetStringValue() == "" {
				t.Fatalf("missing bounded %s dimension on %s at %s", key, gauge, f.now)
			}
		}
		if len(p.GetAttributes()) != len(keys) || areaAttr(p.GetAttributes(), "tenant_id").GetStringValue() != f.id || p.GetTimeUnixNano() != uint64(f.now.UnixNano()) {
			t.Fatalf("invalid tenant, dimensions or clock for %s at %s", gauge, f.now)
		}
		total += p.GetAsDouble()
	}
	if len(points) != dimensions || total != wantValue {
		t.Fatalf("%s at %s: got %d standing points totalling %g, want %d totalling %g", gauge, f.now, len(points), total, dimensions, wantValue)
	}
	refresh := time.Date(f.now.Year(), f.now.Month(), f.now.Day()-2, 0, 0, 0, 0, time.UTC)
	if !phone {
		// A report date is a standing business value, not the collector's last-run clock.
		periods := make(map[string]bool)
		for _, p := range f.metrics["m365.teams_usage.report_refresh_timestamp"].GetGauge().GetDataPoints() {
			period := areaAttr(p.GetAttributes(), "report_period").GetStringValue()
			if (period != "7" && period != "30") || periods[period] || p.GetAsDouble() != float64(refresh.Unix()) || p.GetTimeUnixNano() != uint64(f.now.UnixNano()) {
				t.Fatalf("invalid standing Teams usage refresh at %s: %v", f.now, p)
			}
			periods[period] = true
		}
		if len(periods) != 2 {
			t.Fatalf("missing D7 or D30 standing Teams usage refresh at %s", f.now)
		}
	}
	if due {
		f.wantTeamsTwins(t, event, wantTwins, time.Time{}, "id")
		if phone {
			f.wantTeamsTwins(t, "m365.teams.user_configuration", areaUsers, time.Time{}, "id")
			if len(f.logs["m365.teams.sip_device"]) != 0 {
				t.Fatal("empty SIP collector invented devices")
			}
		} else {
			f.wantTeamsTwins(t, "m365.teams_device_usage", areaUsers, refresh, "user_id")
		}
	}
	outcomes := f.metrics["graph2otel.scrape.outcomes"].GetSum()
	if !outcomes.GetIsMonotonic() || outcomes.GetAggregationTemporality() != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE {
		t.Fatal("missing native cumulative collector outcomes")
	}
	f.wantTeamsCollectorPoints(t, collectors, outcomes.GetDataPoints(), float64(runs), start)
	f.wantTeamsCollectorPoints(t, collectors, f.metrics["graph2otel.scrape.last_timestamp"].GetGauge().GetDataPoints(), float64(last.Unix()), time.Time{})
}

func (f *areaTenantFrame) wantTeamsTwins(t *testing.T, event string, count int, sourceTime time.Time, idKey string) {
	t.Helper()
	logs := f.logs[event]
	if len(logs) != count {
		t.Fatalf("%s at %s: got %d source twins, want %d", event, f.now, len(logs), count)
	}
	var stamp uint64
	if !sourceTime.IsZero() {
		stamp = uint64(sourceTime.UnixNano())
	}
	seen := make(map[string]bool)
	for _, row := range logs {
		attrs := row.GetAttributes()
		id := areaAttr(attrs, idKey).GetStringValue()
		if id == "" || seen[id] || row.GetTimeUnixNano() != stamp || areaAttr(attrs, "ingest_transport").GetStringValue() != "graph" {
			t.Fatalf("%s at %s: missing or repeated source identity, wrong source time or transport", event, f.now)
		}
		seen[id] = true
	}
}

func (f *areaTenantFrame) wantTeamsCollectorPoints(t *testing.T, collectors map[string]string, points []*metricspb.NumberDataPoint, value float64, start time.Time) {
	t.Helper()
	seen := make(map[string]bool)
	for _, p := range points {
		attrs := p.GetAttributes()
		name := areaAttr(attrs, "collector").GetStringValue()
		result, ok := collectors[name]
		if !ok {
			continue
		}
		if seen[name] || p.GetAsDouble() != value || p.GetTimeUnixNano() != uint64(f.now.UnixNano()) || areaAttr(attrs, "tenant_id").GetStringValue() != f.id ||
			(!start.IsZero() && (areaAttr(attrs, "result").GetStringValue() != result || p.GetStartTimeUnixNano() != uint64(start.UnixNano()))) {
			t.Fatalf("%s at %s: wrong completion for %s (want %g, result %s): %v", f.id, f.now, name, value, result, p)
		}
		seen[name] = true
	}
	if len(seen) != len(collectors) {
		t.Fatalf("%s at %s: missing collector points: got %v, want %v", f.id, f.now, seen, collectors)
	}
}

func teamsMetricPoints(t *testing.T, m *metricspb.Metric, except string) []string {
	digests := []string{}
	add := func(p proto.Message, attrs []*commonpb.KeyValue) {
		if except == "" || teamsAreaOf(areaAttr(attrs, "collector").GetStringValue()) != except {
			digests = append(digests, fmt.Sprintf("%x", b1PayloadDigest(t, p)))
		}
	}
	for _, p := range m.GetGauge().GetDataPoints() {
		add(p, p.GetAttributes())
	}
	for _, p := range m.GetSum().GetDataPoints() {
		add(p, p.GetAttributes())
	}
	for _, p := range m.GetHistogram().GetDataPoints() {
		add(p, p.GetAttributes())
	}
	slices.Sort(digests)
	return digests
}

func teamsLogFacts(t *testing.T, logs []*logspb.LogRecord) []string {
	out := make([]string, 0, len(logs))
	for _, log := range logs {
		row := proto.CloneOf(log)
		row.Attributes = slices.DeleteFunc(row.Attributes, func(kv *commonpb.KeyValue) bool {
			// Independent real polls mint their own run and call identities.
			if row.GetEventName() == "teams.call" {
				return slices.Contains([]string{"call_id", "join_web_url", "organizer_id"}, kv.GetKey())
			}
			return kv.GetKey() == "snapshot_id"
		})
		out = append(out, fmt.Sprintf("%x", b1PayloadDigest(t, row)))
	}
	slices.Sort(out)
	return out
}

func batchHasSelectedEntra(batch *b1Wire) bool {
	for _, resource := range batch.logs.GetResourceLogs() {
		for _, scope := range resource.GetScopeLogs() {
			for _, log := range scope.GetLogRecords() {
				if log.GetEventName() == "entra.signin" && areaAttr(log.GetAttributes(), "tenant_id").GetStringValue() == areaWriter {
					return true
				}
			}
		}
	}
	return false
}

func readAreaBatch(req *http.Request) (*b1Wire, error) {
	if req.Method != http.MethodPost || req.Header.Get("Content-Encoding") != "gzip" || req.Header.Get("Content-Type") != "application/x-protobuf" {
		return nil, fmt.Errorf("expected a gzip protobuf POST to %s", req.URL.Path)
	}
	zr, err := gzip.NewReader(req.Body)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var payload io.Reader = zr
	const logByteCap = 32_000_000
	if req.URL.Path == "/v1/logs" {
		if req.ContentLength > logByteCap {
			return nil, fmt.Errorf("compressed log request exceeds %d bytes", logByteCap)
		}
		payload = io.LimitReader(zr, logByteCap+1)
	}
	body, err := io.ReadAll(payload)
	if err != nil {
		return nil, err
	}
	batch := &b1Wire{}
	switch req.URL.Path {
	case "/v1/metrics":
		return batch, proto.Unmarshal(body, &batch.metric)
	case "/v1/logs":
		if len(body) > logByteCap {
			return nil, fmt.Errorf("decoded log request exceeds %d bytes", logByteCap)
		}
		if err := proto.Unmarshal(body, &batch.logs); err != nil {
			return nil, err
		}
		var records int
		for _, resource := range batch.logs.GetResourceLogs() {
			for _, scope := range resource.GetScopeLogs() {
				records += len(scope.GetLogRecords())
			}
		}
		if records > 3_000 {
			return nil, fmt.Errorf("log request exceeds 3000 records: %d", records)
		}
		return batch, nil
	default:
		return nil, fmt.Errorf("unexpected native OTLP path %s", req.URL.Path)
	}
}

type areaFrame map[string]*areaTenantFrame

type areaTenantFrame struct {
	id      string
	now     time.Time
	logs    map[string][]*logspb.LogRecord
	metrics map[string]*metricspb.Metric
}

func areaAttr(attrs []*commonpb.KeyValue, key string) *commonpb.AnyValue {
	for _, attr := range attrs {
		if attr.GetKey() == key {
			return attr.GetValue()
		}
	}
	return nil
}

func sameAreaAttrs(a, b []*commonpb.KeyValue) bool {
	if len(a) != len(b) {
		return false
	}
	for _, kv := range a {
		if !proto.Equal(kv.GetValue(), areaAttr(b, kv.GetKey())) {
			return false
		}
	}
	return true
}

func collectAreaFrame(t *testing.T, batches []*b1Wire, now time.Time, completedPolls bool) (areaFrame, map[string]*metricspb.NumberDataPoint) {
	t.Helper()
	frame := make(areaFrame)
	for _, tenant := range []string{areaWriter, areaPeer} {
		frame[tenant] = &areaTenantFrame{tenant, now, make(map[string][]*logspb.LogRecord), make(map[string]*metricspb.Metric)}
	}
	process := make(map[string]*metricspb.NumberDataPoint)
	stamp := uint64(now.UnixNano())
	const scopeName = "github.com/rknightion/graph2otel"
	for _, batch := range batches {
		for _, resource := range batch.logs.GetResourceLogs() {
			attrs := resource.GetResource().GetAttributes()
			for _, scope := range resource.GetScopeLogs() {
				for _, log := range scope.GetLogRecords() {
					domain, _, _ := strings.Cut(log.GetEventName(), ".")
					if len(attrs) != 2 || areaAttr(attrs, "service.name").GetStringValue() != "graph2otel" ||
						areaAttr(attrs, "graph2otel.event_domain").GetStringValue() != domain || scope.GetScope().GetName() != scopeName {
						t.Fatalf("unexpected resource or scope for log %s", log.GetEventName())
					}
					tenant := frame[areaAttr(log.GetAttributes(), "tenant_id").GetStringValue()]
					if tenant == nil || log.GetObservedTimeUnixNano() != stamp || areaAttr(log.GetAttributes(), runner.BlueprintLabel) != nil {
						t.Fatalf("unexpected log identity or observation time for %s", log.GetEventName())
					}
					tenant.logs[log.GetEventName()] = append(tenant.logs[log.GetEventName()], log)
				}
			}
		}
		for _, resource := range batch.metric.GetResourceMetrics() {
			for _, scope := range resource.GetScopeMetrics() {
				// The collector gauge identifies the tenant of this same native scope
				// without adding a tenant dimension to the process metrics themselves.
				var id string
				for _, m := range scope.GetMetrics() {
					if m.GetName() == "graph2otel.collector.expected_interval" {
						for _, p := range m.GetGauge().GetDataPoints() {
							id = areaAttr(p.GetAttributes(), "tenant_id").GetStringValue()
						}
					}
				}
				tenant := frame[id]
				attrs := resource.GetResource().GetAttributes()
				if tenant == nil || len(attrs) != 1 || areaAttr(attrs, "service.name").GetStringValue() != "graph2otel" || scope.GetScope().GetName() != scopeName {
					t.Fatal("native scope lacks its declared Graph2otel identity")
				}
				for _, m := range scope.GetMetrics() {
					name := m.GetName()
					if (!completedPolls && strings.HasPrefix(name, "graph2otel.scrape.")) || name == "graph2otel.collector.watermark_timestamp" {
						t.Fatalf("collector invented %s", name)
					}
					if name == "graph2otel.series.total" || name == "graph2otel.build_info" {
						p := m.GetGauge().GetDataPoints()
						if id != areaWriter || process[name] != nil || len(p) != 1 || p[0].GetAsDouble() <= 0 ||
							p[0].GetTimeUnixNano() != stamp || areaAttr(p[0].GetAttributes(), "tenant_id") != nil {
							t.Fatalf("unexpected process writer, scope or value for %s", name)
						}
						process[name] = p[0]
						continue
					}
					if tenant.metrics[name] != nil {
						t.Fatalf("duplicate tenant instrument %s", name)
					}
					tenant.metrics[name] = m
				}
			}
		}
	}
	if len(process) != 2 {
		t.Fatal("original process writer missing build-info or series-total gauge")
	}
	return frame, process
}

func (f *areaTenantFrame) wantEntraOff(t *testing.T) {
	t.Helper()
	f.wantAbsent(t, "entra.", "entra.")
}

func (f *areaTenantFrame) wantAbsent(t *testing.T, metricPrefix, logPrefix string) {
	t.Helper()
	for name := range f.metrics {
		if strings.HasPrefix(name, metricPrefix) {
			t.Fatalf("paused area still emitted %s at %s", name, f.now)
		}
	}
	for name := range f.logs {
		if strings.HasPrefix(name, logPrefix) {
			t.Fatalf("paused area still logged %s at %s", name, f.now)
		}
	}
	for _, p := range f.metrics["graph2otel.collector.expected_interval"].GetGauge().GetDataPoints() {
		if collector := areaAttr(p.GetAttributes(), "collector").GetStringValue(); strings.HasPrefix(collector, logPrefix) {
			t.Fatalf("paused collector %s still published its interval at %s", collector, f.now)
		}
	}
}

func (f *areaTenantFrame) wantEntra(t *testing.T, before *areaTenantFrame, window bool) {
	t.Helper()
	stamp := uint64(f.now.UnixNano())
	var oldSum, oldCount uint64
	var oldDuration float64
	if before != nil {
		oldSum, oldCount, oldDuration = before.entraTotals(t, nil)
	}
	sum, count, duration := f.entraTotals(t, before)
	var signins, calls uint64
	var ms float64
	for _, log := range f.logs["entra.signin"] {
		if areaAttr(log.GetAttributes(), "ingest_transport").GetStringValue() == "blob" && log.GetTimeUnixNano() >= uint64(f.now.Add(-20*time.Minute).UnixNano()) {
			signins++
		}
	}
	for _, log := range f.logs["entra.graph_activity"] {
		end := f.now.Truncate(5 * time.Minute).Add(-5 * time.Minute)
		if at := time.Unix(0, int64(log.GetTimeUnixNano())); !at.After(end.Add(-5*time.Minute)) || at.After(end) || log.GetObservedTimeUnixNano() != stamp {
			t.Fatalf("Graph activity outside the latest lagged source window: %s, end %s", at, end)
		}
		calls++
		ms += float64(areaAttr(log.GetAttributes(), "duration_ms").GetIntValue())
	}
	if (!window && len(f.logs["entra.signin"]) != 0) || (calls > 0) != window || (signins > 0) != window {
		t.Fatalf("Entra at %s, want new window=%t: %d recent blob sign-ins, %d Graph requests", f.now, window, signins, calls)
	}
	if sum != oldSum+signins || count != oldCount+calls || duration != oldDuration+ms {
		t.Fatalf("Entra at %s, cumulative update does not reconcile with new wire logs: sign-ins %d -> %d (+%d), requests %d -> %d (+%d), duration %g -> %g (+%g)",
			f.now, oldSum, sum, signins, oldCount, count, calls, oldDuration, duration, ms)
	}
}

func (f *areaTenantFrame) entraTotals(t *testing.T, before *areaTenantFrame) (sum, count uint64, duration float64) {
	t.Helper()
	s := f.metrics[areaSum].GetSum()
	h := f.metrics[areaHist].GetExponentialHistogram()
	const cumulative = metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	if !s.GetIsMonotonic() || s.GetAggregationTemporality() != cumulative || h.GetAggregationTemporality() != cumulative {
		t.Fatalf("Entra at %s: missing native cumulative sum or exponential histogram", f.now)
	}
	stamp := uint64(f.now.UnixNano())
	for _, p := range s.GetDataPoints() {
		if p.GetTimeUnixNano() != stamp || p.GetStartTimeUnixNano() == 0 || p.GetAsDouble() <= 0 || areaAttr(p.GetAttributes(), "tenant_id").GetStringValue() != f.id {
			t.Fatal("invalid Entra sum observation")
		}
		sum += uint64(p.GetAsDouble())
	}
	for _, p := range h.GetDataPoints() {
		mass := p.GetZeroCount()
		for _, b := range []*metricspb.ExponentialHistogramDataPoint_Buckets{p.GetPositive(), p.GetNegative()} {
			for _, n := range b.GetBucketCounts() {
				mass += n
			}
		}
		if p.GetTimeUnixNano() != stamp || p.GetStartTimeUnixNano() == 0 || p.GetCount() == 0 || p.GetSum() <= 0 || mass != p.GetCount() || areaAttr(p.GetAttributes(), "tenant_id").GetStringValue() != f.id {
			t.Fatal("invalid Entra exponential histogram observation or bucket mass")
		}
		count += p.GetCount()
		duration += p.GetSum()
	}
	if sum == 0 || count == 0 {
		t.Fatal("Entra cumulative observations have no business material")
	}
	if before != nil {
		for _, old := range before.metrics[areaSum].GetSum().GetDataPoints() {
			found := false
			for _, p := range s.GetDataPoints() {
				if sameAreaAttrs(old.GetAttributes(), p.GetAttributes()) {
					found = p.GetStartTimeUnixNano() == old.GetStartTimeUnixNano() && p.GetAsDouble() >= old.GetAsDouble()
				}
			}
			if !found {
				t.Fatal("Entra sum series lost its cumulative value or start")
			}
		}
		for _, old := range before.metrics[areaHist].GetExponentialHistogram().GetDataPoints() {
			found := false
			for _, p := range h.GetDataPoints() {
				if sameAreaAttrs(old.GetAttributes(), p.GetAttributes()) {
					found = p.GetStartTimeUnixNano() == old.GetStartTimeUnixNano() && p.GetCount() >= old.GetCount() && p.GetSum() >= old.GetSum()
				}
			}
			if !found {
				t.Fatal("Entra histogram series lost its cumulative count, sum or start")
			}
		}
	}
	return sum, count, duration
}

func (f *areaTenantFrame) wantExchange(t *testing.T, baseline *areaTenantFrame, gauge, snapshot bool) {
	t.Helper()
	if !gauge {
		f.wantAbsent(t, "m365.exchange.", "m365.exchange_")
		return
	}
	points := f.metrics[areaBoxes].GetGauge().GetDataPoints()
	if len(points) != 1 || points[0].GetAsDouble() != areaUsers || points[0].GetTimeUnixNano() != uint64(f.now.UnixNano()) ||
		areaAttr(points[0].GetAttributes(), "recipient_type_details").GetStringValue() != "UserMailbox" || areaAttr(points[0].GetAttributes(), "tenant_id").GetStringValue() != f.id {
		t.Fatalf("Exchange at %s: missing current standing gauge for %d user mailboxes", f.now, areaUsers)
	}
	if !snapshot {
		for name := range f.logs {
			if strings.HasPrefix(name, "m365.exchange_") {
				t.Fatalf("Exchange at %s forced an hourly snapshot: %s", f.now, name)
			}
		}
		return
	}
	const event = "m365.exchange_mailbox"
	logs := f.logs[event]
	if len(logs) != areaUsers {
		t.Fatalf("Exchange at %s: got %d mailbox twins, want one snapshot of %d", f.now, len(logs), areaUsers)
	}
	prior := make(map[string]*logspb.LogRecord)
	if baseline != nil {
		for _, log := range baseline.logs[event] {
			prior[areaAttr(log.GetAttributes(), "exchange_guid").GetStringValue()] = log
		}
	}
	seen := make(map[string]bool)
	for _, log := range logs {
		attrs := log.GetAttributes()
		id := areaAttr(attrs, "exchange_guid").GetStringValue()
		if id == "" || seen[id] || areaAttr(attrs, "ingest_transport").GetStringValue() != "exchange_online" || log.GetTimeUnixNano() != 0 ||
			areaAttr(attrs, "tenant_id").GetStringValue() != f.id {
			t.Fatal("invalid or duplicate Exchange snapshot twin")
		}
		if baseline != nil && !sameAreaAttrs(prior[id].GetAttributes(), attrs) {
			t.Fatal("Exchange snapshot changed the standing mailbox facts")
		}
		seen[id] = true
	}
}
