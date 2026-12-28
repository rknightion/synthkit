// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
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
	newRun := func(endpoint string) *runner.Runner {
		r := runner.New(runner.Sinks{
			OTLPMetrics: otlp.NewMetrics(endpoint, "", "", false),
			OTLPLogs:    otlp.NewLogs(endpoint, "", "", false),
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
		return r
	}
	r := newRun(server.URL)
	var ordinaryBatches []*b1Wire
	ordinaryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		batch, err := readAreaBatch(req)
		if err != nil {
			t.Error(err)
			http.Error(w, "invalid OTLP export", http.StatusBadRequest)
			return
		}
		mu.Lock()
		ordinaryBatches = append(ordinaryBatches, batch)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	t.Cleanup(ordinaryServer.Close)
	ordinary := newRun(ordinaryServer.URL)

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
		for id, tenant := range frame {
			tenant.wantAreaPolls(t, start, id == areaWriter)
		}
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
		base[tenant].wantExchange(t, nil, exchangeFull)
		if len(base[tenant].logs["graph2otel.startup"]) != 1 {
			t.Fatal("baseline missing the tenant startup record")
		}
	}
	t.Log("baseline received two tenants' cumulative Entra sums/histograms, Exchange gauges/mailbox twins, and only the original process writer")

	ordinaryAt := func(minute int) *areaTenantFrame {
		t.Helper()
		now := start.Add(time.Duration(minute) * time.Minute)
		if err := ordinary.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		batches := ordinaryBatches
		ordinaryBatches = nil
		mu.Unlock()
		frame, _ := collectAreaFrame(t, batches, now, false)
		for _, tenant := range frame {
			tenant.wantAreaPolls(t, start, false)
		}
		return frame[areaWriter]
	}
	oracle := entraWireOracle{ids: make(map[string]bool), drawn: make(map[string]bool)}
	oracle.check(t, base[areaWriter], nil, nil, false)
	ordinaryAt(0)

	var pausedRow row
	decode(paused, &pausedRow)
	wantRow(pausedRow, "entra-signin", false, true)
	checkMutedEntra := func(minute int, peer *areaTenantFrame) *areaTenantFrame {
		t.Helper()
		off := tick(minute)
		read("entra-signin", false)
		off[areaWriter].wantEntraOff(t)
		inventory := exchangeStanding
		if minute == 180 {
			inventory = exchangeHourly
		}
		off[areaWriter].wantExchange(t, base[areaWriter], inventory)
		off[areaPeer].wantEntra(t, peer, true) // Nonempty source window at the muted tick.
		off[areaPeer].wantExchange(t, base[areaPeer], inventory)
		return off[areaPeer]
	}
	peer := checkMutedEntra(5, base[areaPeer])
	set("entra-signin", true)
	short := tick(6)
	read("entra-signin", true)
	oracle.check(t, short[areaWriter], base[areaWriter], ordinaryAt(5), true)
	short[areaPeer].wantEntra(t, peer, false)
	active := tick(10)
	active[areaWriter].wantEntra(t, short[areaWriter], true)
	oracle.check(t, active[areaWriter], short[areaWriter], ordinaryAt(10), false)
	active[areaPeer].wantEntra(t, peer, true)

	set("entra-signin", false)
	peer = checkMutedEntra(180, active[areaPeer])
	set("entra-signin", true)
	resumed := tick(181)
	read("entra-signin", true)
	oracle.check(t, resumed[areaWriter], active[areaWriter], ordinaryAt(180), true)
	resumed[areaPeer].wantEntra(t, peer, false)
	resumed[areaWriter].wantExchange(t, base[areaWriter], exchangeStanding)
	resumed[areaPeer].wantExchange(t, base[areaPeer], exchangeStanding)

	set("exchange-config", false)
	quiet := tick(182) // same Entra window; no new source work even though it exports again
	read("exchange-config", false)
	quiet[areaWriter].wantEntra(t, resumed[areaWriter], false)
	quiet[areaWriter].wantExchange(t, nil, exchangePaused)
	quiet[areaPeer].wantExchange(t, base[areaPeer], exchangeStanding)
	set("exchange-config", true)
	standing := tick(183)
	standing[areaWriter].wantExchange(t, base[areaWriter], exchangeFull)
	standing[areaPeer].wantExchange(t, base[areaPeer], exchangeStanding)
	read("exchange-config", true)
	previous := tick(185)
	previous[areaWriter].wantEntra(t, standing[areaWriter], true)

	set("exchange-config", false)
	longOff := tick(360)
	longOff[areaWriter].wantEntra(t, previous[areaWriter], true)
	longOff[areaWriter].wantExchange(t, nil, exchangePaused)
	longOff[areaPeer].wantExchange(t, base[areaPeer], exchangeFull)
	set("exchange-config", true)
	on := tick(361)
	on[areaWriter].wantExchange(t, base[areaWriter], exchangeFull)
	read("exchange-config", true)
	// Account only for visible ordinary arrivals since the last Entra edge.
	for _, step := range []struct {
		minute int
		frame  areaFrame
	}{{182, quiet}, {183, standing}, {185, previous}, {360, longOff}, {361, on}} {
		oracle.check(t, step.frame[areaWriter], resumed[areaWriter], ordinaryAt(step.minute), false)
		resumed = step.frame
	}
	set("entra-signin", false)
	off := tick(362)
	off[areaWriter].wantEntraOff(t)
	off[areaWriter].wantExchange(t, base[areaWriter], exchangeStanding)
	set("entra-signin", true)
	collision := tick(365)
	read("entra-signin", true)
	oracle.check(t, collision[areaWriter], on[areaWriter], ordinaryAt(365), true)
	next := tick(370)
	oracle.check(t, next[areaWriter], collision[areaWriter], ordinaryAt(370), false)
	due := tick(420)
	due[areaWriter].wantExchange(t, base[areaWriter], exchangeHourly)
	due[areaPeer].wantExchange(t, base[areaPeer], exchangeHourly)
}

