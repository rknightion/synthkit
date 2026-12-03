// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"errors"
	"hash/fnv"
	"net/http"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/pushstatus"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const legacyB1Kind = "example_legacy_native_logs"

type b1LegacyLogs struct {
	pod   string
	quiet bool
}

func (*b1LegacyLogs) Kind() string                { return legacyB1Kind }
func (*b1LegacyLogs) Interval() time.Duration     { return time.Minute }
func (*b1LegacyLogs) Signals() []core.SignalClass { return []core.SignalClass{core.OTLPLogs} }
func (l *b1LegacyLogs) Tick(ctx context.Context, now time.Time, w *core.World) error {
	if l.quiet {
		return nil
	}
	return w.OTLPLogs.Write(ctx, []otlp.LogResource{{
		Attrs:   map[string]any{"k8s.pod.name": l.pod},
		Records: []otlp.LogRecord{{EventName: b1Other, Body: "legacy event", Time: now}},
	}})
}

func (h *b1Harness) addLegacy(t *testing.T, l *b1LegacyLogs) {
	t.Helper()
	h.reg.RegisterConstruct(core.ConstructReg{
		Kind: legacyB1Kind, Scope: core.ScopeSubstrate, NewConfig: func() any { return &struct{}{} },
		Build: func(any, *fixture.Set) (core.Construct, error) { return l, nil },
	})
	if err := h.r.AddBlueprint(&blueprint.Resolved{Name: "example-legacy-native-logs", Constructs: []blueprint.ConstructInstance{{Kind: legacyB1Kind, Name: "legacy"}}}); err != nil {
		t.Fatal(err)
	}
}

func (h *b1Harness) wantNativeManifest(t *testing.T, period time.Duration) {
	t.Helper()
	for _, lane := range h.r.DeliveryManifest().Lanes {
		if lane.Sink == "otlplogs" {
			if lane.State != runner.LaneExpected || lane.Freshness != runner.FreshnessScheduled || lane.EmissionInterval != period || lane.FreshAfter != period+b1Allowance {
				t.Errorf("native log manifest = %+v, want scheduled at %v plus allowance", lane, period)
			}
			return
		}
	}
	t.Error("no native log manifest lane")
}

func TestB1DeliveryReadinessMixedQueue(t *testing.T) {
	for _, arm := range []struct{ name, pod string }{{"same_shard", ""}, {"different_shard", "a"}} {
		t.Run(arm.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// Graph2otel has no pod or blueprint hash inputs. An odd byte in
				// pod.name flips the FNV parity, placing legacy work in shard 2 of 2.
				h := newB1HarnessWith(t, runner.Options{SendDeadline: b1Allowance, SendShards: 2, SendBatchMax: 1})
				legacy := &b1LegacyLogs{pod: arm.pod}
				h.addLegacy(t, legacy)
				h.wantNativeManifest(t, time.Minute)
				h.runAt(t, 0)
				h.want(t, "whole policy and legacy writes complete")
				legacy.quiet = true
				h.runAt(t, time.Minute)
				h.at(time.Minute + b1Allowance)
				h.want(t, "legacy has its original exact 65s allowance")
				h.at(time.Minute + b1Allowance + time.Millisecond)
				h.want(t, "separate legacy producer still goes stale", control.ReadinessDeliveryStale)
				h.runAt(t, time.Hour)
				h.want(t, "a genuine B1 hourly write does not refresh legacy", control.ReadinessDeliveryStale)
				h.r.ApplyControl(control.State{VolumeMultiplier: 1, DisabledBlueprints: []string{h.stock.Name}})
				h.want(t, "disabling B1 does not lend its old success to legacy", control.ReadinessDeliveryStale)
				h.r.ApplyControl(control.State{VolumeMultiplier: 1})

				legacy.quiet = false
				h.respondLogs = func(_ context.Context, w *b1Wire) (int, string, error) {
					if w.includesLog(b1Witness) {
						return http.StatusBadRequest, "", nil
					}
					return http.StatusOK, "", nil
				}
				h.at(2 * time.Hour)
				if err := h.r.RunOnce(t.Context(), b1ModelStart.Add(2*time.Hour)); err == nil {
					t.Fatal("real policy rejection did not fail Flush")
				}
				h.want(t, "policy rejection is current", control.ReadinessDeliveryError)
				h.respondLogs = nil
				h.runAt(t, 2*time.Hour+time.Minute)
				if n, _ := h.logStats(b1Other); n != 3 {
					t.Fatalf("expected a newer legacy-only queued success, observed %d legacy records", n)
				}
				if q := h.logQueue(t); q.DroppedItems == 0 || q.CurrentLoss != (arm.pod != "") {
					t.Fatalf("expected loss to clear only in the same-shard arm: %+v", q)
				}
				h.want(t, "new queued legacy success cannot clear policy error", control.ReadinessDeliveryError)
				h.runAt(t, 3*time.Hour)
				h.want(t, "a later natural policy snapshot recovers the same binding")
			})
		})
	}
}

