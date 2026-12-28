// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/ha"
	"github.com/rknightion/synthkit/internal/pushstatus"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const graphAreaExchangeDecl = "    exchange_config: {enabled: true}\n"

const graphAreasAll = `    voice:
      numbers: [{site: office, slot: 1, route: calling_plan, app: service}]
      queues: [{key: service, name: Service, site: office}]
    entra_signin: {enabled: true}
    exchange_config: {enabled: true}
    m365_teams: {enabled: true}
    teams_phone: {enabled: true}
    teams_calls: {enabled: true}
    teams_call_metrics: {enabled: true}
    teams_pstn: {enabled: true}
    teams_voiceapps: {enabled: true}
    teams_network: {enabled: true}
    entra_risk: {enabled: true}
    selfobs_collectors: {enabled: true}
    selfobs_exporter: {enabled: true}
`

func TestGraph2otelAreaRegistry(t *testing.T) {
	reg := Catalog()
	r := New(Sinks{}, reg, Options{})
	if err := r.AddBlueprint(loadGraph2otelCase(t, reg, "area-a", "", `    tenant:
      domain: example.org
      user_count: 4
      sites: [{name: office, country: GB, time_zone: UTC, phone_count: 2}]
`+graphAreasAll)); err != nil {
		t.Fatal(err)
	}
	if err := r.AddBlueprint(loadGraph2otelCase(t, reg, "area-b", "bbbbbbbb-bbbb-8bbb-abbb-bbbbbbbbbbbb", `    exchange_config: {enabled: true}
    entra_signin: {enabled: false}
    exchange_trace: {enabled: true}
    m365_health: {enabled: true}
`)); err != nil {
		t.Fatal(err)
	}
	runtime, ok := any(r).(control.Graph2otelAreaRuntime)
	if !ok {
		t.Fatal("runner does not expose runtime control for its built Graph2otel families")
	}
	var want []control.Graph2otelAreaStatus
	for _, area := range []string{"entra-signin", "exchange-config", "m365-teams", "teams-calls-voice", "teams-phone"} {
		want = append(want, control.Graph2otelAreaStatus{Blueprint: "area-a", Area: area, RequestedEnabled: true, EffectiveEnabled: true})
	}
	want = append(want, control.Graph2otelAreaStatus{Blueprint: "area-b", Area: "exchange-config", RequestedEnabled: true, EffectiveEnabled: true})
	if got := runtime.Graph2otelAreas(); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want exact built pairs %v", got, want)
	}
	for _, area := range []string{"entra-risk", "selfobs-collectors", "selfobs-exporter", "teams-network", "teams-calls", "teams-call-metrics", "teams-pstn", "teams-voiceapps", "teams", "*", " entra-signin"} {
		if _, err := runtime.SetGraph2otelArea(t.Context(), "area-a", area, false); !errors.Is(err, control.ErrGraph2otelUnsupportedArea) {
			t.Fatalf("%q: got %v, want unsupported area", area, err)
		}
	}
	for _, area := range []string{"entra-signin", "teams-calls-voice"} {
		if _, err := runtime.SetGraph2otelArea(t.Context(), "area-b", area, true); !errors.Is(err, control.ErrGraph2otelUnsupportedArea) {
			t.Fatalf("unbuilt %q: got %v, want unsupported area", area, err)
		}
	}
	if _, err := runtime.SetGraph2otelArea(t.Context(), "area-*", "entra-signin", false); !errors.Is(err, control.ErrGraph2otelBlueprintNotLoaded) {
		t.Fatalf("inexact blueprint: got %v, want not loaded", err)
	}
}

func TestGraph2otelAreaAmbiguousBinding(t *testing.T) {
	reg := Catalog()
	r := New(Sinks{}, reg, Options{})
	res := loadGraph2otelCase(t, reg, "area-ambiguous", "", graphAreaExchangeDecl)
	// The loader emits one Graph2otel binding today. Exercise fail-closed lookup
	// if a future fanout or a caller-supplied resolved set yields two owners.
	second := res.Constructs[0]
	second.Name = "second-exporter"
	res.Constructs = append(res.Constructs, second)
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SetGraph2otelArea(t.Context(), res.Name, "exchange-config", false); !errors.Is(err, control.ErrGraph2otelUnsupportedArea) {
		t.Fatalf("ambiguous pair was not refused: %v", err)
	}
	if got := r.Graph2otelAreas(); len(got) != 0 {
		t.Fatalf("ambiguous pair published in discovery: %v", got)
	}
}