// Each arm loads the same two tenants. Only the selected area of the writer
// changes in one arm, so unrelated output is compared at the same model time.
func TestGraph2otelTeamsAreaNativeDelivery(t *testing.T) {
	for _, area := range []string{"teams-phone", "m365-teams"} {
		t.Run(area, func(t *testing.T) {
			phone := area == "teams-phone"
			hour, offset, due := 18, 10, 360 // The muted usage poll crosses UTC midnight; the later rollover has a non-due edge.
			if phone {
				hour, offset, due = 12, 0, 60 // Retain the busy-hour PSTN shared-inventory witness.
			}
			start := time.Date(2026, 12, 7, hour, offset, 0, 0, time.UTC)
			at := func(minute int) time.Time { return start.Add(time.Duration(minute) * time.Minute) }
			changed, set := newTeamsAreaRun(t, start)
			alwaysOn, _ := newTeamsAreaRun(t, start)
			var baseline, prior *areaTenantFrame
			snapshotIDs := make(map[string]bool)
			type expectation struct {
				muted, census, usageDue, report, edge bool
				lastCensus, lastReport                int // Last real polls, relative to start.
				earlyImage                            int // Nonzero only when source refresh leads the ordinary poll.
			}
			observe := func(minute int, wantStep expectation) *areaTenantFrame {
				t.Helper()
				got, want := changed(minute), alwaysOn(minute)
				got[areaPeer].wantSameTeamsWire(t, want[areaPeer], "")
				f := got[areaWriter]
				f.wantSameTeamsWire(t, want[areaWriter], area)
				sourceReport := max(wantStep.lastReport, wantStep.earlyImage)
				f.wantTeamsArea(t, want[areaWriter], baseline, area, !wantStep.muted, wantStep.census || wantStep.edge, wantStep.report, at(sourceReport), wantStep.earlyImage != 0, snapshotIDs)
				if !wantStep.muted {
					f.wantTeamsHealth(t, prior, area, wantStep.census, wantStep.usageDue, wantStep.edge, start, at(wantStep.lastCensus), at(wantStep.lastReport))
					prior = f
				}
				for _, tenant := range got {
					if minute != 0 && len(tenant.logs["graph2otel.startup"]) != 0 {
						t.Fatal("area dispatch replayed a startup record")
					}
				}
				return f
			}
			baseline = observe(0, expectation{census: true, usageDue: !phone, report: !phone})
			t.Logf("%s: observed normal native census, standing gauges and source clocks", area)
			mute := expectation{muted: true}
			set(area, false)
			observe(1, mute)
			set(area, true)
			observe(2, expectation{edge: true})
			set(area, false)
			if !phone {
				observe(60, mute) // Muted census independently of usage.
			}
			observe(due-1, mute)
			off := observe(due, mute)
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
			observe(due+1, expectation{edge: true, lastCensus: due, lastReport: due})
			observe(due+2, expectation{lastCensus: due, lastReport: due})
			observe(due+60, expectation{census: true, lastCensus: due + 60, lastReport: due})
			if !phone {
				observe(720, expectation{census: true, usageDue: true, report: true, lastCensus: 720, lastReport: 720})
				// At a due edge, the ordinary poll completes but cannot replay
				// the same source date previously seen by the receiver.
				set(area, false)
				observe(1079, mute)
				set(area, true)
				observe(1080, expectation{edge: true, census: true, usageDue: true, lastCensus: 1080, lastReport: 1080})
				observe(1440, expectation{census: true, usageDue: true, report: true, lastCensus: 1440, lastReport: 1440})

				// UTC midnight is ten minutes before the next six-hour poll.
				// The true report image can refresh now, but only once on edges.
				const rollover = 1790
				set(area, false)
				observe(rollover-1, mute)
				set(area, true)
				early := observe(rollover, expectation{edge: true, report: true, earlyImage: rollover, lastCensus: rollover - 1, lastReport: 1440})
				observe(rollover+1, expectation{earlyImage: rollover, lastCensus: rollover - 1, lastReport: 1440})
				set(area, false)
				observe(rollover+2, mute)
				set(area, true)
				second := observe(rollover+3, expectation{edge: true, earlyImage: rollover, lastCensus: rollover - 1, lastReport: 1440})
				observe(1799, expectation{earlyImage: rollover, lastCensus: rollover - 1, lastReport: 1440})
				regular := observe(1800, expectation{census: true, usageDue: true, report: true, lastCensus: 1800, lastReport: 1800})
				early.wantSameUsageImage(t, regular, true)
				second.wantSameUsageImage(t, regular, false)
			}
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
	var accounted teamsExporterCounts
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
		frame, process := collectAreaFrame(t, received, now, true)
		writer := frame[areaWriter]
		writer.wantSeriesReport(t, process["graph2otel.series.total"])
		accounted.check(t, writer, start)
		return frame
	}, set
}

// The writer reports its own current batch. Count attribute sets on the
// decoded wire independently in both arms, including shared health metrics.
func (f *areaTenantFrame) wantSeriesReport(t *testing.T, total *metricspb.NumberDataPoint) {
	t.Helper()
	// collectAreaFrame has already separated this single process point.
	want := map[string]int{"graph2otel.build_info": 1}
	for name, m := range f.metrics {
		if name == "graph2otel.series.active" {
			continue
		}
		seen := map[[32]byte]bool{}
		add := func(attrs []*commonpb.KeyValue) {
			seen[b1PayloadDigest(t, &commonpb.KeyValueList{Values: slices.Clone(attrs)})] = true
		}
		for _, p := range m.GetGauge().GetDataPoints() {
			add(p.GetAttributes())
		}
		for _, p := range m.GetSum().GetDataPoints() {
			add(p.GetAttributes())
		}
		for _, p := range m.GetHistogram().GetDataPoints() {
			add(p.GetAttributes())
		}
		for _, p := range m.GetExponentialHistogram().GetDataPoints() {
			add(p.GetAttributes())
		}
		if strings.HasPrefix(name, "graph2otel.series.") {
			t.Fatalf("unexpected series input %s at %s", name, f.now)
		}
		if len(seen) > 0 {
			want[name] = len(seen)
		}
	}
	count := 0
	active := f.metrics["graph2otel.series.active"]
	for _, p := range active.GetGauge().GetDataPoints() {
		name := areaAttr(p.GetAttributes(), "metric.name").GetStringValue()
		if len(p.GetAttributes()) != 1 || want[name] == 0 || p.GetAsDouble() != float64(want[name]) ||
			p.GetTimeUnixNano() != uint64(f.now.UnixNano()) || p.GetStartTimeUnixNano() != 0 {
			t.Fatalf("active series for %s at %s: got %v, want %d distinct attribute sets", name, f.now, p, want[name])
		}
		count += want[name]
		delete(want, name)
	}
	if active.GetUnit() != "{series}" || len(want) != 0 || total.GetAsDouble() != float64(count) || len(total.GetAttributes()) != 0 || total.GetStartTimeUnixNano() != 0 {
		t.Fatalf("series report at %s: missing %v, total %v, want %d", f.now, want, total, count)
	}
}

// Each arm has its own Graph reads and successful writer callbacks.
type teamsExporterCounts struct {
	reads         uint64
	logs, metrics float64
}

func (c *teamsExporterCounts) check(t *testing.T, f *areaTenantFrame, start time.Time) {
	t.Helper()
	// Start with one list per completed poll. An off-grid Teams census
	// re-offers the inventory without making another request.
	reads := map[string]bool{}
	for _, p := range f.metrics["graph2otel.collection.last_timestamp"].GetGauge().GetDataPoints() {
		if p.GetAsDouble() == float64(f.now.Unix()) {
			name := areaAttr(p.GetAttributes(), "io.m7kni.exporter.collector.name").GetStringValue()
			if name == "" || reads[name] {
				t.Fatalf("missing or duplicate Graph poll identity %q at %s", name, f.now)
			}
			reads[name] = true
		}
	}
	c.reads += uint64(len(reads))
	if reads["m365.teams"] {
		// teams.go reads the summary, installed apps and channels for each team.
		c.reads += 3 * uint64(len(f.logs["m365.team"]))
	}
	if reads["m365.teams_usage"] {
		c.reads += 2 // Three reports in teamsusage.go, including the first GET.
	}
	if reads["teams.sip_devices"] {
		c.reads += uint64(len(f.logs["m365.teams.sip_device"])) // Per-device health.
	}
	const cumulative = metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	hist := f.metrics["graph2otel.http.client.request.duration"].GetHistogram()
	if len(hist.GetDataPoints()) != 1 || hist.GetAggregationTemporality() != cumulative {
		t.Fatalf("missing cumulative Graph read histogram at %s", f.now)
	}
	p := hist.GetDataPoints()[0]
	attrs := p.GetAttributes()
	if len(attrs) != 4 || areaAttr(attrs, "tenant_id").GetStringValue() != f.id ||
		areaAttr(attrs, "http.request.method").GetStringValue() != "GET" || areaAttr(attrs, "http.response.status_code").GetIntValue() != 200 ||
		areaAttr(attrs, "server.address").GetStringValue() != "graph.microsoft.com" ||
		p.GetStartTimeUnixNano() != uint64(start.UnixNano()) || p.GetTimeUnixNano() != uint64(f.now.UnixNano()) ||
		p.GetCount() != c.reads || p.GetSum() != float64(c.reads)*.25 || p.GetMin() != .25 || p.GetMax() != .25 ||
		!slices.Equal(p.GetExplicitBounds(), []float64{.05, .1, .25, .5, 1, 2.5, 5, 10, 30}) ||
		!slices.Equal(p.GetBucketCounts(), []uint64{0, 0, c.reads, 0, 0, 0, 0, 0, 0, 0}) {
		t.Fatalf("Graph reads at %s: got %v, want %d", f.now, p, c.reads)
	}
	// The current successful write first contributes to the next export.
	for _, name := range []string{"graph2otel.otlp.delivery.export_attempts", "graph2otel.otlp.delivery.export_successes"} {
		sum := f.metrics[name].GetSum()
		want := map[string]float64{"metrics": c.metrics, "logs": c.logs}
		for _, p := range sum.GetDataPoints() {
			signal := areaAttr(p.GetAttributes(), "signal").GetStringValue()
			n, ok := want[signal]
			if !ok || len(p.GetAttributes()) != 1 || p.GetAsDouble() != n || p.GetStartTimeUnixNano() != uint64(start.UnixNano()) || p.GetTimeUnixNano() != uint64(f.now.UnixNano()) {
				t.Fatalf("%s at %s: unexpected callback count %v, want %v", name, f.now, p, want)
			}
			delete(want, signal)
		}
		if len(want) != 0 || !sum.GetIsMonotonic() || sum.GetAggregationTemporality() != cumulative {
			t.Fatalf("incomplete cumulative %s at %s", name, f.now)
		}
	}
	c.metrics++
	if len(f.logs) > 0 {
		c.logs++
	}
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
			if except != "" {
				// The two writers have different inputs. Each report has
				// already been reconciled against its own decoded frame.
				switch name {
				case "graph2otel.series.active", "graph2otel.http.client.request.duration",
					"graph2otel.otlp.delivery.export_attempts", "graph2otel.otlp.delivery.export_successes":
					continue
				}
			}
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

func (f *areaTenantFrame) wantTeamsArea(t *testing.T, control, baseline *areaTenantFrame, area string, enabled, census, report bool, lastReport time.Time, earlyImage bool, snapshotIDs map[string]bool) {
	t.Helper()
	for name, m := range f.metrics {
		if teamsAreaOf(name) == area && !enabled {
			t.Fatalf("paused %s still exported %s at %s", area, name, f.now)
		}
		for _, points := range [][]*metricspb.NumberDataPoint{m.GetGauge().GetDataPoints(), m.GetSum().GetDataPoints()} {
			for _, p := range points {
				if !enabled && teamsAreaOf(areaAttr(p.GetAttributes(), "io.m7kni.exporter.collector.name").GetStringValue()) == area {
					t.Fatalf("paused %s still exported collector health in %s at %s", area, name, f.now)
				}
			}
		}
		for _, p := range m.GetHistogram().GetDataPoints() {
			if !enabled && teamsAreaOf(areaAttr(p.GetAttributes(), "io.m7kni.exporter.collector.name").GetStringValue()) == area {
				t.Fatalf("paused %s still exported collector health in %s at %s", area, name, f.now)
			}
		}
	}
	phone := area == "teams-phone"
	inventory := []string{"m365.team", "m365.team_channel", "m365.teams_app"}
	if phone {
		inventory = []string{"m365.teams.phone_number", "m365.teams.user_configuration", "m365.teams.phone_inventory_snapshot"}
	}
	for name := range f.logs {
		if teamsAreaOf(name) != area {
			continue
		}
		if !enabled || !(census && slices.Contains(inventory, name) || report && (name == "m365.teams_device_usage" || name == "m365.team_activity")) {
			t.Errorf("%s exported unexpected source twin %s at %s", area, name, f.now)
		}
	}
	if !enabled {
		return
	}
	gauge := "m365.teams.total"
	wantValue, dimensions := float64(1), 3 // One department-sized team at the only site, three visibility buckets.
	event, wantTwins := "m365.team", 1
	if phone {
		gauge, wantValue, dimensions = "m365.teams.phone_numbers.total", 2, 2 // Distinct assigned and unused number buckets.
		event, wantTwins = "m365.teams.phone_number", 2
	}
	for name, m := range control.metrics {
		// During the off-grid refresh, the untreated binding still has
		// yesterday's report. Compare only those usage points at the true poll.
		if earlyImage && isTeamsUsageMetric(name) {
			continue
		}
		if teamsAreaOf(name) == area && !slices.Equal(teamsMetricPoints(t, f.metrics[name], ""), teamsMetricPoints(t, m, "")) {
			t.Errorf("%s at %s: standing points for %s did not match the untreated observation", area, f.now, name)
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
	refresh := time.Date(lastReport.Year(), lastReport.Month(), lastReport.Day()-2, 0, 0, 0, 0, time.UTC)
	if !phone {
		// A report date is a standing business value, not the collector's last-run clock.
		periods := make(map[string]bool)
		for _, p := range f.metrics["m365.teams_usage.report_refresh_timestamp"].GetGauge().GetDataPoints() {
			period := areaAttr(p.GetAttributes(), "report_period").GetStringValue()
			if (period != "7" && period != "30") || periods[period] || p.GetAsDouble() != float64(refresh.Unix()) || p.GetTimeUnixNano() != uint64(f.now.UnixNano()) {
				t.Errorf("invalid standing Teams usage refresh at %s: got %g, want source date %s", f.now, p.GetAsDouble(), refresh.Format(time.DateOnly))
			}
			periods[period] = true
		}
		if len(periods) != 2 {
			t.Fatalf("missing D7 or D30 standing Teams usage refresh at %s", f.now)
		}
	}
	if census {
		f.wantTeamsTwins(t, event, wantTwins, time.Time{}, "id")
		if phone {
			f.wantTeamsTwins(t, "m365.teams.user_configuration", areaUsers, time.Time{}, "id")
			f.wantPhoneSnapshotIDs(t, snapshotIDs)
			inventory = inventory[:2] // Completion markers are checked as a separate contract.
		}
		if baseline == nil {
			baseline = control
		}
		f.wantCurrentInventory(t, baseline, area, inventory, "graph")
	}
	if report {
		f.wantTeamsTwins(t, "m365.teams_device_usage", areaUsers, refresh, "user_id")
		f.wantTeamsTwins(t, "m365.team_activity", 1, refresh, "id")
		if !earlyImage {
			f.wantSameUsageImage(t, control, true)
		}
	}
}

func isTeamsUsageMetric(name string) bool {
	return name == "teams.device_usage.users" || strings.HasPrefix(name, "m365.teams_usage.")
}

func (f *areaTenantFrame) wantSameUsageImage(t *testing.T, regular *areaTenantFrame, report bool) {
	t.Helper()
	for _, frame := range []*areaTenantFrame{f, regular} {
		other := regular
		if frame == regular {
			other = f
		}
		for name, m := range frame.metrics {
			if !isTeamsUsageMetric(name) {
				continue
			}
			normalise := func(m *metricspb.Metric) []string {
				copy := proto.CloneOf(m)
				for _, p := range copy.GetGauge().GetDataPoints() {
					p.TimeUnixNano = 0
				}
				return teamsMetricPoints(t, copy, "")
			}
			if !slices.Equal(normalise(m), normalise(other.metrics[name])) {
				t.Errorf("M365 Teams at %s: early %s differs from the ordinary image at %s", f.now, name, regular.now)
			}
		}
	}
	if report {
		for _, name := range []string{"m365.teams_device_usage", "m365.team_activity"} {
			normalise := func(rows []*logspb.LogRecord) []string {
				copies := make([]*logspb.LogRecord, 0, len(rows))
				for _, row := range rows {
					copy := proto.CloneOf(row)
					copy.ObservedTimeUnixNano = 0
					copies = append(copies, copy)
				}
				return teamsLogFacts(t, copies)
			}
			if !slices.Equal(normalise(f.logs[name]), normalise(regular.logs[name])) {
				t.Errorf("M365 Teams at %s: early %s source rows differ from the ordinary image at %s", f.now, name, regular.now)
			}
		}
	}
}

// Inventory twins are fresh observations of existing objects, not timed source
// events. Compare the entire business record after normalising only observation
// time and the fresh, separately verified Phone walk ID.
func (f *areaTenantFrame) wantCurrentInventory(t *testing.T, baseline *areaTenantFrame, area string, events []string, transport string) {
	t.Helper()
	for _, event := range events {
		prior := baseline.logs[event]
		if len(prior) == 0 {
			t.Fatalf("%s fixture did not establish a baseline for %s", area, event)
		}
		rows := f.logs[event]
		if len(rows) != len(prior) {
			t.Errorf("%s at %s: got %d %s twins, want %d fresh current twins", area, f.now, len(rows), event, len(prior))
			continue
		}
		normalise := func(rows []*logspb.LogRecord) []string {
			out := make([]*logspb.LogRecord, 0, len(rows))
			for _, row := range rows {
				if row.GetTimeUnixNano() != 0 || areaAttr(row.GetAttributes(), "ingest_transport").GetStringValue() != transport {
					t.Errorf("%s at %s: invented inventory source time or wrong transport for %s", area, f.now, event)
				}
				copy := proto.CloneOf(row)
				copy.ObservedTimeUnixNano = 0
				out = append(out, copy)
			}
			return teamsLogFacts(t, out)
		}
		current := normalise(rows)
		for i := 1; i < len(current); i++ {
			if current[i] == current[i-1] {
				t.Errorf("%s at %s: duplicate current %s inventory twin", area, f.now, event)
				break
			}
		}
		if !slices.Equal(current, normalise(prior)) {
			t.Errorf("%s at %s: current %s inventory changed source object facts", area, f.now, event)
		}
	}
}

func (f *areaTenantFrame) wantTeamsTwins(t *testing.T, event string, count int, sourceTime time.Time, idKey string) {
	t.Helper()
	logs := f.logs[event]
	if len(logs) != count {
		t.Errorf("%s at %s: got %d source twins, want %d", event, f.now, len(logs), count)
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
		if !sourceTime.IsZero() {
			if areaAttr(attrs, "report_refresh_date").GetStringValue() != sourceTime.Format(time.DateOnly) ||
				areaAttr(attrs, "report_period").GetStringValue() != "7" {
				t.Fatalf("%s at %s: report refresh date or D7 period differs from the source", event, f.now)
			}
			if date := areaAttr(attrs, "last_activity_date"); date != nil {
				last, err := time.Parse(time.DateOnly, date.GetStringValue())
				if err != nil || last.After(sourceTime) {
					t.Fatalf("%s at %s: invalid last activity date for D7 source report: %s", event, f.now, date)
				}
			}
		}
		seen[id] = true
	}
}

func (f *areaTenantFrame) wantPhoneSnapshotIDs(t *testing.T, used map[string]bool) {
	t.Helper()
	const completion = "m365.teams.phone_inventory_snapshot"
	events := map[string]string{"teams.phone_numbers": "m365.teams.phone_number", "teams.user_configuration": "m365.teams.user_configuration"}
	markers := f.logs[completion]
	if len(markers) != len(events) {
		t.Errorf("Teams Phone at %s: got %d completed walk markers, want %d", f.now, len(markers), len(events))
	}
	seen := make(map[string]bool)
	for _, marker := range markers {
		attrs := marker.GetAttributes()
		collector := areaAttr(attrs, "collector").GetStringValue()
		id := areaAttr(attrs, "snapshot_id").GetStringValue()
		event := events[collector]
		if event == "" || seen[collector] || id == "" || used[id] || marker.GetTimeUnixNano() != 0 || areaAttr(attrs, "ingest_transport").GetStringValue() != "graph" {
			t.Fatalf("Teams Phone at %s: invalid or replayed completion marker for %q", f.now, collector)
		}
		seen[collector], used[id] = true, true
		rows := f.logs[event]
		if areaAttr(attrs, "entity_count").GetStringValue() != fmt.Sprint(len(rows)) {
			t.Errorf("Teams Phone at %s: %s completion did not describe its entire walk", f.now, collector)
		}
		for _, row := range rows {
			if areaAttr(row.GetAttributes(), "snapshot_id").GetStringValue() != id {
				t.Errorf("Teams Phone at %s: %s twin did not join its own walk", f.now, event)
			}
		}
	}
}

func (f *areaTenantFrame) wantTeamsHealth(t *testing.T, prior *areaTenantFrame, area string, census, report, edge bool, start, lastCensus, lastReport time.Time) {
	t.Helper()
	outcomes := f.metrics["graph2otel.collection.outcomes"].GetSum()
	if !outcomes.GetIsMonotonic() || outcomes.GetAggregationTemporality() != metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE {
		t.Fatal("missing native cumulative collector outcomes")
	}
	last := f.metrics["graph2otel.collection.last_timestamp"].GetGauge().GetDataPoints()
	value := func(points []*metricspb.NumberDataPoint, collector string) float64 {
		for _, p := range points {
			if areaAttr(p.GetAttributes(), "io.m7kni.exporter.collector.name").GetStringValue() == collector {
				return p.GetAsDouble()
			}
		}
		return 0
	}
	health := func(collectors map[string]string, exemplar string, due, freshWalkAllowed bool, finished time.Time) {
		var runs, previousFinished float64
		if prior != nil {
			runs = value(prior.metrics["graph2otel.collection.outcomes"].GetSum().GetDataPoints(), exemplar)
			previousFinished = value(prior.metrics["graph2otel.collection.last_timestamp"].GetGauge().GetDataPoints(), exemplar)
		}
		if due || freshWalkAllowed && value(outcomes.GetDataPoints(), exemplar) == runs+1 {
			// Census re-observation may account one real extra walk. Never
			// charge a hidden completion or claim an extra report poll.
			runs++
			finished = f.now
		}
		f.wantTeamsCollectorPoints(t, collectors, outcomes.GetDataPoints(), runs, start)
		f.wantTeamsCollectorPoints(t, collectors, last, max(float64(finished.Unix()), previousFinished), time.Time{})
	}
	if area == "teams-phone" {
		health(map[string]string{"teams.phone_numbers": "success", "teams.user_configuration": "success", "teams.sip_devices": "empty"}, "teams.phone_numbers", census, edge, lastCensus)
	} else {
		health(map[string]string{"m365.teams": "success"}, "m365.teams", census, edge, lastCensus)
		health(map[string]string{"m365.teams_usage": "success"}, "m365.teams_usage", report, false, lastReport)
	}
}

func (f *areaTenantFrame) wantTeamsCollectorPoints(t *testing.T, collectors map[string]string, points []*metricspb.NumberDataPoint, value float64, start time.Time) {
	t.Helper()
	seen := make(map[string]bool)
	for _, p := range points {
		attrs := p.GetAttributes()
		name := areaAttr(attrs, "io.m7kni.exporter.collector.name").GetStringValue()
		result, ok := collectors[name]
		if !ok {
			continue
		}
		if seen[name] || p.GetAsDouble() != value || p.GetTimeUnixNano() != uint64(f.now.UnixNano()) || areaAttr(attrs, "tenant_id").GetStringValue() != f.id ||
			(!start.IsZero() && (areaAttr(attrs, "result").GetStringValue() != result || p.GetStartTimeUnixNano() != uint64(start.UnixNano()))) {
			t.Errorf("%s at %s: wrong completion for %s (want %g, result %s): %v", f.id, f.now, name, value, result, p)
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
		if except == "" || teamsAreaOf(areaAttr(attrs, "io.m7kni.exporter.collector.name").GetStringValue()) != except {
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

func collectAreaFrame(t *testing.T, batches []*b1Wire, now time.Time, teamsOnly bool) (areaFrame, map[string]*metricspb.NumberDataPoint) {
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
					if teamsOnly && name == "graph2otel.collector.watermark_timestamp" {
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
		if collector := areaAttr(p.GetAttributes(), "io.m7kni.exporter.collector.name").GetStringValue(); strings.HasPrefix(collector, logPrefix) {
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
	for name, rows := range f.logs {
		if !strings.HasPrefix(name, "entra.") {
			continue
		}
		if !window || (name == "entra.provisioning" && f.now.Minute()%15 != 0) {
			t.Fatalf("unexpected ordinary %s at %s", name, f.now)
		}
		for _, row := range rows {
			wantEntraWireSource(t, row, f.now, false)
		}
	}
	var signins, calls uint64
	var ms, bytes float64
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
		bytes += float64(areaAttr(log.GetAttributes(), "response_size_bytes").GetIntValue())
	}
	if (!window && len(f.logs["entra.signin"]) != 0) || (calls > 0) != window || (signins > 0) != window {
		t.Fatalf("Entra at %s, want new window=%t: %d recent blob sign-ins, %d Graph requests", f.now, window, signins, calls)
	}
	if sum != oldSum+signins || count != oldCount+calls || duration != oldDuration+ms {
		t.Fatalf("Entra at %s, cumulative update does not reconcile with new wire logs: sign-ins %d -> %d (+%d), requests %d -> %d (+%d), duration %g -> %g (+%g)",
			f.now, oldSum, sum, signins, oldCount, count, calls, oldDuration, duration, ms)
	}
	for _, instrument := range []string{"entra.graph_activity.requests", "entra.graph_activity.endpoint_requests", "entra.graph_activity.response.size"} {
		total := func(frame *areaTenantFrame) (uint64, float64) {
			var n uint64
			var size float64
			if frame != nil {
				m := frame.metrics[instrument]
				for _, p := range m.GetSum().GetDataPoints() {
					n += uint64(p.GetAsDouble())
				}
				for _, p := range m.GetExponentialHistogram().GetDataPoints() {
					n += p.GetCount()
					size += p.GetSum()
				}
			}
			return n, size
		}
		n, size := total(f)
		oldN, oldSize := total(before)
		wantSize := oldSize
		if instrument == "entra.graph_activity.response.size" {
			wantSize += bytes
		}
		if n != oldN+calls || size != wantSize {
			t.Errorf("Entra at %s: %s does not reconcile with newly eligible wire logs: got (%d, %g), want (%d, %g)", f.now, instrument, n, size, oldN+calls, wantSize)
		}
	}
}

// Keep only active decoded rows in the metric oracle. A separate, always-on
// runner with the same binding witnesses the ordinary rows even during mute.
// Its GUIDs are independently minted, so compare ordinary source facts as a
// multiset and check the selected binding's actual wire GUIDs separately.
type entraWireOracle struct {
	ids, drawn map[string]bool
	active     []*logspb.LogRecord
}

func (o *entraWireOracle) check(t *testing.T, f, before, ordinary *areaTenantFrame, edge bool) {
	t.Helper()
	freshIDs := map[string][]string{
		"entra.signin":                 {"id", "correlation_id"},
		"entra.graph_activity":         {"request_id", "correlation_id", "operation_id", "client_request_id", "sign_in_activity_id"},
		"entra.directory_audit":        {"id", "correlation_id"},
		"entra.network_access_traffic": {"transaction_id", "connection_id"},
		"entra.provisioning":           {"id", "cycle_id", "change_id"},
		"entra.graph_notifications":    {"correlation_id"},
	}
	fact := func(row *logspb.LogRecord) string {
		copy := proto.CloneOf(row)
		copy.ObservedTimeUnixNano = 0
		copy.Attributes = slices.DeleteFunc(copy.Attributes, func(kv *commonpb.KeyValue) bool {
			return slices.Contains(freshIDs[row.GetEventName()], kv.GetKey())
		})
		return fmt.Sprintf("%x", b1PayloadDigest(t, copy))
	}
	remaining := make(map[string]int)
	if ordinary != nil {
		for event, rows := range ordinary.logs {
			if strings.HasPrefix(event, "entra.") {
				for _, row := range rows {
					wantEntraWireSource(t, row, ordinary.now, false)
					key := fact(row)
					o.drawn[key] = true
					if ordinary.now.Equal(f.now) {
						remaining[key]++
					}
				}
			}
		}
	}
	want := map[string]int{"graph-activity": 1, "interactiveUser": 1, "nonInteractiveUser": 1, "managedIdentity": 1, "servicePrincipal": 2,
		"entra.directory_audit": 1, "entra.network_access_traffic": 1, "entra.provisioning": 1, "entra.graph_notifications": 1}
	fresh, principals := make(map[string]int), make(map[string]bool)
	for event, logs := range f.logs {
		if !strings.HasPrefix(event, "entra.") {
			continue
		}
		for _, row := range logs {
			attrs := row.GetAttributes()
			for _, key := range freshIDs[event] {
				id := areaAttr(attrs, key).GetStringValue()
				if id == "" || o.ids[id] {
					t.Fatalf("Entra at %s: missing or repeated %s on %s", f.now, key, event)
				}
				o.ids[id] = true
			}
			o.active = append(o.active, row)
			key := fact(row)
			if remaining[key] > 0 {
				remaining[key]--
				continue
			}
			if before == nil { // The first ordinary observation establishes the active baseline.
				wantEntraWireSource(t, row, f.now, false)
				o.drawn[key] = true
				continue
			}
			if !edge || o.drawn[key] {
				t.Fatalf("Entra at %s: unexpected or redrawn ordinary/muted %s fact", f.now, event)
			}
			o.drawn[key] = true
			// Only unmatched, previously unseen facts can belong to the edge.
			// Recency is checked after matching, never used to select edge rows.
			kind := wantEntraWireSource(t, row, f.now, true)
			if kind == "servicePrincipal" {
				id := areaAttr(attrs, "service_principal_id").GetStringValue()
				if id == "" || principals[id] {
					t.Fatal("Entra edge did not sample two distinct service principal streams")
				}
				principals[id] = true
			}
			fresh[kind]++
		}
	}
	for _, n := range remaining {
		if n != 0 {
			t.Errorf("Entra at %s: missing ordinary source facts at their unchanged cadence", f.now)
			break
		}
	}
	if edge && !maps.Equal(fresh, want) {
		t.Errorf("Entra at %s: got fresh edge streams %v, want %v", f.now, fresh, want)
	}
	o.wantMetrics(t, f, before)
}

func wantEntraWireSource(t *testing.T, row *logspb.LogRecord, dispatch time.Time, edge bool) string {
	t.Helper()
	attrs := row.GetAttributes()
	interval := 5 * time.Minute
	kind, transport, lag := row.GetEventName(), "blob", 5*time.Minute
	switch row.GetEventName() {
	case "entra.graph_activity":
		kind = "graph-activity"
	case "entra.graph_notifications":
	case "entra.provisioning":
		interval = 15 * time.Minute
		transport, lag = "graph", 15*time.Minute
	case "entra.directory_audit", "entra.network_access_traffic":
		transport, lag = "graph", 15*time.Minute
	case "entra.signin":
		kind, lag = areaAttr(attrs, "sign_in_event_types").GetStringValue(), 10*time.Minute
		switch kind {
		case "interactiveUser":
			transport, lag = "graph", 15*time.Minute
		case "nonInteractiveUser", "managedIdentity", "servicePrincipal":
		default:
			t.Fatalf("unknown Entra sign-in stream %q", kind)
		}
	default:
		t.Fatalf("unrelated Entra event %s", row.GetEventName())
	}
	if got := areaAttr(attrs, "ingest_transport").GetStringValue(); got != transport {
		t.Errorf("Entra at %s: %s transport %q, want %q", dispatch, kind, got, transport)
	}
	at := time.Unix(0, int64(row.GetTimeUnixNano())).UTC()
	if edge {
		if at.Before(dispatch.Add(-5*time.Minute)) || !at.Before(dispatch) {
			t.Errorf("Entra edge at %s: %s source time %s (age %s) is outside the recent five-minute window before dispatch", dispatch, kind, at, dispatch.Sub(at))
		}
	} else {
		end := dispatch.Truncate(interval).Add(-lag)
		inWindow := func(end time.Time) bool { return at.After(end.Add(-interval)) && !at.After(end) }
		slowBlob := row.GetEventName() == "entra.signin" && transport == "blob" && inWindow(end.Add(-8*time.Minute))
		if !inWindow(end) && !slowBlob {
			t.Errorf("ordinary Entra at %s: %s source time %s is outside its lagged window (end %s)", dispatch, kind, at, end)
		}
	}
	if row.GetEventName() == "entra.graph_activity" {
		issued, err := time.Parse(time.RFC3339Nano, areaAttr(attrs, "token_issued_at").GetStringValue())
		if err != nil || !issued.Before(at) {
			t.Errorf("Entra at %s: Graph activity token time %s must precede request time %s (parse error: %v)", dispatch, issued, at, err)
		}
	}
	return kind
}

func (o *entraWireOracle) wantMetrics(t *testing.T, f, before *areaTenantFrame) {
	t.Helper()
	const cumulative = metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	const requests, endpoints, sizes = "entra.graph_activity.requests", "entra.graph_activity.endpoint_requests", "entra.graph_activity.response.size"
	dimensions := map[string][]string{
		areaSum:   {"result", "conditional_access_status", "risk_level_during_sign_in", "client_app_used"},
		requests:  {"request_method", "response_status_code", "identity_type", "is_replay"},
		endpoints: {"normalized_path", "request_method", "response_status_class"},
	}
	str := func(s string) *commonpb.AnyValue {
		return &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: s}}
	}
	keys := func(values ...*commonpb.AnyValue) string {
		var b strings.Builder
		for _, v := range values {
			fmt.Fprintf(&b, "%q", v.String())
		}
		return b.String()
	}
	counts := map[string]map[string]float64{areaSum: {}, requests: {}, endpoints: {}}
	duration, size := make(map[string][]int64), make(map[string][]int64)
	for _, row := range o.active {
		at := time.Unix(0, int64(row.GetTimeUnixNano()))
		observed := time.Unix(0, int64(row.GetObservedTimeUnixNano()))
		if row.GetEventName() == "entra.graph_notifications" || observed.Sub(at) > 20*time.Minute || areaAttr(row.GetAttributes(), "ingest_transport").GetStringValue() != "blob" {
			continue // Graph streams, notifications and stale blob rows are log-only.
		}
		a := func(key string) *commonpb.AnyValue { return areaAttr(row.GetAttributes(), key) }
		if row.GetEventName() == "entra.signin" {
			result := "success"
			if a("status_error_code").GetIntValue() != 0 {
				result = "failure"
			}
			counts[areaSum][keys(str(result), a("conditional_access_status"), a("risk_level_during_sign_in"), a("client_app_used"))]++
			continue
		}
		method, status := a("request_method"), a("response_status_code")
		counts[requests][keys(method, status, a("identity_type"), a("is_replay"))]++
		_, hostPath, _ := strings.Cut(a("request_uri").GetStringValue(), "://")
		_, path, ok := strings.Cut(hostPath, "/")
		if !ok || method.GetStringValue() == "" || status.GetIntValue() < 200 || status.GetIntValue() >= 600 {
			t.Fatal("invalid native Graph activity request facts")
		}
		if id := a("user_id").GetStringValue(); id != "" {
			path = strings.Replace(path, id, "{id}", 1)
		}
		class := fmt.Sprintf("%dxx", status.GetIntValue()/100)
		counts[endpoints][keys(str("/"+path), method, str(class))]++
		ms, okMS := a("duration_ms").GetValue().(*commonpb.AnyValue_IntValue)
		bytes, okBytes := a("response_size_bytes").GetValue().(*commonpb.AnyValue_IntValue)
		if !okMS || !okBytes || ms.IntValue <= 0 || bytes.IntValue <= 0 {
			t.Fatal("Graph activity did not supply positive typed duration and response size")
		}
		key := method.GetStringValue()
		duration[key], size[key] = append(duration[key], ms.IntValue), append(size[key], bytes.IntValue)
	}
	clock := func(attrs []*commonpb.KeyValue, n int, start, end, prior uint64) bool {
		return len(attrs) == n+1 && areaAttr(attrs, "tenant_id").GetStringValue() == f.id && end == uint64(f.now.UnixNano()) &&
			start > 0 && (prior == 0 || start == prior)
	}
	for name, dims := range dimensions {
		s := f.metrics[name].GetSum()
		if !s.GetIsMonotonic() || s.GetAggregationTemporality() != cumulative {
			t.Fatalf("%s is not a native monotonic cumulative sum", name)
		}
		want := counts[name]
		for _, p := range s.GetDataPoints() {
			var prior uint64
			if before != nil {
				for _, old := range before.metrics[name].GetSum().GetDataPoints() {
					if sameAreaAttrs(old.GetAttributes(), p.GetAttributes()) {
						prior = old.GetStartTimeUnixNano()
					}
				}
			}
			var attrs []*commonpb.AnyValue
			for _, dim := range dims {
				attrs = append(attrs, areaAttr(p.GetAttributes(), dim))
			}
			key := keys(attrs...)
			if n := want[key]; n == 0 || p.GetAsDouble() != n || !clock(p.GetAttributes(), len(dims), p.GetStartTimeUnixNano(), p.GetTimeUnixNano(), prior) {
				t.Errorf("Entra at %s: %s did not count exactly the active facts for %s (got %g want %g, or wrong clock)", f.now, name, key, p.GetAsDouble(), n)
			}
			delete(want, key)
		}
		if len(want) != 0 {
			t.Errorf("Entra at %s: %s missing %d active sum series", f.now, name, len(want))
		}
	}
	for _, spec := range []struct {
		name, unit string
		values     map[string][]int64
	}{{areaHist, "ms", duration}, {sizes, "By", size}} {
		m := f.metrics[spec.name]
		h := m.GetExponentialHistogram()
		if h.GetAggregationTemporality() != cumulative || m.GetUnit() != spec.unit {
			t.Fatalf("%s is not a native cumulative exponential histogram in %s", spec.name, spec.unit)
		}
		for _, p := range h.GetDataPoints() {
			method := areaAttr(p.GetAttributes(), "request_method").GetStringValue()
			values := spec.values[method]
			if len(values) == 0 {
				t.Fatalf("Entra at %s: unexpected or repeated %s series for %s", f.now, spec.name, method)
			}
			delete(spec.values, method)
			var prior uint64
			if before != nil {
				for _, old := range before.metrics[spec.name].GetExponentialHistogram().GetDataPoints() {
					if sameAreaAttrs(old.GetAttributes(), p.GetAttributes()) {
						prior = old.GetStartTimeUnixNano()
					}
				}
			}
			// Directly bin all visible values at the highest permitted scale
			// that fits the entire range, rather than using the producer's
			// incremental downscaling or trusting its reported scale.
			lo, hi := slices.Min(values), slices.Max(values)
			index := func(v int64, scale int) int32 { return int32(math.Ceil(math.Ldexp(math.Log2(float64(v)), scale))) - 1 }
			scale := 20
			for index(hi, scale)-index(lo, scale)+1 > 160 {
				scale--
			}
			offset := index(lo, scale)
			buckets := make([]uint64, index(hi, scale)-offset+1)
			var sum int64
			for _, v := range values {
				buckets[index(v, scale)-offset]++
				sum += v
			}
			if !clock(p.GetAttributes(), 1, p.GetStartTimeUnixNano(), p.GetTimeUnixNano(), prior) || p.GetScale() != int32(scale) ||
				p.GetCount() != uint64(len(values)) || p.GetSum() != float64(sum) || p.Min == nil || p.GetMin() != float64(lo) || p.Max == nil || p.GetMax() != float64(hi) ||
				p.GetZeroCount() != 0 || p.GetZeroThreshold() != 0 || len(p.GetNegative().GetBucketCounts()) != 0 ||
				p.GetPositive().GetOffset() != offset || !slices.Equal(p.GetPositive().GetBucketCounts(), buckets) {
				t.Errorf("Entra at %s: %s for %s does not match the active-only clock or distribution (want count %d, sum %d, range %d..%d, scale %d, offset %d)", f.now, spec.name, method, len(values), sum, lo, hi, scale, offset)
			}
		}
		if len(spec.values) != 0 {
			t.Errorf("Entra at %s: %s missing %d active histogram series", f.now, spec.name, len(spec.values))
		}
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

type exchangeObservation int

const (
	exchangePaused exchangeObservation = iota
	exchangeStanding
	exchangeHourly
	exchangeFull
)

func (f *areaTenantFrame) wantExchange(t *testing.T, baseline *areaTenantFrame, observation exchangeObservation) {
	t.Helper()
	// Exchange is the only M365 family selected in this two-tenant fixture.
	if observation == exchangePaused {
		f.wantAbsent(t, "m365.", "m365.")
		return
	}
	gauges := []string{
		"m365.exchange.accepted_domains", "m365.exchange.audit_config.enabled", "m365.exchange.connectors", "m365.exchange.connectors.without_tls",
		"m365.exchange.dkim.signing", areaBoxes, "m365.exchange.mailboxes.setting_enabled", "m365.exchange.org_config.setting_enabled",
		"m365.exchange.audit_bypass.enabled_count", "m365.exchange.audit_bypass.examined",
		"m365.exchange.connection_filter.ip_allow_list_length", "m365.exchange.connection_filter.ip_block_list_length",
		"m365.exchange.connection_filter.policies", "m365.exchange.outbound_spam.policies", "m365.exchange.outbound_spam.recipient_limit",
		"m365.exchange.remote_domains", "m365.exchange.transport_rules", "m365.exchange.transport_rules.redirecting",
		"m365.inbox_rules.mailboxes_covered", "m365.inbox_rules.mailboxes_total", "m365.inbox_rules.rules",
		"m365.mailbox.delegation.assignments", "m365.mailbox.delegation.mailboxes_covered", "m365.mailbox.delegation.mailboxes_total",
		"m365.mailbox_usage.quota_status.mailboxes", "m365.mailbox_usage.storage_used_bytes",
	}
	for name := range f.metrics {
		if strings.HasPrefix(name, "m365.") && !slices.Contains(gauges, name) {
			t.Fatalf("unexpected Exchange instrument %s at %s", name, f.now)
		}
	}
	for _, name := range gauges {
		points := f.metrics[name].GetGauge().GetDataPoints()
		if len(points) == 0 {
			t.Fatalf("missing Exchange gauge %s at %s", name, f.now)
		}
		for _, point := range points {
			if point.GetTimeUnixNano() != uint64(f.now.UnixNano()) || point.GetStartTimeUnixNano() != 0 || areaAttr(point.GetAttributes(), "tenant_id").GetStringValue() != f.id {
				t.Fatalf("wrong Exchange gauge time or tenant on %s at %s", name, f.now)
			}
		}
	}
	points := f.metrics[areaBoxes].GetGauge().GetDataPoints()
	if len(points) != 1 || points[0].GetAsDouble() != areaUsers || points[0].GetTimeUnixNano() != uint64(f.now.UnixNano()) ||
		areaAttr(points[0].GetAttributes(), "recipient_type_details").GetStringValue() != "UserMailbox" || areaAttr(points[0].GetAttributes(), "tenant_id").GetStringValue() != f.id {
		t.Fatalf("Exchange at %s: missing current standing gauge for %d user mailboxes", f.now, areaUsers)
	}
	if baseline != nil {
		for name, metric := range baseline.metrics {
			if !strings.HasPrefix(name, "m365.") {
				continue
			}
			want := proto.CloneOf(metric)
			for _, p := range want.GetGauge().GetDataPoints() {
				p.TimeUnixNano = uint64(f.now.UnixNano())
			}
			if !slices.Equal(teamsMetricPoints(t, f.metrics[name], ""), teamsMetricPoints(t, want, "")) {
				t.Errorf("Exchange at %s: current %s gauge differs from the standing configuration", f.now, name)
			}
		}
	}
	counts := map[string]int{}
	if observation >= exchangeHourly {
		counts = map[string]int{
			"m365.exchange_accepted_domain": 1, "m365.exchange_dkim_config": 1, "m365.exchange_audit_config": 1,
			"m365.exchange_org_config": 1, "m365.exchange_connector": 2, "m365.exchange_mailbox": areaUsers,
			"m365.exchange_audit_bypass": 1, "m365.exchange_connection_filter_policy": 1, "m365.exchange_outbound_spam_policy": 1,
			"m365.exchange_remote_domain": 1, "m365.exchange_transport_rule": 3,
		}
	}
	const usage = "m365.mailbox_usage"
	if observation == exchangeFull {
		// The 24 users include six rule owners and two deputy pairs with two grants each.
		counts["m365.inbox_rule"], counts["m365.mailbox_delegation"], counts[usage] = 6, 4, areaUsers
	}
	for name := range f.logs {
		if strings.HasPrefix(name, "m365.") && counts[name] == 0 {
			t.Fatalf("Exchange at %s: unexpected snapshot %s", f.now, name)
		}
	}
	if observation == exchangeStanding {
		return
	}
	reference := baseline
	if reference == nil {
		reference = f
	}
	for event, n := range counts {
		if len(f.logs[event]) != n {
			t.Fatalf("Exchange at %s: got %d %s rows, want %d", f.now, len(f.logs[event]), event, n)
		}
		if event != usage {
			f.wantCurrentInventory(t, reference, "exchange-config", []string{event}, "exchange_online")
			continue
		}
		// The second report is six hours later on the same day. Inactivity
		// advances only at that poll, even when it was muted until resume.
		expected := &areaTenantFrame{logs: map[string][]*logspb.LogRecord{}}
		reportAt := reference.now.Add(f.now.Sub(reference.now).Truncate(6 * time.Hour))
		for _, row := range reference.logs[usage] {
			copy := proto.CloneOf(row)
			value := areaAttr(copy.GetAttributes(), "days_inactive")
			last, err := time.Parse(time.DateOnly, areaAttr(copy.GetAttributes(), "last_activity_date").GetStringValue())
			if err != nil || value.GetDoubleValue() != reference.now.Sub(last).Hours()/24 {
				t.Fatal("invalid baseline mailbox activity date or inactivity")
			}
			value.Value = &commonpb.AnyValue_DoubleValue{DoubleValue: reportAt.Sub(last).Hours() / 24}
			expected.logs[usage] = append(expected.logs[usage], copy)
		}
		f.wantCurrentInventory(t, expected, "exchange-config", []string{usage}, "graph")
	}
	const event = "m365.exchange_mailbox"
	logs := f.logs[event]
	if len(logs) != areaUsers {
		t.Errorf("Exchange at %s: got %d mailbox twins, want one current observation of %d", f.now, len(logs), areaUsers)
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

// wantAreaPolls checks the native health contract against the fixture's dispatches.
// A muted run updates latest health but never increments visible cumulative series.
// A resume sample or standing gauge refresh alone cannot complete a source poll.
func (f *areaTenantFrame) wantAreaPolls(t *testing.T, start time.Time, switched bool) {
	t.Helper()
	const interactive = "entra.signins.interactive"
	type poll struct {
		transport string
		interval  float64
		last      time.Time
		runs      int
	}
	minute := int(f.now.Sub(start) / time.Minute)
	want := map[string]poll{}
	add := func(names []string, transport string, seconds float64, due, muted []int) {
		if switched && slices.Contains(muted, minute) {
			return
		}
		p := poll{transport: transport, interval: seconds}
		for _, at := range due {
			if at > minute {
				break
			}
			p.last = start.Add(time.Duration(at) * time.Minute)
			if !switched || !slices.Contains(muted, at) {
				p.runs++
			}
		}
		for _, name := range names {
			want[name] = p
		}
	}
	entraDue, entraMuted := []int{0, 5, 10, 180, 185, 360, 365, 370, 420}, []int{5, 180, 362}
	add([]string{interactive, "entra.directory_audits", "entra.network_access_traffic"}, "graph", 300, entraDue, entraMuted)
	add([]string{"entra.provisioning"}, "graph", 900, []int{0, 180, 360, 420}, entraMuted)
	add([]string{"entra.signins.non_interactive.blob", "entra.signins.service_principal.blob",
		"entra.signins.managed_identity.blob", "entra.signins.microsoft_service_principal", "entra.graph_activity", "entra.graph_notifications"},
		"blob", 300, entraDue, entraMuted)
	exchangeMuted := []int{182, 360}
	add([]string{"m365.exchange_accepted_domains", "m365.exchange_dkim", "m365.exchange_audit_config",
		"m365.exchange_org_config", "m365.exchange_connectors", "m365.exchange_mailboxes",
		"m365.exchange_transport_rules", "m365.exchange_audit_bypass", "m365.exchange_connection_filter", "m365.exchange_outbound_spam", "m365.exchange_remote_domains"},
		"exchange_online", 3600, []int{0, 180, 360, 420}, exchangeMuted)
	add([]string{"m365.inbox_rules", "m365.mailbox_delegation"}, "exchange_online", 21600, []int{0, 360}, exchangeMuted)
	add([]string{"m365.mailbox_usage"}, "graph", 21600, []int{0, 360}, exchangeMuted)

	const (
		availability = "graph2otel.collector.availability"
		watermark    = "graph2otel.collector.watermark_timestamp"
		duration     = "io.m7kni.exporter.collector.duration"
		outcomes     = "graph2otel.collection.outcomes"
	)
	gauges := map[string]func(poll) float64{
		"graph2otel.collector.expected_interval":             func(p poll) float64 { return p.interval },
		availability:                                         func(poll) float64 { return 1 },
		"graph2otel.collection.budget":                       func(p poll) float64 { return 1 / p.interval },
		"graph2otel.collection.staleness":                    func(poll) float64 { return 0 },
		"graph2otel.collection.success":                      func(poll) float64 { return 1 },
		"graph2otel.collection.last_timestamp":               func(p poll) float64 { return float64(p.last.Unix()) },
		"io.m7kni.exporter.collector.last_success.timestamp": func(p poll) float64 { return float64(p.last.Unix()) },
	}
	for name := range f.metrics {
		if strings.HasPrefix(name, "graph2otel.collection.") || strings.HasPrefix(name, "graph2otel.collector.") || strings.HasPrefix(name, "io.m7kni.exporter.collector.") {
			if gauges[name] == nil && name != duration && name != outcomes && name != watermark {
				t.Fatalf("collector invented %s", name)
			}
		}
	}
	identity := func(attrs []*commonpb.KeyValue, stamp uint64) string {
		t.Helper()
		name := areaAttr(attrs, "io.m7kni.exporter.collector.name").GetStringValue()
		if _, ok := want[name]; !ok || areaAttr(attrs, "tenant_id").GetStringValue() != f.id || stamp != uint64(f.now.UnixNano()) || areaAttr(attrs, runner.BlueprintLabel) != nil {
			t.Fatalf("%s at %s: unexpected or paused collector point %v at %d", f.id, f.now, attrs, stamp)
		}
		return name
	}
	for instrument, value := range gauges {
		seen := map[string]bool{}
		for _, point := range f.metrics[instrument].GetGauge().GetDataPoints() {
			attrs := point.GetAttributes()
			name := identity(attrs, point.GetTimeUnixNano())
			p := want[name]
			if seen[name] || point.GetAsDouble() != value(p) || point.GetStartTimeUnixNano() != 0 {
				t.Fatalf("%s at %s: unexpected %s point %v", f.id, f.now, instrument, point)
			}
			seen[name] = true
			if instrument == availability {
				state, reason := areaAttr(attrs, "state").GetStringValue(), areaAttr(attrs, "reason").GetStringValue()
				healthy := state == "healthy" && reason == "success"
				empty := state == "healthy_empty" && reason == "empty" && strings.HasPrefix(name, "entra.")
				if (!healthy && !empty) || areaAttr(attrs, "collector.transport").GetStringValue() != p.transport {
					t.Fatalf("unexpected availability %v", point)
				}
			}
		}
		if len(seen) != len(want) {
			t.Fatalf("%s at %s: incomplete %s roster %v", f.id, f.now, instrument, seen)
		}
	}
	const cumulative = metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	sum, hist := f.metrics[outcomes].GetSum(), f.metrics[duration].GetHistogram()
	if !sum.GetIsMonotonic() || sum.GetAggregationTemporality() != cumulative || hist.GetAggregationTemporality() != cumulative {
		t.Fatal("missing cumulative collector outcomes or duration")
	}
	totals := map[string]float64{}
	seenResult := map[[2]string]bool{}
	for _, point := range sum.GetDataPoints() {
		attrs := point.GetAttributes()
		name := identity(attrs, point.GetTimeUnixNano())
		result := areaAttr(attrs, "result").GetStringValue()
		key := [2]string{name, result}
		if seenResult[key] || (result != "success" && (result != "empty" || !strings.HasPrefix(name, "entra."))) ||
			areaAttr(attrs, "ingest_transport").GetStringValue() != want[name].transport || point.GetStartTimeUnixNano() != uint64(start.UnixNano()) ||
			point.GetAsDouble() <= 0 || math.Trunc(point.GetAsDouble()) != point.GetAsDouble() {
			t.Fatalf("invalid poll outcome %v", point)
		}
		seenResult[key] = true
		totals[name] += point.GetAsDouble()
	}
	for _, point := range hist.GetDataPoints() {
		name := identity(point.GetAttributes(), point.GetTimeUnixNano())
		runs := want[name].runs
		if point.GetStartTimeUnixNano() != uint64(start.UnixNano()) || point.GetCount() != uint64(runs) ||
			point.GetSum() != float64(runs) || totals[name] != float64(runs) || areaAttr(point.GetAttributes(), "error.type") != nil {
			t.Fatalf("%s at %s: want %d runs, got %g outcomes and duration %v", name, f.now, runs, totals[name], point)
		}
		delete(totals, name)
	}
	if len(totals) != 0 || len(hist.GetDataPoints()) != len(want) {
		t.Fatalf("missing duration or outcomes at %s: %v", f.now, totals)
	}

	cursor := f.metrics[watermark]
	_, active := want[interactive]
	if !active {
		if cursor != nil {
			t.Fatal("paused Entra collector still exported a watermark")
		}
		return
	}
	points := cursor.GetGauge().GetDataPoints()
	sources := map[string]string{
		interactive: "entra.signin", "entra.directory_audits": "entra.directory_audit",
		"entra.network_access_traffic": "entra.network_access_traffic", "entra.provisioning": "entra.provisioning",
	}
	for _, point := range points {
		name := identity(point.GetAttributes(), point.GetTimeUnixNano())
		event, ok := sources[name]
		if !ok || point.GetStartTimeUnixNano() != 0 {
			t.Fatalf("unexpected or duplicate watermark at %s: %v", f.now, point)
		}
		delete(sources, name)
		// Graph scans trail the poll by 15m. Apply the separate 15m safety
		// lag to the newest event or, for an empty scan, the window end.
		p := want[name]
		end := p.last.Add(-15 * time.Minute)
		interval := time.Duration(p.interval) * time.Second
		got := point.GetAsDouble()
		if got < float64(end.Add(-15*time.Minute-interval).Unix()) || got > float64(end.Add(-15*time.Minute).Unix()) {
			t.Fatalf("%s cursor %g outside last window at %s", name, got, p.last)
		}
		if !f.now.Equal(p.last) {
			continue
		}
		var newest time.Time
		for _, row := range f.logs[event] {
			at := time.Unix(0, int64(row.GetTimeUnixNano()))
			if areaAttr(row.GetAttributes(), "ingest_transport").GetStringValue() == "graph" && !at.After(end) && at.After(newest) {
				newest = at
			}
		}
		if newest.IsZero() {
			newest = end
		}
		if got != float64(newest.Add(-15*time.Minute).Unix()) {
			t.Fatalf("%s cursor %g disagrees with source time %s", name, got, newest)
		}
	}
	if len(sources) != 0 {
		t.Fatalf("missing Graph watermarks at %s: %v", f.now, sources)
	}
}