func TestB1DeliveryReadinessOptionalWrites(t *testing.T) {
	const activity = "m365.collaboration_activity_user"
	for _, fail := range []string{b1Witness, activity} {
		t.Run(fail, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newB1Harness(t, 0)
				h.runAt(t, 0)
				h.respondLogs = func(_ context.Context, w *b1Wire) (int, string, error) {
					if w.includesLog(fail) {
						return http.StatusBadRequest, "", nil
					}
					return http.StatusOK, "", nil
				}
				// Teams actually polls one minute later than the six-hour M365
				// activity gate. The latter's write is genuine but unmarked.
				for i, offset := range []time.Duration{5*time.Hour + time.Minute, 6 * time.Hour} {
					h.at(offset)
					err := h.r.RunOnce(t.Context(), b1ModelStart.Add(offset))
					if shouldFail := (i == 0) == (fail == b1Witness); (err != nil) != shouldFail {
						t.Fatalf("tick %v: flush error %v, expected error=%v", offset, err, shouldFail)
					}
				}
				if n, _ := h.logStats(b1Witness); n != 4 {
					t.Fatalf("optional-only tick emitted a policy record: total %d", n)
				}
				if n, stamps := h.logStats(activity); n == 0 || stamps[len(stamps)-1] != uint64(b1ModelStart.Add(6*time.Hour).UnixNano()) {
					t.Fatalf("optional-only tick did not submit real M365 records: n=%d", n)
				}
				h.want(t, "unmarked write cannot clear a policy error and its own failure is visible", control.ReadinessDeliveryError)
				h.respondLogs = nil
				h.runAt(t, 6*time.Hour+time.Minute)
				h.want(t, "later complete current policy write")
			})
		})
	}
}

func TestB1DeliveryReadinessNewEnablement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newB1Harness(t, 0)
		entered, unblock := make(chan struct{}), make(chan struct{})
		h.respondLogs = func(ctx context.Context, w *b1Wire) (int, string, error) {
			if w.includesLog(b1Witness) {
				close(entered)
				select {
				case <-unblock:
				case <-ctx.Done():
					return 0, "", ctx.Err()
				}
			}
			return http.StatusOK, "", nil
		}
		done := make(chan error, 1)
		go func() { done <- h.r.RunOnce(t.Context(), b1ModelStart) }()
		<-entered
		synctest.Wait()
		h.r.ApplyControl(control.State{VolumeMultiplier: 1, DisabledBlueprints: []string{h.stock.Name}})
		if active, required, _ := h.delivery(false); active != 0 || len(required) != 0 {
			t.Fatalf("disabled binding still selected: active=%d required=%v", active, required)
		}
		h.r.ApplyControl(control.State{VolumeMultiplier: 1})
		close(unblock)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		h.want(t, "retired in-flight completion does not satisfy re-enable", control.ReadinessDeliveryNotAttempted)
		h.respondLogs = nil
		h.runAt(t, time.Minute)
		if n, _ := h.logStats(b1Witness); n != 2 {
			t.Fatalf("re-enable reset the actual source gate: %d policy records", n)
		}
		h.want(t, "still awaits new generation's first natural poll", control.ReadinessDeliveryNotAttempted)
		h.runAt(t, time.Hour)
		h.want(t, "new generation's genuine completion")
	})
}

func TestB1DeliveryReadinessLiveReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newB1Harness(t, 0)
		h.runAt(t, 0)
		lb := control.LiveBlueprint{Namespace: "synthetic", Name: "synthetic/log-schedule", YAML: `name: log-schedule
environments:
  - name: test
integrations:
  graph2otel:
    tenant:
      display_name: Example Second Tenant
      domain: second-tenant.example.com
      user_count: 3
    teams_network: {enabled: true}
`}
		if err := h.r.ApplyLiveBlueprint(lb, nil); err != nil {
			t.Fatal(err)
		}
		h.want(t, "stock success does not satisfy newly selected second binding", control.ReadinessDeliveryNotAttempted)
		h.runAt(t, time.Minute)
		h.want(t, "both bindings now have their own completion")
		h.runAt(t, time.Hour)
		h.at(time.Hour + time.Minute)
		entered, release := make(chan struct{}), make(chan struct{})
		defer func() {
			if release != nil {
				close(release)
			}
		}()
		h.respondLogs = func(ctx context.Context, w *b1Wire) (int, string, error) {
			if w.includesLog(b1Witness) {
				close(entered)
				select {
				case <-release:
				case <-ctx.Done():
					return 0, "", ctx.Err()
				}
			}
			return http.StatusOK, "", nil
		}
		done := make(chan error, 1)
		go func() { done <- h.r.RunOnce(t.Context(), b1ModelStart.Add(time.Hour+time.Minute)) }()
		<-entered
		synctest.Wait()
		if err := h.r.RemoveLiveBlueprint(lb.Name, false, nil); err != nil {
			t.Fatal(err)
		}
		h.want(t, "removed binding is not required")
		if err := h.r.ApplyLiveBlueprint(lb, nil); err != nil {
			t.Fatal(err)
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		release = nil
		h.want(t, "completion for removed binding does not satisfy same-name replacement", control.ReadinessDeliveryNotAttempted)
		h.respondLogs = nil
		h.runAt(t, time.Hour+2*time.Minute)
		h.want(t, "replacement has its own genuine evidence")
	})
}

