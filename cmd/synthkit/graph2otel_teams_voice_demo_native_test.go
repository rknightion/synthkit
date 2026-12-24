// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/pushstatus"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

const (
	demoVoiceSlug       = "teams-calls-voice"
	demoVoiceSelected   = "voice-demo-10"
	demoVoicePeer       = "graph2otel-voice-coverage"
	demoVoiceTenant     = "cccccccc-cccc-8ccc-cccc-cccccccccccc"
	demoVoicePeerTenant = "eeeeeeee-eeee-8eee-eeee-eeeeeeeeeeee"
)

type demoVoiceRun struct {
	r       *runner.Runner
	handler http.Handler
	mu      sync.Mutex
	frames  []*b1Wire
	held    *demoVoiceHold
}

type demoVoiceHold struct {
	at      uint64
	arrived chan struct{}
	release chan struct{}
}

func newDemoVoiceRun(t *testing.T) *demoVoiceRun {
	t.Helper()
	h := &demoVoiceRun{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		batch, err := readAreaBatch(req)
		if err != nil {
			t.Error(err)
			http.Error(w, "invalid OTLP export", http.StatusBadRequest)
			return
		}
		h.mu.Lock()
		h.frames = append(h.frames, batch)
		var hold *demoVoiceHold
		if h.held != nil && demoVoiceHasCall(batch, h.held.at) {
			hold, h.held = h.held, nil
			close(hold.arrived)
		}
		h.mu.Unlock()
		if hold != nil {
			select {
			case <-hold.release:
			case <-req.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(s.Close)
	raw, err := os.ReadFile("../../e2e/fixtures/graph2otel-voice-coverage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	fixture := strings.TrimSpace(string(raw)) + "\n    teams_network: {enabled: true}\n    selfobs_collectors: {enabled: true}\n"
	const fixtureName = "graph2otel-voice-coverage"
	peer := strings.NewReplacer(demoVoiceTenant, demoVoicePeerTenant, "voice.example.com", "peer.example.com").Replace(fixture)
	reg := runner.Catalog()
	var loaded []*blueprint.Resolved
	for _, doc := range []string{strings.Replace(fixture, fixtureName, demoVoiceSelected, 1) + "    selfobs_exporter: {enabled: true}\n", peer} {
		bp, err := blueprint.Load([]byte(doc), reg)
		if err != nil {
			t.Fatal(err)
		}
		loaded = append(loaded, bp)
	}
	if err := blueprint.ValidateSet(loaded); err != nil {
		t.Fatal(err)
	}
	h.r = runner.New(runner.Sinks{OTLPLogs: otlp.NewLogs(s.URL, "", "", false), OTLPMetrics: otlp.NewMetrics(s.URL, "", "", false)}, reg,
		runner.Options{SendShards: 2, SendDeadline: 5 * time.Second, SendDrainDeadline: 6 * time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		if err := h.r.JoinQueues(ctx); err != nil {
			t.Error(err)
		}
	})
	for _, bp := range loaded {
		if err := h.r.AddBlueprint(bp); err != nil {
			t.Fatal(err)
		}
	}
	h.handler = control.NewHandler(control.NewStore(""), nil, "demo-voice-test", h.r)
	return h
}

func demoVoiceHasCall(batch *b1Wire, at uint64) bool {
	for _, resource := range batch.logs.GetResourceLogs() {
		for _, scope := range resource.GetScopeLogs() {
			for _, row := range scope.GetLogRecords() {
				if row.GetEventName() == "teams.call" && row.GetObservedTimeUnixNano() == at && areaAttr(row.GetAttributes(), "tenant_id").GetStringValue() == demoVoiceTenant {
					return true
				}
			}
		}
	}
	return false
}

func (h *demoVoiceRun) tick(t *testing.T, ctx context.Context, at time.Time) areaFrame {
	t.Helper()
	if err := h.r.RunOnce(ctx, at); err != nil {
		t.Fatalf("tick %s: %v", at, err)
	}
	return h.collect(t, at)
}

func (h *demoVoiceRun) collect(t *testing.T, at time.Time) areaFrame {
	t.Helper()
	h.mu.Lock()
	batches := h.frames
	h.frames = nil
	h.mu.Unlock()
	frames := areaFrame{}
	for _, id := range []string{demoVoiceTenant, demoVoicePeerTenant} {
		frames[id] = &areaTenantFrame{id: id, now: at, logs: map[string][]*logspb.LogRecord{}, metrics: map[string]*metricspb.Metric{}}
	}
	stamp := uint64(at.UnixNano())
	const scopeName = "github.com/rknightion/graph2otel"
	for _, b := range batches {
		for _, res := range b.logs.GetResourceLogs() {
			for _, sc := range res.GetScopeLogs() {
				for _, log := range sc.GetLogRecords() {
					f := frames[areaAttr(log.GetAttributes(), "tenant_id").GetStringValue()]
					if f == nil || log.GetObservedTimeUnixNano() != stamp || sc.GetScope().GetName() != scopeName ||
						areaAttr(res.GetResource().GetAttributes(), "service.name").GetStringValue() != "graph2otel" {
						t.Fatalf("unexpected log identity or observation time: %s", log.GetEventName())
					}
					f.logs[log.GetEventName()] = append(f.logs[log.GetEventName()], log)
				}
			}
		}
		for _, res := range b.metric.GetResourceMetrics() {
			for _, sc := range res.GetScopeMetrics() {
				var tenant string
				for _, m := range sc.GetMetrics() {
					for _, p := range m.GetGauge().GetDataPoints() {
						if m.GetName() != "graph2otel.collector.expected_interval" {
							continue
						}
						id := areaAttr(p.GetAttributes(), "tenant_id").GetStringValue()
						if tenant != "" && tenant != id {
							t.Fatal("mixed tenants in native metric scope")
						}
						tenant = id
					}
				}
				f := frames[tenant]
				if f == nil || sc.GetScope().GetName() != scopeName || areaAttr(res.GetResource().GetAttributes(), "service.name").GetStringValue() != "graph2otel" {
					t.Fatal("native metric scope has no known tenant or Graph2otel envelope")
				}
				for _, m := range sc.GetMetrics() {
					if f.metrics[m.GetName()] != nil {
						t.Fatalf("duplicate native instrument %s", m.GetName())
					}
					f.metrics[m.GetName()] = m
				}
			}
		}
	}
	for _, name := range []string{"graph2otel.build_info", "graph2otel.series.total"} {
		p := frames[demoVoiceTenant].metrics[name].GetGauge().GetDataPoints()
		if len(p) != 1 || p[0].GetTimeUnixNano() != stamp || p[0].GetAsDouble() <= 0 ||
			areaAttr(p[0].GetAttributes(), "tenant_id") != nil || frames[demoVoicePeerTenant].metrics[name] != nil {
			t.Fatalf("expected one unscoped process writer for %s at %s", name, at)
		}
	}
	return frames
}

func (h *demoVoiceRun) request(ctx context.Context, method string, enabled, auth bool) *httptest.ResponseRecorder {
	body := ""
	if method == http.MethodPost {
		body = fmt.Sprintf(`{"blueprint":%q,"area":%q,"enabled":%t}`, demoVoiceSelected, demoVoiceSlug, enabled)
	}
	req := httptest.NewRequestWithContext(ctx, method, "/control/graph2otel/areas", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth {
		req.SetBasicAuth("control", "demo-voice-test")
	}
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, req)
	return rec
}

const (
	demoDR      = "teams.direct_routing.network_effectiveness_ratio"
	demoAnswer  = "teams.call_queue.answer_rate"
	demoAbandon = "teams.call_queue.abandon_rate"
	demoWait    = "teams.call_queue.wait_time"
)

var demoVoiceCollectors = []string{"teams.call_records", "teams.pstn_calls", "teams.direct_routing_calls", "teams.voice_apps", "teams.auto_attendants", "teams.call_queues"}
var demoVoiceActivity = []string{"teams.call", "teams.call_stream", "teams.pstn_call", "teams.direct_routing_call", "teams.auto_attendant_call", "teams.call_queue_call"}
var demoVoiceInventory = []string{"teams.auto_attendant", "teams.call_queue"}
var demoVoiceCore = []string{"teams.calls", "teams.stream.rtt", "teams.pstn.calls", "teams.pstn.minutes", "teams.direct_routing.calls", "teams.auto_attendant.calls", demoWait}

func TestGraph2otelTeamsVoiceDemoNative(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	// Identical loaded tenants and model clock in the always-on reference run.
	// Only the trial receives a control mutation. Event GUIDs remain fresh in both.
	oracle, trial := newDemoVoiceRun(t), newDemoVoiceRun(t)
	start := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	at := func(minute int) time.Time { return start.Add(time.Duration(minute) * time.Minute) }
	var reference [66]areaFrame
	hiddenFacts := map[string]bool{}
	hiddenCalls := map[string]*logspb.LogRecord{} // IDs compared only within the oracle.
	visibleIDs := map[string]bool{}
	expiringClients := map[string]float64{}
	for i := range reference {
		f := oracle.tick(t, ctx, at(i))
		if i <= 60 {
			// The off-grid recollection advances the 60-minute window by one
			// minute relative to the ordinary oracle's last poll at 12:00.
			for key, n := range demoVoiceClients(t, f[demoVoiceTenant], func(end time.Time) bool {
				return end.Truncate(time.Minute).Equal(at(1))
			}) {
				expiringClients[key] += n
			}
		}
		if i > 55 && i <= 60 {
			withheld := f[demoVoiceTenant]
			for _, row := range demoVoiceSourceRows(withheld) {
				hiddenFacts[demoVoiceSourceFact(t, row)] = true
			}
			for _, row := range withheld.logs["teams.call"] {
				hiddenCalls[demoVoiceText(row, "call_id")] = row
			}
		}
		if i == 0 || i == 10 || i >= 55 {
			reference[i] = f
		}
	}
	base := reference[55][demoVoiceTenant]
	due := reference[60][demoVoiceTenant]
	resume := reference[61][demoVoiceTenant]
	next := reference[65][demoVoiceTenant]
	for _, f := range []*areaTenantFrame{base, due, next, reference[55][demoVoicePeerTenant], reference[60][demoVoicePeerTenant]} {
		demoVoiceRequireActive(t, f)
	}
	for _, id := range []string{demoVoiceTenant, demoVoicePeerTenant} {
		demoVoiceRequireStanding(t, reference[0][id])
		demoVoiceRequireOutside(t, reference[60][id])
		for _, i := range []int{0, 10} {
			for _, name := range []string{demoDR, demoAnswer, demoAbandon} {
				if reference[i][id].metrics[name] != nil {
					t.Fatalf("empty report at %s for %s manufactured %s", at(i), id, name)
				}
			}
		}
	}
	// Demonstrate actual changed model facts at the withheld poll, not a held
	// last-good rate or a guessed number. The unchanged oracle keeps these
	// standing values, but the trial gets new accepted facts on the edge.
	for _, name := range []string{demoDR, demoAnswer, demoAbandon} {
		want := demoVoiceShare(t, due, name)
		demoVoiceWantGauge(t, resume, name, want)
		demoVoiceWantGauge(t, next, name, demoVoiceShare(t, next, name))
		if name != demoAbandon && demoVoiceGauge(t, base, name).GetAsDouble() == want {
			t.Fatalf("fixture did not distinguish the warm %s report from the last visible one", name)
		}
	}
	demoVoiceWantQueueDelta(t, due, next)
	if len(due.logs["teams.call_participant"]) == 0 {
		t.Fatal("withheld grid did not exercise participant rows")
	}
	if len(due.logs[demoVoiceInventory[0]]) != 1 || len(due.logs[demoVoiceInventory[1]]) != 1 {
		t.Fatal("withheld grid did not include a real Admin inventory")
	}
	t.Logf("always-on witness: muted-grid DR=%g, VAAC answer=%g, abandon=%g; gauges remain usable at non-due %s",
		demoVoiceShare(t, due, demoDR), demoVoiceShare(t, due, demoAnswer), demoVoiceShare(t, due, demoAbandon), resume.now)
	if len(demoVoiceLogFacts(t, resume, true)) != 0 || len(resume.logs["teams.ip_phone_policy"]) != 0 || len(resume.logs["m365.teams.phone_number"]) != 0 {
		t.Fatal("fixture resume is not a non-due exporter dispatch")
	}

	for i := 0; i < 55; i++ {
		f := trial.tick(t, ctx, at(i))
		demoVoiceRememberIDs(f[demoVoiceTenant], visibleIDs)
		if i == 0 {
			for _, tenant := range f {
				demoVoiceRequireStanding(t, tenant)
				demoVoiceRequireOutside(t, tenant)
			}
		}
	}
	if rec := trial.request(ctx, http.MethodPost, false, false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated mute: HTTP %d: %s", rec.Code, rec.Body)
	}

	// Post only after the loopback handler has decoded the selected pre-off
	// call request, and before it sends the acknowledgement. RunOnce is the
	// queue flush barrier, so the next model tick cannot inherit wire frames.
	lastOn, rec := trial.muteDuringCall(t, ctx, at(55))
	demoVoiceRememberIDs(lastOn[demoVoiceTenant], visibleIDs)
	demoVoiceSameSourceFacts(t, lastOn[demoVoiceTenant], base)
	for id, tenant := range lastOn {
		demoVoiceRequireActive(t, tenant)
		demoVoiceSameLogs(t, tenant, reference[55][id], true)
		demoVoiceSameNative(t, tenant, reference[55][id])
	}
	trial.wantNetworkReceipt(t)
	t.Log("both tenants sent native calls, media metrics, PSTN/DR and AA/CQ; standing Admin, Phone and marked Network observed; selected pre-off call request settled")
	demoVoiceWantPost(t, rec, false, true)
	trial.wantStatus(t, ctx, false, true)
	for i := 56; i <= 60; i++ {
		f := trial.tick(t, ctx, at(i))
		demoVoiceAssertMuted(t, f[demoVoiceTenant])
		demoVoiceSameLogs(t, f[demoVoiceTenant], reference[i][demoVoiceTenant], false)
		demoVoiceSameLogs(t, f[demoVoicePeerTenant], reference[i][demoVoicePeerTenant], false)
		demoVoiceSameLogs(t, f[demoVoicePeerTenant], reference[i][demoVoicePeerTenant], true)
		if i == 60 {
			for id, tenant := range f {
				demoVoiceRequireOutside(t, tenant)
				for _, name := range []string{"m365.teams.phone_numbers.total", "teams.pstn_gateway.count"} {
					demoVoiceSameMetric(t, tenant, reference[i][id], name)
				}
			}
			demoVoiceRequireActive(t, f[demoVoicePeerTenant])
			demoVoiceSameNative(t, f[demoVoicePeerTenant], reference[i][demoVoicePeerTenant])
		}
	}
	trial.wantNetworkReceipt(t)
	trial.wantStatus(t, ctx, false, false)
	demoVoiceWantPost(t, trial.request(ctx, http.MethodPost, true, true), true, false)
	trial.wantStatus(t, ctx, true, false)
	frames := trial.tick(t, ctx, at(61))
	first := frames[demoVoiceTenant]
	trial.wantStatus(t, ctx, true, true)
	demoVoiceSameLogs(t, first, resume, false)
	demoVoiceSameLogs(t, frames[demoVoicePeerTenant], reference[61][demoVoicePeerTenant], true)
	demoVoiceSameNative(t, frames[demoVoicePeerTenant], reference[61][demoVoicePeerTenant])
	demoVoiceNoWithheldFacts(t, first, hiddenFacts)
	edgeIDs := demoVoiceFreshLogs(t, first, due, visibleIDs)
	demoVoiceRequireStanding(t, first)
	for _, name := range demoVoiceInventory {
		want := due.logs[name][0]
		got := first.logs[name][0]
		if got.GetBody().GetStringValue() != want.GetBody().GetStringValue() || !sameAreaAttrs(got.GetAttributes(), want.GetAttributes()) {
			t.Fatalf("%s resume changed the inventory", name)
		}
	}
	demoVoiceSameMetric(t, first, due, "teams.call_queue.count")
	demoVoiceWantEdgeDelta(t, lastOn[demoVoiceTenant], first, start)
	demoVoiceWantClients(t, first, resume, expiringClients)
	demoVoiceWarmCollector(t, first, due, lastOn[demoVoiceTenant])
	for i := 62; i <= 65; i++ {
		f := trial.tick(t, ctx, at(i))
		demoVoiceNoEdgeReplay(t, f[demoVoiceTenant], edgeIDs)
		demoVoiceNoWithheldFacts(t, f[demoVoiceTenant], hiddenFacts)
		demoVoiceSameLogs(t, f[demoVoiceTenant], reference[i][demoVoiceTenant], true)
		demoVoiceSameLogs(t, f[demoVoicePeerTenant], reference[i][demoVoicePeerTenant], true)
		if i < 65 {
			for _, name := range []string{demoDR, demoAnswer, demoAbandon, "teams.client_versions"} {
				demoVoiceSameMetric(t, f[demoVoiceTenant], first, name)
			}
		}
		if i == 65 {
			active := f[demoVoiceTenant]
			demoVoiceSameSourceFacts(t, active, next)
			demoVoiceWantLaterRevision(t, active, next, hiddenCalls)
			for _, name := range []string{demoDR, demoAnswer, demoAbandon} {
				demoVoiceWantGauge(t, active, name, demoVoiceShare(t, next, name))
			}
			demoVoiceWantActiveDelta(t, first, active, due, next)
			demoVoiceWantQueueDelta(t, first, active)
		}
	}
}

func (h *demoVoiceRun) muteDuringCall(t *testing.T, ctx context.Context, at time.Time) (areaFrame, *httptest.ResponseRecorder) {
	t.Helper()
	hold := &demoVoiceHold{uint64(at.UnixNano()), make(chan struct{}), make(chan struct{})}
	release := sync.OnceFunc(func() { close(hold.release) })
	defer release()
	h.mu.Lock()
	h.held = hold
	h.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- h.r.RunOnce(ctx, at) }()
	select {
	case <-hold.arrived:
	case err := <-done:
		t.Fatalf("pre-off tick ended without a selected call request: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	rec := h.request(ctx, http.MethodPost, false, true)
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("pre-off write did not settle: %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return h.collect(t, at), rec
}

func demoVoiceWantPost(t *testing.T, rec *httptest.ResponseRecorder, requested, effective bool) {
	t.Helper()
	var row control.Graph2otelAreaStatus
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &row) != nil {
		t.Fatalf("authenticated %s intent: HTTP %d: %s", demoVoiceSlug, rec.Code, rec.Body)
	}
	want := control.Graph2otelAreaStatus{Blueprint: demoVoiceSelected, Area: demoVoiceSlug, RequestedEnabled: requested, EffectiveEnabled: effective, Pending: requested != effective}
	if row != want {
		t.Fatalf("POST status: got %+v, want %+v", row, want)
	}
}

func (h *demoVoiceRun) wantStatus(t *testing.T, ctx context.Context, requested, effective bool) {
	t.Helper()
	rec := h.request(ctx, http.MethodGet, false, true)
	var rows []control.Graph2otelAreaStatus
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &rows) != nil {
		t.Fatalf("GET areas: HTTP %d: %s", rec.Code, rec.Body)
	}
	for name, wanted := range map[string]control.Graph2otelAreaStatus{
		demoVoiceSelected: {Blueprint: demoVoiceSelected, Area: demoVoiceSlug, RequestedEnabled: requested, EffectiveEnabled: effective, Pending: requested != effective},
		demoVoicePeer:     {Blueprint: demoVoicePeer, Area: demoVoiceSlug, RequestedEnabled: true, EffectiveEnabled: true},
	} {
		var matches []control.Graph2otelAreaStatus
		for _, row := range rows {
			if row.Blueprint == name && row.Area == demoVoiceSlug {
				matches = append(matches, row)
			}
		}
		if len(matches) != 1 || matches[0] != wanted {
			t.Fatalf("GET %s: got %+v, want %+v", name, matches, wanted)
		}
	}
}

func (h *demoVoiceRun) wantNetworkReceipt(t *testing.T) {
	t.Helper()
	_, required, states := h.r.ReadinessDelivery(pushstatus.NewStore(), false, time.Second)
	for _, s := range states {
		// Fixed model times can be in the past or future relative to the wall
		// clock of the readiness reader. Both states require a settled mark.
		if s.Name == "otlplogs" && slices.Contains(required, s.Name) && (s.State == pushstatus.LaneSuccess || s.State == pushstatus.LaneStaleSuccess) {
			return
		}
	}
	t.Fatalf("Network's required native log lane has no settled evidence: %+v", states)
}

func demoVoiceRequireActive(t *testing.T, f *areaTenantFrame) {
	t.Helper()
	for _, event := range demoVoiceActivity {
		if len(f.logs[event]) == 0 {
			t.Fatalf("%s %s: no %s", f.id, f.now, event)
		}
	}
	for _, name := range demoVoiceCore {
		m := f.metrics[name]
		positive := slices.ContainsFunc(m.GetSum().GetDataPoints(), func(p *metricspb.NumberDataPoint) bool { return p.GetAsDouble() > 0 }) ||
			slices.ContainsFunc(m.GetHistogram().GetDataPoints(), func(p *metricspb.HistogramDataPoint) bool { return p.GetCount() > 0 })
		if !positive {
			t.Fatalf("%s %s: no positive %s", f.id, f.now, name)
		}
	}
}

func demoVoiceRequireOutside(t *testing.T, f *areaTenantFrame) {
	t.Helper()
	for _, name := range []string{"m365.teams.phone_number", "m365.teams.phone_inventory_snapshot", "teams.ip_phone_policy"} {
		if len(f.logs[name]) == 0 {
			t.Fatalf("%s %s: no independent %s", f.id, f.now, name)
		}
	}
	for _, name := range []string{"m365.teams.phone_numbers.total", "teams.pstn_gateway.count"} {
		if !slices.ContainsFunc(f.metrics[name].GetGauge().GetDataPoints(), func(p *metricspb.NumberDataPoint) bool { return p.GetAsDouble() > 0 }) {
			t.Fatalf("%s %s: no independent positive %s", f.id, f.now, name)
		}
	}
}

func demoVoiceRequireStanding(t *testing.T, f *areaTenantFrame) {
	t.Helper()
	for _, name := range demoVoiceInventory {
		rows := f.logs[name]
		if len(rows) != 1 || rows[0].GetTimeUnixNano() != 0 || areaAttr(rows[0].GetAttributes(), "config_sha256").GetStringValue() == "" {
			t.Fatalf("%s %s: expected one current %s twin with no source event time", f.id, f.now, name)
		}
	}
	demoVoiceWantGauge(t, f, "teams.call_queue.count", 1)
}

func demoVoiceGrouped(name string) bool {
	return name == "teams.client_versions" || strings.HasPrefix(name, "teams.call") || strings.HasPrefix(name, "teams.stream") ||
		strings.HasPrefix(name, "teams.pstn_call") || strings.HasPrefix(name, "teams.pstn.") ||
		strings.HasPrefix(name, "teams.direct_routing") || strings.HasPrefix(name, "teams.auto_attendant")
}

func demoVoiceAssertMuted(t *testing.T, f *areaTenantFrame) {
	t.Helper()
	for name := range f.logs {
		if demoVoiceGrouped(name) {
			t.Errorf("muted %s leaked log %s", f.now, name)
		}
	}
	for name, m := range f.metrics {
		if demoVoiceGrouped(name) {
			t.Errorf("muted %s leaked metric %s", f.now, name)
		}
		for _, p := range slices.Concat(m.GetGauge().GetDataPoints(), m.GetSum().GetDataPoints()) {
			if collector := areaAttr(p.GetAttributes(), "io.m7kni.exporter.collector.name").GetStringValue(); slices.Contains(demoVoiceCollectors, collector) {
				t.Errorf("muted %s leaked collector %s on %s", f.now, collector, name)
			}
		}
		for _, p := range m.GetHistogram().GetDataPoints() {
			if collector := areaAttr(p.GetAttributes(), "io.m7kni.exporter.collector.name").GetStringValue(); slices.Contains(demoVoiceCollectors, collector) {
				t.Errorf("muted %s leaked collector %s on %s", f.now, collector, name)
			}
		}
	}
}

func demoVoiceGauge(t *testing.T, f *areaTenantFrame, name string) *metricspb.NumberDataPoint {
	t.Helper()
	points := f.metrics[name].GetGauge().GetDataPoints()
	if len(points) != 1 || points[0].GetTimeUnixNano() != uint64(f.now.UnixNano()) || points[0].GetStartTimeUnixNano() != 0 {
		t.Fatalf("%s %s: want one fresh %s gauge with no cumulative start, got %v", f.id, f.now, name, points)
	}
	return points[0]
}

func demoVoiceWantGauge(t *testing.T, f *areaTenantFrame, name string, want float64) {
	t.Helper()
	if got := demoVoiceGauge(t, f, name).GetAsDouble(); got != want {
		t.Fatalf("%s %s: %s = %g, want %g", f.id, f.now, name, got, want)
	}
}

func demoVoiceShare(t *testing.T, f *areaTenantFrame, name string) float64 {
	t.Helper()
	summary, denominator, numerator, rows := "teams.call_queue_batch", "known_result_legs", "answered_legs", "teams.call_queue_call"
	if name == demoDR {
		summary, denominator, numerator, rows = "teams.direct_routing_poll", "poll_attempts", "effective_attempts", "teams.direct_routing_call"
	}
	if name == demoAbandon {
		numerator = "abandoned_legs"
	}
	if len(f.logs[summary]) != 1 {
		t.Fatalf("%s: fixture needs one usable %s", f.now, summary)
	}
	row := f.logs[summary][0]
	d := areaAttr(row.GetAttributes(), denominator).GetIntValue()
	nv := areaAttr(row.GetAttributes(), numerator)
	n := nv.GetIntValue()
	if row.GetTimeUnixNano() != uint64(f.now.UnixNano()) || d <= 0 || d != int64(len(f.logs[rows])) || nv == nil || n < 0 || n > d {
		t.Fatalf("%s: invalid real %s denominator or numerator: %d/%d", f.now, summary, n, d)
	}
	return float64(n) / float64(d)
}

// Ignore fresh event GUIDs between independent runs. Compare the multiset of
// native event kinds, versions and true source clocks, retaining multiplicity.
func demoVoiceLogFacts(t *testing.T, f *areaTenantFrame, grouped bool) []string {
	t.Helper()
	var facts []string
	for name, rows := range f.logs {
		if demoVoiceGrouped(name) != grouped {
			continue
		}
		for _, row := range rows {
			attrs := row.GetAttributes()
			var clock string
			switch name {
			case "teams.call", "teams.call_stream", "teams.pstn_call", "teams.direct_routing_call":
				clock = areaAttr(attrs, "start_time").GetStringValue()
				if clock == "" && name == "teams.direct_routing_call" {
					clock = areaAttr(attrs, "invite_time").GetStringValue()
				}
			case "teams.auto_attendant_call", "teams.call_queue_call":
				clock = areaAttr(attrs, "end_date_time").GetStringValue()
			}
			if slices.Contains(demoVoiceActivity, name) {
				source, err := time.Parse(time.RFC3339Nano, clock)
				if err != nil || uint64(source.UnixNano()) != row.GetTimeUnixNano() || !source.Before(f.now) {
					t.Fatalf("%s %s: %s did not keep its true source clock (%q)", f.id, f.now, name, clock)
				}
			}
			facts = append(facts, fmt.Sprintf("%s/%d/%d/%s/%s", name, row.GetTimeUnixNano(), areaAttr(attrs, "version").GetIntValue(),
				areaAttr(attrs, "result").GetStringValue(), areaAttr(attrs, "config_sha256").GetStringValue()))
		}
	}
	slices.Sort(facts)
	return facts
}

func demoVoiceSameLogs(t *testing.T, got, want *areaTenantFrame, grouped bool) {
	t.Helper()
	a, b := demoVoiceLogFacts(t, got, grouped), demoVoiceLogFacts(t, want, grouped)
	if !slices.Equal(a, b) {
		t.Fatalf("%s %s: native log population differs from unchanged run (grouped=%t, got %d, want %d)", got.id, got.now, grouped, len(a), len(b))
	}
}

func demoVoiceSourceRows(f *areaTenantFrame) []*logspb.LogRecord {
	var rows []*logspb.LogRecord
	for _, event := range demoVoiceActivity {
		rows = append(rows, f.logs[event]...)
	}
	return append(rows, f.logs["teams.call_participant"]...)
}

// Between independent runners, compare typed source facts, not UUIDs. Keep
// the absolute source clock, version, route/endpoint and measurement evidence.
// Only clear per-observation identity or presentation derived from that ID.
func demoVoiceSourceFact(t *testing.T, row *logspb.LogRecord) string {
	t.Helper()
	event := row.GetEventName()
	attrs := []*commonpb.KeyValue{}
	for _, a := range row.GetAttributes() {
		switch a.GetKey() {
		case "call_id", "session_id", "segment_id", "stream_id", "participant_id", "correlation_id", "conference_id", "dialog_id":
			continue
		case "id":
			if event != "teams.call_participant" || demoVoiceExternal(row, "") {
				continue
			}
		case "organizer_id", "caller_id", "callee_id":
			if demoVoiceExternal(row, strings.TrimSuffix(a.GetKey(), "id")) {
				continue
			}
		}
		if a.GetKey() == "join_web_url" {
			// Preserve the destination and discard only the generated call ID.
			url := strings.TrimSuffix(a.GetValue().GetStringValue(), "/"+demoVoiceText(row, "call_id"))
			a = &commonpb.KeyValue{Key: a.GetKey(), Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: url}}}
		}
		attrs = append(attrs, a)
	}
	slices.SortFunc(attrs, func(a, b *commonpb.KeyValue) int { return strings.Compare(a.GetKey(), b.GetKey()) })
	body := row.GetBody()
	switch event {
	case "teams.call_participant", "teams.auto_attendant_call", "teams.call_queue_call":
		body = nil // These bodies contain hashes of minted row/leg IDs.
	}
	wire, err := (proto.MarshalOptions{Deterministic: true}).Marshal(&logspb.LogRecord{
		EventName: event, TimeUnixNano: row.GetTimeUnixNano(), Attributes: attrs, Body: body,
	})
	if err != nil {
		t.Fatalf("canonical %s source fact: %v", event, err)
	}
	return string(wire)
}

func demoVoiceExternal(row *logspb.LogRecord, prefix string) bool {
	kind := demoVoiceText(row, prefix+"identity_kind")
	return kind == "guest" || kind == "pstn"
}

func demoVoiceNoWithheldFacts(t *testing.T, f *areaTenantFrame, withheld map[string]bool) {
	t.Helper()
	for _, row := range demoVoiceSourceRows(f) {
		if withheld[demoVoiceSourceFact(t, row)] {
			t.Fatalf("%s: replayed withheld %s at source %s version %d", f.now, row.GetEventName(),
				time.Unix(0, int64(row.GetTimeUnixNano())).UTC(), areaAttr(row.GetAttributes(), "version").GetIntValue())
		}
	}
}

func demoVoiceSameSourceFacts(t *testing.T, got, want *areaTenantFrame) {
	t.Helper()
	counts := func(f *areaTenantFrame) map[string]int {
		out := map[string]int{}
		for _, row := range demoVoiceSourceRows(f) {
			out[demoVoiceSourceFact(t, row)]++
		}
		return out
	}
	if !maps.Equal(counts(got), counts(want)) {
		t.Fatalf("%s: exact ordinary source facts differ across independent ledgers", got.now)
	}
}

func demoVoiceWantLaterRevision(t *testing.T, active, oracle *areaTenantFrame, withheld map[string]*logspb.LogRecord) {
	t.Helper()
	for _, row := range oracle.logs["teams.call"] {
		previous := withheld[demoVoiceText(row, "call_id")]
		version := areaAttr(row.GetAttributes(), "version").GetIntValue()
		if previous == nil || previous.GetTimeUnixNano() != row.GetTimeUnixNano() || version <= areaAttr(previous.GetAttributes(), "version").GetIntValue() {
			continue
		}
		fact := demoVoiceSourceFact(t, row)
		for _, emitted := range active.logs["teams.call"] {
			if demoVoiceSourceFact(t, emitted) == fact && demoVoiceText(emitted, "call_id") != demoVoiceText(row, "call_id") {
				t.Logf("ordinary grid accepted a newer v%d at withheld call source %s under an independent GUID", version, demoVoiceText(emitted, "start_time"))
				return
			}
		}
	}
	t.Fatal("fixture did not prove that a genuine newer revision of a withheld call remains eligible")
}

// Keys are scoped to the source, except call_id, which is shared by Graph
// call/stream/participant rows and the connected PSTN usage row.
func demoVoiceIDs(row *logspb.LogRecord) []string {
	var keys []string
	for _, attr := range []string{"call_id", "stream_id", "segment_id", "session_id", "correlation_id", "conference_id", "dialog_id"} {
		if id := demoVoiceText(row, attr); id != "" {
			keys = append(keys, attr+":"+id)
		}
	}
	if id := demoVoiceText(row, "id"); id != "" && (row.GetEventName() == "teams.pstn_call" || row.GetEventName() == "teams.direct_routing_call") {
		keys = append(keys, "report:"+id)
	}
	return keys
}

func demoVoiceRememberIDs(f *areaTenantFrame, ids map[string]bool) {
	for name, rows := range f.logs {
		if demoVoiceGrouped(name) {
			for _, row := range rows {
				for _, key := range demoVoiceIDs(row) {
					ids[key] = true
				}
			}
		}
	}
}

func demoVoiceNoEdgeReplay(t *testing.T, f *areaTenantFrame, forbidden ...map[string]bool) {
	t.Helper()
	ids := map[string]bool{}
	demoVoiceRememberIDs(f, ids)
	for _, set := range forbidden {
		for key := range ids {
			if set[key] {
				t.Fatalf("%s: replayed selected source identity %s", f.now, key)
			}
		}
	}
}

func demoVoiceText(row *logspb.LogRecord, name string) string {
	return areaAttr(row.GetAttributes(), name).GetStringValue()
}

func demoVoiceTime(t *testing.T, row *logspb.LogRecord, which string) time.Time {
	t.Helper()
	stamp, err := time.Parse(time.RFC3339Nano, demoVoiceText(row, which))
	if err != nil {
		t.Fatalf("%s lacks a real %s: %v", row.GetEventName(), which, err)
	}
	return stamp
}

func demoVoiceFreshLogs(t *testing.T, f, due *areaTenantFrame, visible map[string]bool) map[string]bool {
	t.Helper()
	for _, event := range demoVoiceActivity {
		if len(f.logs[event]) == 0 {
			t.Fatalf("first eligible on dispatch at %s has no fresh %s", f.now, event)
		}
	}
	for event := range f.logs {
		if demoVoiceGrouped(event) && !slices.Contains(demoVoiceActivity, event) && !slices.Contains(demoVoiceInventory, event) &&
			event != "teams.call_participant" && event != "teams.direct_routing_poll" && event != "teams.call_queue_batch" {
			t.Fatalf("edge emitted unexpected grouped event %s", event)
		}
	}
	demoVoiceNoEdgeReplay(t, f, visible)
	ids := map[string]bool{}
	demoVoiceRememberIDs(f, ids)
	// The unchanged oracle has no grouped events on this off-grid dispatch.
	// New demo activity must already be complete in the five-minute window
	// ending at the actual dispatch, not at the previous poll grid.
	recent := func(row *logspb.LogRecord, begin, end, source time.Time) {
		t.Helper()
		if begin.Before(f.now.Add(-5*time.Minute)) || end.After(f.now) || end.Before(begin) {
			t.Errorf("%s: %s interval [%s, %s] must be complete within five minutes of resume dispatch", f.now, row.GetEventName(), begin, end)
		}
		if stamp := row.GetTimeUnixNano(); stamp == 0 || stamp != uint64(source.UnixNano()) {
			t.Errorf("%s: %s event time %d does not match its source clock %s", f.now, row.GetEventName(), stamp, source)
		}
	}
	callRows := f.logs["teams.call"]
	calls := map[string]*logspb.LogRecord{}
	callAt := map[time.Time]*logspb.LogRecord{}
	seen := map[string]bool{}
	unique := func(kind, key string) {
		t.Helper()
		if key == "" || seen[kind+":"+key] {
			t.Fatalf("%s: missing or repeated %s identity %q", f.now, kind, key)
		}
		seen[kind+":"+key] = true
	}
	for _, row := range callRows {
		id := demoVoiceText(row, "call_id")
		unique("call", id)
		begin, end := demoVoiceTime(t, row, "start_time"), demoVoiceTime(t, row, "end_time")
		recent(row, begin, end, begin)
		if !end.After(begin) || callAt[begin] != nil || areaAttr(row.GetAttributes(), "version").GetIntValue() != 1 {
			t.Fatalf("edge call %s is not a distinct completed v1", id)
		}
		calls[id], callAt[begin] = row, row
	}
	for _, event := range []string{"teams.call_stream", "teams.call_participant", "teams.pstn_call"} {
		for _, row := range f.logs[event] {
			id := demoVoiceText(row, "call_id")
			parent := calls[id]
			if parent == nil {
				t.Fatalf("%s does not join an edge call: %q", event, id)
			}
			switch event {
			case "teams.call_stream":
				unique("stream", demoVoiceText(row, "stream_id"))
				begin, end := demoVoiceTime(t, row, "start_time"), demoVoiceTime(t, row, "end_time")
				recent(row, begin, end, begin)
				if demoVoiceText(row, "session_id") == "" || demoVoiceText(row, "segment_id") == "" || begin.Before(demoVoiceTime(t, parent, "start_time")) || end.Before(begin) || end.After(demoVoiceTime(t, parent, "end_time")) || areaAttr(row.GetAttributes(), "version").GetIntValue() != 1 {
					t.Fatalf("stream did not keep the ready v1 call interval for %s", id)
				}
			case "teams.call_participant":
				if row.GetTimeUnixNano() != parent.GetTimeUnixNano() || areaAttr(row.GetAttributes(), "version").GetIntValue() != 1 {
					t.Fatalf("participant did not keep its v1 call clock for %s", id)
				}
			case "teams.pstn_call":
				unique("report", demoVoiceText(row, "id"))
				unique("usage call", id)
				begin, end := demoVoiceTime(t, row, "start_time"), demoVoiceTime(t, row, "end_time")
				recent(row, begin, end, begin)
				if demoVoiceText(row, "start_time") != demoVoiceText(parent, "start_time") || demoVoiceText(row, "end_time") != demoVoiceText(parent, "end_time") {
					t.Fatalf("PSTN usage did not keep its connected call interval for %s", id)
				}
			}
		}
	}

	// DR source rows expose separate report and correlation identities, not
	// a Graph call ID. The isolated cohort has distinct source starts, allowing
	// an interval join here without claiming a cross-source ID on the wire.
	trunk := demoVoiceText(due.logs["teams.direct_routing_poll"][0], "trunk_fqdn")
	var failed, effective, success4xx int
	drAt, pstnAt := map[time.Time]*logspb.LogRecord{}, map[time.Time]*logspb.LogRecord{}
	for _, row := range f.logs["teams.pstn_call"] {
		pstnAt[demoVoiceTime(t, row, "start_time")] = row
	}
	for _, row := range f.logs["teams.direct_routing_call"] {
		unique("report", demoVoiceText(row, "id"))
		unique("DR correlation", demoVoiceText(row, "correlation_id"))
		success, code := demoVoiceRouting(t, row)
		begin, end := "start_time", "end_time"
		if !success {
			failed++
			begin, end = "invite_time", "failure_time"
			if areaAttr(row.GetAttributes(), "start_time") != nil || areaAttr(row.GetAttributes(), "end_time") != nil {
				t.Fatal("failed DR attempt acquired a connected interval")
			}
			if v, ok := areaAttr(row.GetAttributes(), "duration_seconds").GetValue().(*commonpb.AnyValue_DoubleValue); !ok || v.DoubleValue != 0 {
				t.Fatal("failed DR attempt did not report zero connected seconds")
			}
		}
		started, finished := demoVoiceTime(t, row, begin), demoVoiceTime(t, row, end)
		recent(row, started, finished, started)
		if demoVoiceText(row, "trunk_fqdn") != trunk || !finished.After(started) || drAt[started] != nil || pstnAt[started] != nil {
			t.Fatal("DR row does not describe a distinct ready source attempt on the configured trunk")
		}
		drAt[started] = row
		parent := callAt[started]
		if (!success && parent != nil) || (success && (parent == nil || !demoVoiceTime(t, parent, "end_time").Equal(finished))) {
			t.Fatal("DR attempt disagrees with the presence or interval of its connected record")
		}
		if success || code == 486 || code == 600 {
			effective++
		}
		if success && code/100 == 4 {
			success4xx++
		}
	}
	if n := len(calls) + failed; n > 5 {
		t.Fatalf("edge emitted %d distinct calls/failed attempts, above its five-candidate bound", n)
	}
	dr := demoVoiceSummary(t, f, "teams.direct_routing_poll", "trunk_fqdn", trunk, map[string]int{
		"poll_attempts": len(f.logs["teams.direct_routing_call"]), "effective_attempts": effective, "source_success_sip_4xx": success4xx,
	})
	if dr.GetBody().GetStringValue() != fmt.Sprintf("Teams Direct Routing poll effectiveness (%x)", sha256.Sum256([]byte(trunk))) {
		t.Fatal("DR summary lost its trunk-specific body")
	}
	demoVoiceWantEdgeShare(t, f, demoDR, "trunk_fqdn", trunk, effective, len(f.logs["teams.direct_routing_call"]))

	attendant := demoVoiceText(due.logs["teams.auto_attendant"][0], "auto_attendant_id")
	queue := demoVoiceText(due.logs["teams.call_queue"][0], "call_queue_id")
	type transfer struct{ entry, started time.Time }
	transfers := map[string]transfer{}
	var known, answered, abandoned int
	for _, event := range []string{"teams.auto_attendant_call", "teams.call_queue_call"} {
		for _, row := range f.logs[event] {
			conference := demoVoiceText(row, "conference_id")
			unique(event, conference)
			begin, end := demoVoiceTime(t, row, "start_date_time"), demoVoiceTime(t, row, "end_date_time")
			recent(row, begin, end, end)
			result := demoVoiceText(row, "result")
			if event == "teams.auto_attendant_call" {
				parent := callAt[begin]
				if demoVoiceText(row, "auto_attendant") != attendant || parent == nil || drAt[begin] == nil || end.After(demoVoiceTime(t, parent, "end_time")) || areaAttr(row.GetAttributes(), "auto_attendant_chain_index").GetIntValue() != 1 {
					t.Fatal("AA leg does not join its configured connected DR ingress and chain")
				}
				if result == "transferred_to_cq" {
					transfers[conference] = transfer{entry: end, started: begin}
				}
				continue
			}
			unique("CQ dialog", demoVoiceText(row, "dialog_id"))
			route, transferred := transfers[conference]
			if !transferred {
				// This fixture's only non-AA path to the queue is assigned
				// Calling Plan service ingress, not just any PSTN call.
				usage := pstnAt[begin]
				if usage == nil || demoVoiceText(usage, "inventory_type") != "Service" {
					t.Fatal("CQ leg has neither an AA transfer nor an assigned direct queue ingress")
				}
				route = transfer{entry: begin, started: begin}
			}
			if demoVoiceText(row, "queue") != queue || !begin.Equal(route.entry) || end.After(demoVoiceTime(t, callAt[route.started], "end_time")) {
				t.Fatal("CQ leg does not join its configured queue and actual ingress clock")
			}
			delete(transfers, conference)
			switch result {
			case "agent_joined_conference", "transferred_to_agent", "transferred_to_callback_caller":
				known++
				answered++
			case "disconnected":
				known++
				if target := demoVoiceText(row, "call_queue_target_type"); target == "Disconnect" || target == "" {
					abandoned++
				}
			case "overflown", "timed_out", "callback_call_timed_out", "no_agent":
				known++
			}
		}
	}
	if len(transfers) != 0 || known == 0 {
		t.Fatal("edge did not complete its transferred AA legs and provide a known CQ denominator")
	}
	cq := demoVoiceSummary(t, f, "teams.call_queue_batch", "queue", queue, map[string]int{
		"known_result_legs": known, "answered_legs": answered, "abandoned_legs": abandoned,
	})
	bodyKey, err := json.Marshal([]string{f.id, "teams.call_queue_batch", queue})
	if err != nil || cq.GetBody().GetStringValue() != fmt.Sprintf("teams.call_queue_batch (%x)", sha256.Sum256(bodyKey)) {
		t.Fatal("CQ summary lost its tenant and queue-specific body")
	}
	for _, share := range []struct {
		metric, attr string
		count        int
	}{{demoAnswer, "answer_share", answered}, {demoAbandon, "abandon_share", abandoned}} {
		want := demoVoiceWantEdgeShare(t, f, share.metric, "queue", queue, share.count, known)
		if v := areaAttr(cq.GetAttributes(), share.attr); v == nil || v.GetDoubleValue() != want {
			t.Fatalf("CQ summary omitted or changed %s; want %g", share.attr, want)
		}
	}
	return ids
}

func demoVoiceRouting(t *testing.T, row *logspb.LogRecord) (bool, int) {
	t.Helper()
	s, ok := areaAttr(row.GetAttributes(), "successful_call").GetValue().(*commonpb.AnyValue_BoolValue)
	if !ok {
		t.Fatal("DR attempt has no typed source success")
	}
	return s.BoolValue, int(areaAttr(row.GetAttributes(), "final_sip_code").GetDoubleValue())
}

func demoVoiceSummary(t *testing.T, f *areaTenantFrame, event, attr, key string, counts map[string]int) *logspb.LogRecord {
	t.Helper()
	rows := f.logs[event]
	if len(rows) != 1 || key == "" || demoVoiceText(rows[0], attr) != key || rows[0].GetTimeUnixNano() != uint64(f.now.UnixNano()) {
		t.Fatalf("%s: want exactly one %s processing summary for %s", f.now, event, key)
	}
	for name, want := range counts {
		v, ok := areaAttr(rows[0].GetAttributes(), name).GetValue().(*commonpb.AnyValue_IntValue)
		if !ok || v.IntValue != int64(want) {
			t.Fatalf("%s %s: %s = %v, want %d from new source rows", f.now, event, name, v, want)
		}
	}
	return rows[0]
}

func demoVoiceWantEdgeShare(t *testing.T, f *areaTenantFrame, metric, attr, key string, numerator, denominator int) float64 {
	t.Helper()
	want := float64(numerator) / float64(denominator)
	demoVoiceWantGauge(t, f, metric, want)
	p := demoVoiceGauge(t, f, metric)
	if f.metrics[metric].GetUnit() != "1" || areaAttr(p.GetAttributes(), attr).GetStringValue() != key {
		t.Fatalf("%s edge gauge has wrong unit or attribution", metric)
	}
	return want
}

func demoVoiceCollectorValues(f *areaTenantFrame, name, collector string) []*metricspb.NumberDataPoint {
	m := f.metrics[name]
	var out []*metricspb.NumberDataPoint
	for _, p := range slices.Concat(m.GetGauge().GetDataPoints(), m.GetSum().GetDataPoints()) {
		if areaAttr(p.GetAttributes(), "io.m7kni.exporter.collector.name").GetStringValue() == collector {
			out = append(out, p)
		}
	}
	return out
}

func demoVoiceWarmCollector(t *testing.T, got, due, visible *areaTenantFrame) {
	t.Helper()
	for _, collector := range demoVoiceCollectors {
		points := demoVoiceCollectorValues(got, "graph2otel.collector.expected_interval", collector)
		if len(points) != 1 || points[0].GetAsDouble() <= 0 {
			t.Fatalf("resume lost interval for %s", collector)
		}
	}
	for _, collector := range []string{"teams.pstn_calls", "teams.direct_routing_calls", "teams.voice_apps"} {
		name := "graph2otel.collection.last_timestamp"
		a, b := demoVoiceCollectorValues(got, name, collector), demoVoiceCollectorValues(due, name, collector)
		if len(a) != 1 || len(b) != 1 || a[0].GetAsDouble() != float64(due.now.Unix()) || a[0].GetAsDouble() != b[0].GetAsDouble() {
			t.Fatalf("resume lost warm completion time for %s", collector)
		}
		name = "graph2otel.collection.outcomes"
		a, b = demoVoiceCollectorValues(got, name, collector), demoVoiceCollectorValues(visible, name, collector)
		if len(a) == 0 || !maps.EqualFunc(demoVoiceNumbers(t, got, a), demoVoiceNumbers(t, visible, b), demoVoiceEqualNumber) {
			t.Fatalf("resume exposed hidden poll counts for %s", collector)
		}
	}
}

func demoVoiceAttrs(attrs []*commonpb.KeyValue) string {
	var keys []string
	for _, kv := range attrs {
		keys = append(keys, kv.String())
	}
	slices.Sort(keys)
	return strings.Join(keys, "\n")
}

func demoVoiceNumbers(t *testing.T, f *areaTenantFrame, points []*metricspb.NumberDataPoint) map[string]*metricspb.NumberDataPoint {
	t.Helper()
	out := make(map[string]*metricspb.NumberDataPoint, len(points))
	for _, p := range points {
		key := demoVoiceAttrs(p.GetAttributes())
		if out[key] != nil || p.GetTimeUnixNano() != uint64(f.now.UnixNano()) {
			t.Fatalf("%s: duplicate or stale native number for %s", f.now, key)
		}
		out[key] = p
	}
	return out
}

func demoVoiceEqualNumber(a, b *metricspb.NumberDataPoint) bool {
	x, y := proto.CloneOf(a), proto.CloneOf(b)
	x.TimeUnixNano, y.TimeUnixNano, x.Attributes, y.Attributes = 0, 0, nil, nil
	return proto.Equal(x, y)
}

func demoVoiceSameMetric(t *testing.T, a, b *areaTenantFrame, name string) {
	t.Helper()
	x, y := a.metrics[name], b.metrics[name]
	if x.GetGauge() == nil || y.GetGauge() == nil || len(y.GetGauge().GetDataPoints()) == 0 ||
		!maps.EqualFunc(demoVoiceNumbers(t, a, x.GetGauge().GetDataPoints()), demoVoiceNumbers(t, b, y.GetGauge().GetDataPoints()), demoVoiceEqualNumber) {
		t.Fatalf("%s: %s observation does not match the current model", a.now, name)
	}
}

type demoVoiceCumulative struct {
	name, unit, labels string
	kind               metricspb.AggregationTemporality
	monotonic          bool
}

type demoVoiceValues struct {
	numbers    map[demoVoiceCumulative]*metricspb.NumberDataPoint
	histograms map[demoVoiceCumulative]*metricspb.HistogramDataPoint
}

func demoVoiceValuesAt(t *testing.T, f *areaTenantFrame) demoVoiceValues {
	t.Helper()
	out := demoVoiceValues{map[demoVoiceCumulative]*metricspb.NumberDataPoint{}, map[demoVoiceCumulative]*metricspb.HistogramDataPoint{}}
	stamp := uint64(f.now.UnixNano())
	for name, m := range f.metrics {
		if !demoVoiceGrouped(name) {
			continue
		}
		if sum := m.GetSum(); sum != nil {
			if !sum.GetIsMonotonic() || sum.GetAggregationTemporality() != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE {
				t.Fatalf("%s is not a monotonic cumulative", name)
			}
			for labels, p := range demoVoiceNumbers(t, f, sum.GetDataPoints()) {
				if p.GetStartTimeUnixNano() == 0 || p.GetStartTimeUnixNano() > stamp {
					t.Fatalf("%s missing genuine start", name)
				}
				out.numbers[demoVoiceCumulative{name, m.GetUnit(), labels, sum.GetAggregationTemporality(), sum.GetIsMonotonic()}] = p
			}
		}
		if hist := m.GetHistogram(); hist != nil {
			if hist.GetAggregationTemporality() != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE {
				t.Fatalf("%s is not a cumulative histogram", name)
			}
			for _, p := range hist.GetDataPoints() {
				key := demoVoiceCumulative{name, m.GetUnit(), demoVoiceAttrs(p.GetAttributes()), hist.GetAggregationTemporality(), false}
				if out.histograms[key] != nil || p.GetTimeUnixNano() != stamp || p.GetStartTimeUnixNano() == 0 || p.GetStartTimeUnixNano() > stamp || p.Min == nil || p.Max == nil || p.Sum == nil {
					t.Fatalf("%s missing genuine histogram start, values or fresh observation", name)
				}
				out.histograms[key] = p
			}
		}
	}
	return out
}

func demoVoiceSameNative(t *testing.T, a, b *areaTenantFrame) {
	t.Helper()
	x, y := demoVoiceValuesAt(t, a), demoVoiceValuesAt(t, b)
	for key := range y.numbers {
		if x.numbers[key] == nil || !demoVoiceEqualNumber(x.numbers[key], y.numbers[key]) {
			t.Fatalf("%s: %s did not retain its exact sum/start/attributes", a.now, key.name)
		}
	}
	if !maps.EqualFunc(x.histograms, y.histograms, func(a, b *metricspb.HistogramDataPoint) bool {
		x, y := proto.CloneOf(a), proto.CloneOf(b)
		x.TimeUnixNano, y.TimeUnixNano, x.Attributes, y.Attributes = 0, 0, nil, nil
		return proto.Equal(x, y)
	}) || len(x.numbers) != len(y.numbers) {
		t.Fatalf("%s %s: cumulative series or histogram fields changed", a.id, a.now)
	}
}

// The oracle proves the ordinary off-grid observation accepted no new rows.
// Independently reduce the new wire rows onto the last visible cumulative
// points (not the muted oracle totals). Sum dimensions are checked here by
// the dimensions observable on the corresponding source rows.
func demoVoiceWantEdgeDelta(t *testing.T, before, after *areaTenantFrame, started time.Time) {
	t.Helper()
	pre, post := demoVoiceValuesAt(t, before), demoVoiceValuesAt(t, after)
	checks := []struct {
		metric, unit, event string
		dims                []string
		row                 func(*logspb.LogRecord) ([]string, float64)
	}{
		{"teams.calls", "{call}", "teams.call", []string{"call_health"}, func(r *logspb.LogRecord) ([]string, float64) {
			return []string{demoVoiceText(r, "call_health")}, 1
		}},
		{"teams.streams", "{stream}", "teams.call_stream", []string{"media", "direction", "site", "connection_type", "stream_health"}, func(r *logspb.LogRecord) ([]string, float64) {
			return append(demoVoiceMediaDims(t, r), demoVoiceText(r, "stream_health")), 1
		}},
		{"teams.pstn.calls", "{call}", "teams.pstn_call", []string{"call_type", "connectivity_type"}, func(r *logspb.LogRecord) ([]string, float64) {
			return []string{demoVoiceText(r, "call_type"), demoVoiceText(r, "connectivity_type")}, 1
		}},
		{"teams.pstn.minutes", "min", "teams.pstn_call", nil, func(r *logspb.LogRecord) ([]string, float64) {
			return nil, demoVoiceTime(t, r, "end_time").Sub(demoVoiceTime(t, r, "start_time")).Minutes()
		}},
		{"teams.direct_routing.calls", "{call}", "teams.direct_routing_call", []string{"trunk_fqdn", "outcome", "sip_class"}, func(r *logspb.LogRecord) ([]string, float64) {
			success, code := demoVoiceRouting(t, r)
			outcome, class := "failed", "unknown"
			if success {
				outcome = "answered"
			} else if code == 486 || code == 600 {
				outcome = "busy"
			}
			if code >= 100 && code <= 699 {
				class = fmt.Sprintf("%dxx", code/100)
			}
			return []string{demoVoiceText(r, "trunk_fqdn"), outcome, class}, 1
		}},
		{"teams.auto_attendant.calls", "1", "teams.auto_attendant_call", []string{"auto_attendant", "voice_outcome"}, func(r *logspb.LogRecord) ([]string, float64) {
			var outcome string
			switch demoVoiceText(r, "result") {
			case "transferred_to_cq":
				outcome = "transferred"
			case "service_terminated":
				outcome = "terminated"
			default:
				t.Fatal("unexpected result for the fixture's AA menu")
			}
			return []string{demoVoiceText(r, "auto_attendant"), outcome}, 1
		}},
	}
	// Optional evidence is reduced from the actual stream attributes. A
	// missing measurement/diagnostic is not a real observation of zero.
	extra := demoVoiceStreamSums(after)
	for _, spec := range []struct {
		name, unit string
		dims       []string
	}{
		{"teams.stream.transport", "{stream}", []string{"site", "transport"}},
		{"teams.stream.feedback", "{rating}", []string{"media", "rating"}},
		{"teams.call.failures", "{call}", []string{"failure_stage", "reason_bucket"}},
	} {
		got := map[string]float64{}
		for k := range demoVoiceUnion(pre.numbers, post.numbers) {
			if k.name != spec.name {
				continue
			}
			p, q := pre.numbers[k], post.numbers[k]
			if k.unit != spec.unit || q == nil || q.GetStartTimeUnixNano() != uint64(started.UnixNano()) || q.GetAsDouble() < p.GetAsDouble() {
				t.Fatalf("%s edge lost a series, its unit or its active cumulative start", k.name)
			}
			if delta := q.GetAsDouble() - p.GetAsDouble(); delta != 0 || p == nil {
				got[demoVoiceDimKey(q.GetAttributes(), spec.dims)] += delta
			}
		}
		if !maps.Equal(got, extra[spec.name]) {
			t.Fatalf("%s active delta %v, want %v from typed stream evidence", spec.name, got, extra[spec.name])
		}
	}
	for _, c := range checks {
		want, got := map[string]float64{}, map[string]float64{}
		for _, r := range after.logs[c.event] {
			labels, value := c.row(r)
			want[strings.Join(labels, "\n")] += value
		}
		for k := range demoVoiceUnion(pre.numbers, post.numbers) {
			if k.name != c.metric {
				continue
			}
			p, q := pre.numbers[k], post.numbers[k]
			if k.unit != c.unit || q == nil || q.GetStartTimeUnixNano() != uint64(started.UnixNano()) || (p != nil && p.GetStartTimeUnixNano() != q.GetStartTimeUnixNano()) || q.GetAsDouble() < p.GetAsDouble() {
				t.Fatalf("%s edge lost a series, its unit or its active cumulative start (%s)", k.name, k.labels)
			}
			key := demoVoiceDimKey(q.GetAttributes(), c.dims)
			if delta := q.GetAsDouble() - p.GetAsDouble(); delta != 0 || p == nil {
				got[key] += delta
			}
		}
		equal := maps.Equal(got, want)
		if c.unit == "min" {
			equal = maps.EqualFunc(got, want, demoVoiceClose)
		} // Only fractional minutes round.
		if !equal {
			t.Fatalf("%s edge active delta = %v, want exactly %v from source rows", c.metric, got, want)
		}
	}
	for k := range demoVoiceUnion(pre.numbers, post.numbers) {
		if k.name == "teams.call.health_transitions" || k.name == "teams.call.metrics_skipped" {
			if !demoVoiceEqualNumber(pre.numbers[k], post.numbers[k]) {
				t.Fatalf("fresh v1s changed %s despite no revisions or capacity pressure", k.name)
			}
		}
	}

	for _, c := range []struct {
		metric, unit, event, field string
		scale                      float64
	}{
		{"teams.stream.rtt", "s", "teams.call_stream", "average_rtt_ms", .001},
		{"teams.stream.jitter", "s", "teams.call_stream", "average_jitter_ms", .001},
		{"teams.stream.packet_loss", "1", "teams.call_stream", "average_packet_loss_rate", 1},
		{demoWait, "s", "teams.call_queue_call", "call_queue_duration_seconds", 1},
	} {
		want := map[string][]float64{}
		dim := []string{"media", "direction", "site", "connection_type"}
		if c.metric == demoWait {
			dim = []string{"queue"}
		}
		for _, r := range after.logs[c.event] {
			v := areaAttr(r.GetAttributes(), c.field)
			if v == nil && c.metric == "teams.stream.packet_loss" && demoVoiceText(r, "media") == "video" {
				v = areaAttr(r.GetAttributes(), "video_packet_loss_rate")
			}
			if v == nil {
				continue
			} // Absent source values are not observations of zero.
			x, ok := v.GetValue().(*commonpb.AnyValue_DoubleValue)
			if !ok || x.DoubleValue < 0 || math.IsNaN(x.DoubleValue) || math.IsInf(x.DoubleValue, 0) || (c.unit == "1" && x.DoubleValue > 1) {
				t.Fatalf("invalid native %s source measurement: %v", c.metric, v)
			}
			key := demoVoiceText(r, "queue")
			if c.metric != demoWait {
				key = strings.Join(demoVoiceMediaDims(t, r), "\n")
			}
			want[key] = append(want[key], x.DoubleValue*c.scale)
		}
		if (c.metric == demoWait || c.metric == "teams.stream.rtt") && len(want) == 0 {
			t.Fatalf("edge did not exercise a real %s observation", c.metric)
		}
		for k := range demoVoiceUnion(pre.histograms, post.histograms) {
			if k.name != c.metric {
				continue
			}
			p, q := pre.histograms[k], post.histograms[k]
			if k.unit != c.unit || q == nil || q.GetStartTimeUnixNano() != uint64(started.UnixNano()) || (p != nil && !slices.Equal(p.GetExplicitBounds(), q.GetExplicitBounds())) {
				t.Fatalf("%s edge lost a histogram, its unit, grid or active start", k.name)
			}
			key := demoVoiceDimKey(q.GetAttributes(), dim)
			demoVoiceWantHistogramSamples(t, k.name, p, q, want[key])
			delete(want, key)
		}
		if len(want) != 0 {
			t.Fatalf("%s edge samples never reached their native histogram dimensions: %v", c.metric, want)
		}
	}
}

func demoVoiceStreamSums(f *areaTenantFrame) map[string]map[string]float64 {
	const transport, feedback, failures = "teams.stream.transport", "teams.stream.feedback", "teams.call.failures"
	sums := map[string]map[string]float64{transport: {}, feedback: {}, failures: {}}
	seen := map[[4]string]bool{}
	addOnce := func(instrument, first, second, bucket string) {
		key := [4]string{instrument, first, second, bucket}
		if !seen[key] {
			seen[key] = true
			sums[instrument][bucket]++
		}
	}
	for _, r := range f.logs["teams.call_stream"] {
		media := demoVoiceText(r, "media")
		if media == "audio" {
			side := "caller_"
			if demoVoiceText(r, "direction") == "calleeToCaller" {
				side = "callee_"
			}
			protocol := strings.ToLower(demoVoiceText(r, side+"transport_protocol"))
			if protocol == "tcp" || protocol == "udp" {
				sums[transport][demoVoiceText(r, side+"site")+"\n"+protocol]++
			}
		}
		for _, side := range []string{"caller_", "callee_"} {
			if rating := strings.ToLower(demoVoiceText(r, side+"feedback_rating")); rating != "" && rating != "notrated" {
				addOnce(feedback, demoVoiceText(r, "session_id"), side, media+"\n"+rating)
			}
		}
		for _, level := range []string{"session_failure_", "segment_failure_"} {
			stage, reason := strings.ToLower(demoVoiceText(r, level+"stage")), demoVoiceText(r, level+"reason")
			if stage == "" && reason == "" {
				continue
			}
			if stage != "callsetup" && stage != "midcall" {
				stage = "unknown"
			}
			bucket := "other"
			if reason == "" {
				bucket = "unspecified"
			}
			addOnce(failures, demoVoiceText(r, "call_id"), "", stage+"\n"+bucket)
		}
	}
	return sums
}

func demoVoiceMediaDims(t *testing.T, row *logspb.LogRecord) []string {
	t.Helper()
	var direction, side string
	switch demoVoiceText(row, "direction") {
	case "callerToCallee":
		direction, side = "caller_to_callee", "caller_"
	case "calleeToCaller":
		direction, side = "callee_to_caller", "callee_"
	default:
		t.Fatal("edge stream does not identify its sender")
	}
	site, conn := demoVoiceText(row, side+"site"), strings.ToLower(demoVoiceText(row, side+"connection_type"))
	if site == "" {
		site = "unmapped"
	}
	if !slices.Contains([]string{"wired", "wifi", "mobile", "tunnel"}, conn) {
		conn = "unknown"
	}
	return []string{demoVoiceText(row, "media"), direction, site, conn}
}

var demoVoiceClientDims = []string{"platform", "product_family", "version_bucket"}

func demoVoiceClients(t *testing.T, f *areaTenantFrame, includes func(time.Time) bool) map[string]float64 {
	t.Helper()
	eligible := map[string]bool{}
	for _, r := range f.logs["teams.call"] {
		if areaAttr(r.GetAttributes(), "version").GetIntValue() == 1 && includes(demoVoiceTime(t, r, "end_time")) {
			eligible[demoVoiceText(r, "call_id")] = true
		}
	}
	counts, seen := map[string]float64{}, map[[2]string]bool{}
	for _, r := range f.logs["teams.call_stream"] {
		id := demoVoiceText(r, "call_id")
		if !eligible[id] {
			continue
		}
		for _, side := range []string{"caller_", "callee_"} {
			platform := strings.ToLower(demoVoiceText(r, side+"platform"))
			family := strings.ToLower(demoVoiceText(r, side+"product_family"))
			version := demoVoiceText(r, side+"client_version")
			if platform == "" && family == "" && version == "" {
				continue
			}
			if platform == "" {
				platform = "unknown"
			}
			bucket := "unknown"
			// The fixture's versioned agents are Teams Windows-style clients.
			// Read the actual release family, not a pinned generated version.
			if version != "" {
				major, _, _ := strings.Cut(version, ".")
				if len(major) != 5 || major[0] != '2' || strings.Trim(major, "0123456789") != "" {
					t.Fatalf("unexpected fixture client version %q", version)
				}
				bucket = major[:2] + "xxx"
			}
			key := strings.Join([]string{platform, family, bucket}, "\n")
			if pair := [2]string{id, key}; !seen[pair] {
				seen[pair] = true
				counts[key]++
			}
		}
	}
	return counts
}

func demoVoiceWantClients(t *testing.T, first, oracle *areaTenantFrame, expired map[string]float64) {
	t.Helper()
	const name = "teams.client_versions"
	read := func(f *areaTenantFrame) map[string]float64 {
		m := f.metrics[name]
		if m.GetUnit() != "{call}" || m.GetGauge() == nil {
			t.Fatal("client cohort is not a native call gauge")
		}
		counts := map[string]float64{}
		for _, p := range demoVoiceNumbers(t, f, m.GetGauge().GetDataPoints()) {
			if p.GetStartTimeUnixNano() != 0 || p.GetAsDouble() <= 0 {
				t.Fatal("client cohort has a start or invented zero")
			}
			counts[demoVoiceDimKey(p.GetAttributes(), demoVoiceClientDims)] += p.GetAsDouble()
		}
		return counts
	}
	want := read(oracle)
	for key, n := range expired {
		want[key] -= n
	}
	edge := demoVoiceClients(t, first, func(end time.Time) bool {
		return !end.Truncate(time.Minute).Before(first.now.Truncate(time.Minute).Add(-59 * time.Minute))
	})
	if len(edge) == 0 {
		t.Fatal("fresh calls produced no eligible Teams client cohorts")
	}
	for key, n := range edge {
		want[key] += n
	}
	maps.DeleteFunc(want, func(_ string, n float64) bool { return n == 0 })
	if got := read(first); !maps.Equal(got, want) {
		t.Fatalf("fresh client window = %v, want exact warm window plus new, deduplicated calls %v", got, want)
	}
}

func demoVoiceDimKey(attrs []*commonpb.KeyValue, dims []string) string {
	values := make([]string, 0, len(dims))
	for _, d := range dims {
		values = append(values, areaAttr(attrs, d).GetStringValue())
	}
	return strings.Join(values, "\n")
}

func demoVoiceWantHistogramSamples(t *testing.T, name string, pre, post *metricspb.HistogramDataPoint, values []float64) {
	t.Helper()
	bounds := post.GetExplicitBounds()
	counts := make([]uint64, len(bounds)+1)
	for i := range counts {
		counts[i] = demoVoiceBucket(pre, i)
	}
	n, sum, lo, hi := pre.GetCount(), pre.GetSum(), pre.GetMin(), pre.GetMax()
	for _, v := range values {
		b, _ := slices.BinarySearch(bounds, v)
		counts[b]++
		if n == 0 {
			lo, hi = v, v
		}
		n++
		sum += v
		lo, hi = min(lo, v), max(hi, v)
	}
	if n == 0 || post.GetCount() != n || !demoVoiceClose(post.GetSum(), sum) || post.GetMin() != lo || post.GetMax() != hi || !slices.Equal(post.GetBucketCounts(), counts) {
		t.Fatalf("%s edge count, sum, extrema or buckets do not match exactly the active samples %v", name, values)
	}
}

func demoVoiceWantActiveDelta(t *testing.T, first, next, refBefore, refNext *areaTenantFrame) {
	t.Helper()
	a, b, c, d := demoVoiceValuesAt(t, first), demoVoiceValuesAt(t, next), demoVoiceValuesAt(t, refBefore), demoVoiceValuesAt(t, refNext)
	increased := map[string]bool{}
	for key := range demoVoiceUnion(a.numbers, b.numbers, c.numbers, d.numbers) {
		pre, post := a.numbers[key], b.numbers[key]
		want := d.numbers[key].GetAsDouble() - c.numbers[key].GetAsDouble()
		got := post.GetAsDouble() - pre.GetAsDouble()
		// Repeated addition of fractional seconds has ordinary float rounding.
		if want < 0 || !demoVoiceClose(got, want) || (pre != nil && pre.GetStartTimeUnixNano() != post.GetStartTimeUnixNano()) ||
			(pre == nil && post != nil && want == 0) {
			t.Fatalf("%s: %s next active increment = %g, want %g, or changed start", next.now, key.name, got, want)
		}
		increased[key.name] = increased[key.name] || want > 0
	}
	for key := range demoVoiceUnion(a.histograms, b.histograms, c.histograms, d.histograms) {
		pre, post, oraclePre, oraclePost := a.histograms[key], b.histograms[key], c.histograms[key], d.histograms[key]
		wantCount := oraclePost.GetCount() - oraclePre.GetCount()
		if post.GetCount() != pre.GetCount()+wantCount || !demoVoiceClose(post.GetSum()-pre.GetSum(), oraclePost.GetSum()-oraclePre.GetSum()) {
			t.Fatalf("%s: %s included missing/hidden histogram observations", next.now, key.name)
		}
		if post == nil {
			continue
		}
		grid := oraclePost
		if grid == nil {
			grid = pre // A dimension first introduced on the edge may be absent from the always-on oracle.
		}
		if !slices.Equal(post.GetExplicitBounds(), grid.GetExplicitBounds()) || len(post.GetBucketCounts()) != len(grid.GetBucketCounts()) ||
			(pre != nil && post.GetStartTimeUnixNano() != pre.GetStartTimeUnixNano()) {
			t.Fatalf("%s: %s changed histogram grid or start", next.now, key.name)
		}
		for i, n := range post.GetBucketCounts() {
			if n != demoVoiceBucket(pre, i)+demoVoiceBucket(oraclePost, i)-demoVoiceBucket(oraclePre, i) {
				t.Fatalf("%s: wrong active %s bucket %d", next.now, key.name, i)
			}
		}
		increased[key.name] = increased[key.name] || wantCount > 0
	}
	for _, name := range demoVoiceCore {
		if !increased[name] {
			t.Fatalf("fixture did not exercise a positive next active increment for %s", name)
		}
	}
}

// The test fixture has one queue. Independently reconstruct its active wait
// increments from the native leg rows, including the extrema of visible legs.
func demoVoiceWantQueueDelta(t *testing.T, first, next *areaTenantFrame) {
	t.Helper()
	a, b := first.metrics[demoWait].GetHistogram().GetDataPoints(), next.metrics[demoWait].GetHistogram().GetDataPoints()
	if len(a) != 1 || len(b) != 1 {
		t.Fatal("expected one retained queue wait distribution")
	}
	pre, post := a[0], b[0]
	buckets := slices.Clone(pre.GetBucketCounts())
	count, sum, lo, hi := pre.GetCount(), pre.GetSum(), pre.GetMin(), pre.GetMax()
	queue := areaAttr(pre.GetAttributes(), "queue").GetStringValue()
	for _, row := range next.logs["teams.call_queue_call"] {
		if areaAttr(row.GetAttributes(), "queue").GetStringValue() != queue {
			t.Fatal("unexpected queue leg attribution")
		}
		wait := areaAttr(row.GetAttributes(), "call_queue_duration_seconds")
		if wait == nil {
			continue
		} // A missing source wait is not an observed zero.
		v := wait.GetDoubleValue()
		i, _ := slices.BinarySearch(pre.GetExplicitBounds(), v)
		buckets[i]++
		count++
		sum += v
		lo, hi = min(lo, v), max(hi, v)
	}
	if count == pre.GetCount() || post.GetCount() != count || !demoVoiceClose(post.GetSum(), sum) || post.GetMin() != lo || post.GetMax() != hi || !slices.Equal(post.GetBucketCounts(), buckets) {
		t.Fatalf("queue wait does not reflect exactly the next active legs: count %d want %d", post.GetCount(), count)
	}
}

func demoVoiceUnion[V any](sets ...map[demoVoiceCumulative]V) map[demoVoiceCumulative]bool {
	out := map[demoVoiceCumulative]bool{}
	for _, set := range sets {
		for key := range set {
			out[key] = true
		}
	}
	return out
}

func demoVoiceClose(a, b float64) bool { return math.Abs(a-b) <= 1e-8 }

func demoVoiceBucket(p *metricspb.HistogramDataPoint, i int) uint64 {
	if i >= len(p.GetBucketCounts()) {
		return 0
	}
	return p.GetBucketCounts()[i]
}