func TestGraph2otelAreaTickAdmission(t *testing.T) {
	const tenantA, tenantB = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa", "bbbbbbbb-bbbb-8bbb-abbb-bbbbbbbbbbbb"
	metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
	metrics.Capture, logs.Capture = true, true
	reg := Catalog()
	r := New(Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	for _, res := range []*blueprint.Resolved{
		loadGraph2otelCase(t, reg, "area-a", tenantA, graphAreaExchangeDecl+"    selfobs_collectors: {enabled: true}\n"),
		loadGraph2otelCase(t, reg, "area-b", tenantB, graphAreaExchangeDecl),
	} {
		if err := r.AddBlueprint(res); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	admitted, proceed := make(chan struct{}), make(chan struct{})
	first := true
	r.SetTickObserver(func(ctx context.Context, bp, kind, name string, tick func(context.Context) error) error {
		if first && bp == "area-a" {
			first = false
			close(admitted)
			select {
			case <-proceed:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return tick(ctx)
	})
	at := time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)
	set := func(bp string, on bool, effective, pending bool) {
		t.Helper()
		want := control.Graph2otelAreaStatus{Blueprint: bp, Area: "exchange-config", RequestedEnabled: on, EffectiveEnabled: effective, Pending: pending}
		if got, err := r.SetGraph2otelArea(ctx, bp, want.Area, on); err != nil || got != want {
			t.Fatalf("set: got %+v (%v), want %+v", got, err, want)
		}
	}
	manifest := r.DeliveryManifest()
	done := make(chan error, 1)
	go func() {
		defer close(done)
		done <- r.RunOnce(ctx, at)
	}()
	defer func() {
		cancel()
		// Join the producer on every exit; close(done) lets the success path also receive.
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("producer did not exit")
		}
	}()
	select {
	case <-admitted:
	case <-ctx.Done():
		t.Fatal("first exporter was never admitted")
	}
	set("area-a", false, true, true)
	set("area-a", false, true, true)
	if got := r.Graph2otelAreas()[0]; got.RequestedEnabled || !got.EffectiveEnabled || !got.Pending {
		t.Fatalf("read while observer is held: %+v", got)
	}
	if got := r.DeliveryManifest().Fingerprint; got != manifest.Fingerprint {
		t.Fatal("request changed manifest before admission")
	}
	close(proceed)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// The old tick still produces a complete Exchange observation for both tenants.
	lastRead := 0
	capture := func(wantA, wantB bool) {
		t.Helper()
		frames := metrics.Captured()
		seen := map[string]bool{}
		for _, frame := range frames[lastRead:] {
			for _, m := range frame.Metrics {
				if m.Name == "m365.exchange.accepted_domains" {
					for _, p := range m.Numbers {
						seen[p.Attrs["tenant_id"].(string)] = true
					}
				}
			}
		}
		lastRead = len(frames)
		if seen[tenantA] != wantA || seen[tenantB] != wantB {
			t.Fatalf("Exchange observation: got tenants %v, want A=%t B=%t", seen, wantA, wantB)
		}
	}
	run := func(step time.Duration, wantA, wantB bool) {
		t.Helper()
		if err := r.RunOnce(ctx, at.Add(step)); err != nil {
			t.Fatal(err)
		}
		capture(wantA, wantB)
	}
	capture(true, true)
	hourly := []string{"m365.exchange_accepted_domain", "m365.exchange_dkim_config", "m365.exchange_audit_config", "m365.exchange_org_config", "m365.exchange_connector", "m365.exchange_mailbox",
		"m365.exchange_audit_bypass", "m365.exchange_connection_filter_policy", "m365.exchange_outbound_spam_policy",
		"m365.exchange_remote_domain", "m365.exchange_transport_rule",
	}
	reports := []string{"m365.inbox_rule", "m365.mailbox_delegation", "m365.mailbox_usage"}
	lastLog := 0
	readInventory := func(when time.Time, startupAllowed bool) map[string][]otlp.LogRecord {
		t.Helper()
		frames := logs.Captured()
		rows := map[string][]otlp.LogRecord{}
		for _, frame := range frames[lastLog:] {
			for _, row := range frame.Records {
				if startupAllowed && row.EventName == "graph2otel.startup" {
					continue
				}
				tenant, _ := row.Attrs["tenant_id"].(string)
				route := "exchange_online"
				if row.EventName == "m365.mailbox_usage" {
					route = "graph"
				}
				if (tenant != tenantA && tenant != tenantB) || row.Attrs["ingest_transport"] != route ||
					(!slices.Contains(hourly, row.EventName) && !slices.Contains(reports, row.EventName)) ||
					!row.Time.IsZero() || !row.ObservedTime.Equal(when) {
					t.Fatalf("unexpected inventory at %s: %s tenant=%q source=%s observed=%s", when, row.EventName, tenant, row.Time, row.ObservedTime)
				}
				row.ObservedTime = time.Time{}
				rows[tenant] = append(rows[tenant], row)
			}
		}
		lastLog = len(frames)
		return rows
	}
	initialInventory := readInventory(at, true)
	for _, tenant := range []string{tenantA, tenantB} {
		for _, event := range slices.Concat(hourly, reports) {
			if !slices.ContainsFunc(initialInventory[tenant], func(row otlp.LogRecord) bool { return row.EventName == event }) {
				t.Fatalf("baseline is missing %s for %s", event, tenant)
			}
		}
	}
	assertInventory := func(step time.Duration, tenants ...string) {
		t.Helper()
		want := map[string][]otlp.LogRecord{}
		for _, tenant := range tenants {
			// A resume repeats the full snapshot. The next scheduled hour
			// refreshes only the configuration, leaving six-hour reports alone.
			for _, row := range initialInventory[tenant] {
				if step != time.Hour || slices.Contains(hourly, row.EventName) {
					want[tenant] = append(want[tenant], row)
				}
			}
		}
		got := readInventory(at.Add(step), false)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("inventory at +%v does not match the exact initial census for %v: got %d A and %d B rows", step, tenants, len(got[tenantA]), len(got[tenantB]))
		}
	}
	if err := r.MasterTick(ctx, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if got := r.Graph2otelAreas()[0]; !got.Pending || !got.EffectiveEnabled {
		t.Fatalf("master tick latched the pause: %+v", got)
	}
	run(time.Minute, false, true)
	set("area-a", false, false, false)
	if !slices.ContainsFunc(r.DeliveryManifest().Lanes, func(l ManifestLane) bool {
		return l.Sink == "otlpmetrics" && l.State == LaneExpected
	}) {
		t.Fatal("an active tenant must keep the native metric lane expected")
	}
	if r.DeliveryManifest().Fingerprint == manifest.Fingerprint {
		t.Fatal("admitted pause did not change intent fingerprint")
	}
	set("area-b", false, true, true)
	run(2*time.Minute, false, false)
	lanes := r.DeliveryManifest().Lanes
	if i := slices.IndexFunc(lanes, func(l ManifestLane) bool { return l.Sink == "otlplogs" }); i < 0 || lanes[i].State != LaneDisabled {
		t.Fatalf("startup-only log lane should still be declared, but disabled: %+v", lanes)
	}
	assertInventory(2 * time.Minute)
	set("area-a", true, false, true)
	run(3*time.Minute, true, false)
	assertInventory(3*time.Minute, tenantA)
	set("area-b", true, false, true)
	run(4*time.Minute, true, true)
	assertInventory(4*time.Minute, tenantB)
	set("area-a", false, true, true)
	set("area-a", true, true, false)
	run(5*time.Minute, true, true)
	assertInventory(5 * time.Minute)
	run(59*time.Minute, true, true)
	assertInventory(59 * time.Minute)
	run(time.Hour, true, true)
	assertInventory(time.Hour, tenantA, tenantB)
	if r.DeliveryManifest().Fingerprint != manifest.Fingerprint {
		t.Fatal("resume or coalesced off/on changed all-on fingerprint")
	}
}

func TestGraph2otelAreaCollectorMetricsIntent(t *testing.T) {
	for _, tc := range []struct {
		name      string
		extra     string
		paused    LaneState
		collector string
		offMetric []string
	}{
		{name: "tenant only", paused: LaneDisabled},
		{name: "process writer", extra: "    selfobs_exporter: {enabled: true}\n", paused: LaneExpected,
			offMetric: []string{"graph2otel.build_info", "graph2otel.otlp.delivery.degraded",
				"graph2otel.otlp.delivery.export_attempts", "graph2otel.otlp.delivery.export_failures", "graph2otel.otlp.delivery.export_successes",
				"graph2otel.otlp.delivery.force_flush_failures", "graph2otel.otlp.delivery.shutdown_failures", "graph2otel.otlp.logs.dropped_records",
				"graph2otel.series.active", "graph2otel.series.total"}},
		{name: "log-only sibling", extra: "    teams_calls: {enabled: true}\n", paused: LaneExpected,
			collector: "teams.call_records"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const name = "area-exchange"
			metrics := otlp.NewMetrics("", "", "", true)
			metrics.Capture = true
			reg := Catalog()
			r := New(Sinks{OTLPMetrics: metrics}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				r.DrainQueues(ctx)
			})
			res := loadGraph2otelCase(t, reg, name, "", graphAreaExchangeDecl+"    selfobs_collectors: {enabled: true}\n"+tc.extra)
			if err := r.AddBlueprint(res); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			at := time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)
			ps := pushstatus.NewStore()
			assertIntent := func(want LaneState) {
				t.Helper()
				lanes := r.DeliveryManifest().Lanes
				i := slices.IndexFunc(lanes, func(l ManifestLane) bool { return l.Sink == "otlpmetrics" })
				if i < 0 || lanes[i].State != want {
					t.Errorf("metric manifest lane: got %+v, want %s", lanes, want)
				}
				_, required, _ := r.ReadinessDelivery(ps, false, time.Second)
				if slices.Contains(required, "otlpmetrics") != (want == LaneExpected) {
					t.Errorf("metric readiness requirement: got %v for manifest state %s", required, want)
				}
			}
			seenFrames := 0
			run := func() []otlp.MetricResource {
				t.Helper()
				if err := r.RunOnce(ctx, at); err != nil {
					t.Fatal(err)
				}
				at = at.Add(time.Minute)
				frames := metrics.Captured()
				out := frames[seenFrames:]
				seenFrames = len(frames)
				return out
			}
			assertExchange := func(frames []otlp.MetricResource) {
				t.Helper()
				seen := map[string]bool{}
				for _, frame := range frames {
					for _, m := range frame.Metrics {
						seen[m.Name] = len(m.Numbers) > 0
					}
				}
				for _, name := range []string{"m365.exchange.accepted_domains", "graph2otel.collector.availability", "graph2otel.collector.expected_interval"} {
					if !seen[name] {
						t.Errorf("active Exchange tick omitted %s", name)
					}
				}
			}
			set := func(on bool) {
				t.Helper()
				if _, err := r.SetGraph2otelArea(ctx, name, "exchange-config", on); err != nil {
					t.Fatal(err)
				}
			}
			assertIntent(LaneExpected)
			assertExchange(run())
			set(false)
			assertIntent(LaneExpected)
			frames := run()
			if tc.paused == LaneDisabled && len(frames) != 0 {
				t.Errorf("fully paused tenant sent %d native metric resources, want none", len(frames))
			}
			var names []string
			for _, frame := range frames {
				for _, m := range frame.Metrics {
					names = append(names, m.Name)
					if tc.collector == "" {
						// A paused tenant still reports process health from the previous write.
						if m.Name == "graph2otel.series.active" {
							want := map[string]float64{"graph2otel.build_info": 1, "graph2otel.otlp.delivery.degraded": 2,
								"graph2otel.otlp.delivery.export_attempts": 2, "graph2otel.otlp.delivery.export_successes": 2,
								"graph2otel.otlp.delivery.export_failures": 2, "graph2otel.otlp.delivery.force_flush_failures": 2,
								"graph2otel.otlp.delivery.shutdown_failures": 2, "graph2otel.otlp.logs.dropped_records": 1}
							for _, p := range m.Numbers {
								name, _ := p.Attrs["metric.name"].(string)
								if len(p.Attrs) != 1 || want[name] != p.Value || p.Value == 0 {
									t.Errorf("unexpected paused series: %+v", p)
								}
								delete(want, name)
							}
							if len(want) != 0 {
								t.Errorf("missing paused series %v", want)
							}
							continue
						}
						want := map[string]float64{"metrics": 0, "logs": 0}
						switch m.Name {
						case "graph2otel.build_info":
							want = map[string]float64{"": 1}
						case "graph2otel.series.total":
							want = map[string]float64{"": 14}
						case "graph2otel.otlp.logs.dropped_records":
							want = map[string]float64{"": 0}
						case "graph2otel.otlp.delivery.export_attempts", "graph2otel.otlp.delivery.export_successes":
							want["metrics"] = 1
						}
						for _, p := range m.Numbers {
							signal, _ := p.Attrs["signal"].(string)
							if value, ok := want[signal]; !ok || p.Value != value || p.Attrs["tenant_id"] != nil || p.Attrs["io.m7kni.exporter.collector.name"] != nil {
								t.Errorf("unexpected paused Exchange process metric %s: %+v", m.Name, p)
							}
							delete(want, signal)
						}
						if len(want) != 0 {
							t.Errorf("paused %s: missing points %+v", m.Name, want)
						}
					} else {
						for _, point := range m.Numbers {
							if point.Attrs["io.m7kni.exporter.collector.name"] != tc.collector {
								t.Errorf("paused Exchange metric %s: collector = %v, want %s", m.Name, point.Attrs["io.m7kni.exporter.collector.name"], tc.collector)
							}
						}
					}
				}
			}
			slices.Sort(names)
			if tc.collector == "" {
				if !slices.Equal(names, tc.offMetric) {
					t.Errorf("paused Exchange native metric names = %v, want %v", names, tc.offMetric)
				}
			} else if !slices.Contains(names, "graph2otel.collector.availability") || !slices.Contains(names, "graph2otel.collector.expected_interval") {
				t.Errorf("active log-only sibling lost its collector metrics: %v", names)
			}
			assertIntent(tc.paused)
			set(true)
			assertIntent(tc.paused)
			assertExchange(run())
			assertIntent(LaneExpected)
		})
	}
}