func TestB1DeliveryReadinessDroppedMasterTick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const step = 7 * time.Second // deliberately does not divide the construct's interval
		h := newB1HarnessWith(t, runner.Options{MasterTick: step, SendDeadline: b1Allowance, SendShards: 1})
		var blockAtNanos, drops atomic.Int64
		blocked, release := make(chan struct{}), make(chan struct{})
		h.r.SetCycleObserver(func(ctx context.Context, _ string, _ time.Duration, dropped int) {
			drops.Add(int64(dropped))
			if time.Now().UnixNano() == blockAtNanos.Load() {
				close(blocked)
				select {
				case <-release:
				case <-ctx.Done():
				}
			}
		})
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- h.r.Run(ctx) }()
		defer func() {
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Errorf("live runner shutdown: %v", err)
			}
		}()
		h.at(time.Minute + step + 2*time.Second)
		synctest.Wait()
		h.want(t, "first whole live policy completed")
		n, stamps := h.logStats(b1Witness)
		if n != 2 || len(h.stock.Constructs) != 1 {
			t.Fatalf("unexpected stock shape: %d policy records, %d constructs", n, len(h.stock.Constructs))
		}
		first := time.Unix(0, int64(stamps[0]))
		// Enumerate the existing epoch phase points in each prospective master
		// window, instead of borrowing the candidate's deadline projection.
		hash := fnv.New64a()
		_, _ = hash.Write([]byte(h.stock.Constructs[0].Name))
		phase := int64(hash.Sum64() % uint64(time.Minute))
		due := first.Add(step)
		for ; ; due = due.Add(step) {
			x := due.UnixNano() - phase
			previous := due.Add(-step).UnixNano() - phase
			if !due.Before(first.Add(time.Hour)) && x/int64(time.Minute) != previous/int64(time.Minute) {
				break
			}
		}
		blockAt := due.Add(-2 * step)
		blockAtNanos.Store(blockAt.UnixNano())
		h.at(blockAt.Sub(h.clock))
		<-blocked
		h.at(due.Sub(h.clock) - time.Millisecond)
		h.otherLog(t)
		// Keep the unrelated legacy metric age out of the result using a
		// real raw OTLP 200. No hook event or clock is fabricated.
		if err := h.metrics.Write(t.Context(), []otlp.MetricResource{{Metrics: []otlp.Metric{{Name: "example.metric", Kind: otlp.MetricGauge, Numbers: []otlp.NumberPoint{{Time: time.Now(), Value: 1}}}}}}); err != nil {
			t.Fatal(err)
		}
		h.at(due.Sub(h.clock) + b1Allowance)
		h.want(t, "exact allowance survives coalescing before the source runs")
		h.at(due.Sub(h.clock) + b1Allowance + time.Millisecond)
		h.want(t, "original eligible slot went overdue while the master was blocked", control.ReadinessDeliveryStale)
		close(release)
		h.at(due.Sub(h.clock) + time.Minute + step + 2*time.Second)
		synctest.Wait()
		if drops.Load() < 1 {
			t.Fatal("master loop did not report a dropped tick")
		}
		if n, stamps := h.logStats(b1Witness); n != 4 || stamps[2] <= uint64(due.UnixNano()) {
			t.Fatalf("expected a genuinely late subsequent policy poll: n=%d stamps=%v", n, stamps)
		}
		h.want(t, "the later natural poll recovers without replaying the dropped tick")
	})
}

func TestB1DeliveryReadinessTickError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newB1Harness(t, 0)
		fail := false
		abort := errors.New("test tick aborted before submitting a write")
		h.r.SetTickObserver(func(ctx context.Context, _, kind, _ string, fn func(context.Context) error) error {
			if fail && kind == "graph2otel" {
				return abort
			}
			return fn(ctx)
		})
		h.runAt(t, 0)
		fail = true
		h.at(time.Minute)
		if err := h.r.RunOnce(t.Context(), b1ModelStart.Add(time.Minute)); !errors.Is(err, abort) {
			t.Fatalf("expected the original tick failure, got %v", err)
		}
		h.want(t, "a real tick failure before a write is not quiet", control.ReadinessDeliveryError)
		fail = false
		h.runAt(t, time.Hour)
		h.want(t, "same binding delivered a later required write")
	})
}

func TestB1DeliveryReadinessDryRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newB1HarnessWith(t, runner.Options{DryRun: true, SendDeadline: b1Allowance})
		h.runAt(t, 0)
		_, _, lanes := h.delivery(false)
		found := false
		for _, lane := range lanes {
			if lane.Name == "otlplogs" {
				found = true
				if !lane.Configured || lane.State != pushstatus.LaneNotAttempted {
					t.Fatalf("dry-run writes supplied scheduled readiness evidence: %+v", lane)
				}
			}
		}
		if !found {
			t.Fatal("native log lane lost its declaration")
		}
		h.http = control.NewHandler(control.NewStore(""), nil, "", h.r).SetStatus(control.StatusSources{Readiness: func() control.ReadinessReport {
			active, required, lanes := h.delivery(true)
			return control.EvaluateReadiness(control.ReadinessInput{ProcessRunning: true, HTTPServing: true,
				Blueprints: control.BlueprintReadiness{Active: active}, PersistedState: control.PersistedStateReadiness{Writable: true},
				RequiredLanes: required, Lanes: lanes})
		}})
		h.want(t, "dry run does not claim delivery", control.ReadinessLiveDeliveryDisabled)
		if len(h.wire) != 0 {
			t.Fatal("dry-run delivered to transport")
		}
	})
}