func TestGraph2otelAreaAuthorityAndReplacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	gate := ha.NewGate()
	t.Cleanup(gate.Revoke)
	r := New(Sinks{}, Catalog(), Options{Gate: gate, DryRun: true})
	const name, area = "example/area-a", "exchange-config"
	lb := control.LiveBlueprint{Name: name, Namespace: "example", YAML: strings.Replace(graph2otelDecl, "graph-smoke", "area-a", 1) + graphAreaExchangeDecl}
	apply := func() {
		t.Helper()
		if err := r.ApplyLiveBlueprint(lb, nil); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	check := func(requested, effective, pending bool, blocked string) {
		t.Helper()
		want := []control.Graph2otelAreaStatus{{Blueprint: name, Area: area, RequestedEnabled: requested, EffectiveEnabled: effective, Pending: pending, BlockedBy: blocked}}
		if got := r.Graph2otelAreas(); !reflect.DeepEqual(got, want) {
			t.Fatalf("status: got %+v, want %+v", got, want)
		}
	}
	set := func(ctx context.Context, enabled bool, want error) {
		t.Helper()
		if _, err := r.SetGraph2otelArea(ctx, name, area, enabled); !errors.Is(err, want) {
			t.Fatalf("set: got %v, want %v", err, want)
		}
	}
	check(true, false, false, "not_leader")
	set(ctx, false, ha.ErrNotLeader)
	if err := gate.Activate(ctx, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	key := control.ConstructKey(name, "graph2otel", "graph2otel")
	st := control.State{DisabledBlueprints: []string{name}, DisabledKinds: []string{"graph2otel"}, DisabledConstructs: []string{key}}
	r.ApplyControl(st)
	// Model the existing outer HA admission around the runner's short write.
	if err := gate.Do(ctx, ha.Mutation, func(ctx context.Context) error {
		_, err := r.SetGraph2otelArea(ctx, name, area, false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)
	cycle := func() {
		t.Helper()
		at = at.Add(time.Minute)
		if err := r.RunOnce(ctx, at); err != nil {
			t.Fatal(err)
		}
	}
	cycle()
	check(false, false, true, "blueprint_disabled")
	st.DisabledBlueprints = nil
	r.ApplyControl(st)
	cycle()
	check(false, false, true, "kind_disabled")
	st.DisabledKinds = nil
	r.ApplyControl(st)
	cycle()
	check(false, false, true, "construct_disabled")
	r.ApplyControl(control.State{})
	check(false, true, true, "")
	cycle()
	check(false, false, false, "")
	r.ApplyControl(control.State{})
	check(false, false, false, "")
	cancelled, stop := context.WithCancel(ctx)
	stop()
	set(cancelled, true, context.Canceled)
	check(false, false, false, "")
	if err := r.RemoveLiveBlueprint(name, false, nil); err != nil {
		t.Fatal(err)
	}
	set(ctx, true, control.ErrGraph2otelBlueprintNotLoaded)
	if got := r.Graph2otelAreas(); len(got) != 0 {
		t.Fatalf("removed pair still present: %v", got)
	}
	apply()
	check(true, true, false, "")
	gate.Quiesce()
	if gate.Role() != ha.RoleLeader {
		t.Fatal("expected quiescent gate still to present as leader")
	}
	set(ctx, false, ha.ErrNotLeader)
	check(true, true, false, "")
	gate.Revoke()
	check(true, false, false, "not_leader")
}

// Observe the runner-to-exporter boundary without replacing preparation or any
// family. The leaves need not already implement all off-grid resume observations.
type graphAreaDispatchRecorder struct {
	core.Construct
	graph2otelAreaExporter
	dispatches *[]common.AreaSelection
}

func (x graphAreaDispatchRecorder) TickWithAreas(ctx context.Context, at time.Time, world *core.World, selection common.AreaSelection) error {
	*x.dispatches = append(*x.dispatches, selection)
	return x.graph2otelAreaExporter.TickWithAreas(ctx, at, world, selection)
}

func TestGraph2otelAreaDispatchEdges(t *testing.T) {
	var dispatches []common.AreaSelection
	original, _ := Catalog().Construct("graph2otel")
	reg := core.NewRegistry()
	build := original.Build
	original.Build = func(cfg any, fx *fixture.Set) (core.Construct, error) {
		x, err := build(cfg, fx)
		if err != nil {
			return nil, err
		}
		return graphAreaDispatchRecorder{x, x.(graph2otelAreaExporter), &dispatches}, nil
	}
	reg.RegisterConstruct(original)
	r := New(Sinks{}, reg, Options{DryRun: true})
	const name = "example/area-a"
	lb := control.LiveBlueprint{Name: name, Namespace: "example", YAML: strings.Replace(graph2otelDecl, "graph-smoke", "area-a", 1) +
		graphAreaExchangeDecl + "    teams_call_metrics: {enabled: true}\n"}
	apply := func() {
		t.Helper()
		if err := r.ApplyLiveBlueprint(lb, nil); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	at := time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)
	run := func(want ...common.AreaSelection) {
		t.Helper()
		if err := r.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Minute)
		if !slices.EqualFunc(dispatches, want, func(a, b common.AreaSelection) bool {
			return slices.Equal(a.Muted, b.Muted) && slices.Equal(a.Resumed, b.Resumed)
		}) {
			t.Fatalf("dispatch = %+v, want %+v", dispatches, want)
		}
		dispatches = nil
	}
	set := func(area common.Area, enabled bool, pending bool) {
		t.Helper()
		row, err := r.SetGraph2otelArea(t.Context(), name, string(area), enabled)
		if err != nil || row.Pending != pending {
			t.Fatalf("request %s=%t: got %+v (%v), want pending=%t", area, enabled, row, err, pending)
		}
	}
	const exchange, calls common.Area = "exchange-config", "teams-calls-voice"
	set(calls, false, true)
	set(calls, false, true)
	run(common.AreaSelection{Muted: []common.Area{calls}})
	set(calls, true, true)
	set(exchange, false, true)
	r.ApplyControl(control.State{DisabledBlueprints: []string{name}})
	run() // Both requests remain pending while there is no eligible dispatch.
	set(calls, true, true)
	r.ApplyControl(control.State{})
	run(common.AreaSelection{Muted: []common.Area{exchange}, Resumed: []common.Area{calls}})
	set(calls, true, false)
	set(calls, false, true)
	set(calls, true, false)
	run(common.AreaSelection{Muted: []common.Area{exchange}})
	set(exchange, true, true)
	if err := r.RemoveLiveBlueprint(name, false, nil); err != nil {
		t.Fatal(err)
	}
	apply()
	run(common.AreaSelection{}) // Replacement inherits neither a mute nor a pending resume.
}

type graphAreaLogSink func(context.Context, []otlp.LogResource) error

func (w graphAreaLogSink) Write(ctx context.Context, batch []otlp.LogResource) error {
	return w(ctx, batch)
}

func TestGraph2otelAreaPreservesScheduledNetworkWitness(t *testing.T) {
	var witnesses, exchange atomic.Int32
	sink := graphAreaLogSink(func(_ context.Context, batch []otlp.LogResource) error {
		witness := false
		for _, resource := range batch {
			for _, record := range resource.Records {
				witness = witness || record.EventName == "teams.ip_phone_policy"
				if record.EventName == "m365.exchange_accepted_domain" {
					exchange.Add(1)
				}
			}
		}
		if witness && witnesses.Add(1) == 1 {
			return errors.New("test policy receipt failed")
		}
		return nil
	})
	reg := Catalog()
	r := New(Sinks{OTLPLogs: sink}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	const name = "area-network"
	res := loadGraph2otelCase(t, reg, name, "", graphAreaExchangeDecl+"    teams_network: {enabled: true}\n")
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	start := time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)
	set := func(on bool) {
		t.Helper()
		if _, err := r.SetGraph2otelArea(ctx, name, "exchange-config", on); err != nil {
			t.Fatal(err)
		}
	}
	ps := pushstatus.NewStore()
	assertReadiness := func(want pushstatus.LaneState) {
		t.Helper()
		_, required, statuses := r.ReadinessDelivery(ps, false, time.Second)
		if !slices.Contains(required, "otlplogs") || len(statuses) != 1 || statuses[0].State != want {
			t.Fatalf("native readiness: required=%v statuses=%+v, want %s", required, statuses, want)
		}
	}
	set(false)
	if err := r.RunOnce(ctx, start); err == nil || witnesses.Load() != 1 || exchange.Load() != 0 {
		t.Fatalf("initial failed witness: network=%d exchange=%d error=%v", witnesses.Load(), exchange.Load(), err)
	}
	assertReadiness(pushstatus.LaneError)
	set(true)
	if err := r.RunOnce(ctx, start.Add(time.Minute)); err != nil || witnesses.Load() != 1 || exchange.Load() == 0 {
		t.Fatalf("unmarked sibling success: network=%d exchange=%d error=%v", witnesses.Load(), exchange.Load(), err)
	}
	assertReadiness(pushstatus.LaneError)
	set(false)
	if err := r.RunOnce(ctx, start.Add(time.Hour)); err != nil || witnesses.Load() != 2 {
		t.Fatalf("next genuine hourly witness: network=%d error=%v", witnesses.Load(), err)
	}
	assertReadiness(pushstatus.LaneSuccess)
}
