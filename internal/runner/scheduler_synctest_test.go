// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

// countingConstruct records how many times Tick runs and optionally emits n metrics per tick.
type countingConstruct struct {
	interval time.Duration
	emitN    int
	ticks    atomic.Int64
}

func (c *countingConstruct) Kind() string                { return "counting" }
func (c *countingConstruct) Signals() []core.SignalClass { return []core.SignalClass{core.Metrics} }
func (c *countingConstruct) Interval() time.Duration     { return c.interval }
func (c *countingConstruct) Tick(ctx context.Context, now time.Time, w *core.World) error {
	c.ticks.Add(1)
	if c.emitN <= 0 || w == nil || w.Metrics == nil {
		return nil
	}
	batch := make([]promrw.Series, c.emitN)
	for i := range c.emitN {
		batch[i] = promrw.Series{
			Name:   "synctest_series",
			Labels: map[string]string{"idx": string(rune('a' + i))},
			Value:  float64(c.ticks.Load()),
			T:      now,
			Kind:   promrw.KindGauge,
		}
	}
	return w.Metrics.Write(ctx, batch)
}

// TestSchedulerMasterTickCadenceSynctest drives Runner.Run on virtual time with zero wall-clock
// waits and proves exact master-tick cadence, zero dropped ticks on fast cycles, and clean
// goroutine shutdown on context cancel.
func TestSchedulerMasterTickCadenceSynctest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const masterTick = 5 * time.Second
		r := timingRunner(t, masterTick, 0)
		if err := r.AddBlueprint(buildTestResolved("alpha")); err != nil {
			t.Fatal(err)
		}

		var mu sync.Mutex
		var cycles int
		var totalDropped int
		r.SetCycleObserver(func(_ context.Context, bp string, _ time.Duration, dropped int) {
			if bp != "alpha" {
				t.Errorf("unexpected blueprint %q", bp)
			}
			mu.Lock()
			cycles++
			totalDropped += dropped
			mu.Unlock()
		})

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- r.Run(ctx) }()
		stopped := false
		stop := func() error {
			if stopped {
				return nil
			}
			stopped = true
			cancel()
			synctest.Wait()
			return <-done
		}
		defer func() { _ = stop() }()

		// Advance exactly 4 master ticks (20s) + small epsilon so the 4th tick completes.
		time.Sleep(4*masterTick + 10*time.Millisecond)
		synctest.Wait()

		mu.Lock()
		gotCycles, gotDropped := cycles, totalDropped
		mu.Unlock()
		if gotCycles != 4 {
			t.Fatalf("cycles after 20s (MasterTick=5s) = %d, want 4", gotCycles)
		}
		if gotDropped != 0 {
			t.Fatalf("dropped ticks on fast loop = %d, want 0", gotDropped)
		}

		if err := stop(); !errors.Is(err, context.Canceled) {
			t.Fatalf("Run exit err = %v, want context.Canceled", err)
		}
	})
}

// TestSchedulerPerInstancePhaseStaggerSynctest proves that a 60s-interval construct ticks on
// its epoch-anchored phase cadence rather than on every 5s master tick.
func TestSchedulerPerInstancePhaseStaggerSynctest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const masterTick = 5 * time.Second
		const instInterval = 60 * time.Second
		r := timingRunner(t, masterTick, 0)
		if err := r.AddBlueprint(buildTestResolved("alpha")); err != nil {
			t.Fatal(err)
		}
		cc := &countingConstruct{interval: instInterval}
		injectConstruct(t, r, "alpha", "staggered-inst", cc, instInterval)

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- r.Run(ctx) }()
		defer func() {
			cancel()
			synctest.Wait()
			<-done
		}()

		// Over 3 full minutes (36 master ticks), a 60s construct must tick 3 times
		// (never 36 times on every master tick).
		time.Sleep(3*instInterval + 10*time.Millisecond)
		synctest.Wait()

		if got := cc.ticks.Load(); got != 3 {
			t.Fatalf("60s construct ticked %d times in 3m, want 3", got)
		}
	})
}

// TestSchedulerDroppedTickDetectionSynctest proves that when a construct overruns MasterTick,
// the scheduler detects coalesced ticker fires and reports dropped > 0 via CycleFunc.
func TestSchedulerDroppedTickDetectionSynctest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const masterTick = 5 * time.Second
		r := timingRunner(t, masterTick, 0)
		if err := r.AddBlueprint(buildTestResolved("alpha")); err != nil {
			t.Fatal(err)
		}
		// Slow construct sleeps 12s (more than 2x MasterTick=5s) on each tick.
		sc := &sleepConstruct{delay: 12 * time.Second}
		injectConstruct(t, r, "alpha", "slow-inst", sc, masterTick)

		var mu sync.Mutex
		var maxDropped int
		var cycles int
		r.SetCycleObserver(func(_ context.Context, _ string, _ time.Duration, dropped int) {
			mu.Lock()
			cycles++
			if dropped > maxDropped {
				maxDropped = dropped
			}
			mu.Unlock()
		})

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- r.Run(ctx) }()
		defer func() {
			cancel()
			synctest.Wait()
			<-done
		}()

		// time.Ticker buffers 1 tick: cycle 1 runs at t=5s..17s (buffers t=10s, drops t=15s);
		// cycle 2 drains t=10s at t=17s..29s (buffers t=20s, drops t=25s); cycle 3 drains t=20s
		// at t=29s..41s and reports dropped = (20s-10s)/5s - 1 = 1 via CycleFunc.
		time.Sleep(45 * time.Second)
		synctest.Wait()

		mu.Lock()
		gotCycles, gotMaxDropped := cycles, maxDropped
		mu.Unlock()
		if gotCycles < 3 {
			t.Fatalf("cycles = %d, want >= 3", gotCycles)
		}
		if gotMaxDropped < 1 {
			t.Fatalf("maxDropped = %d, want >= 1 when 12s tick overruns 5s MasterTick", gotMaxDropped)
		}
	})
}

// TestSchedulerBudgetWindowResetsIndependentlySynctest proves that the per-blueprint series
// budget resets on the fixed 1-minute seriesBudgetWindow independent of a faster construct cadence.
func TestSchedulerBudgetWindowResetsIndependentlySynctest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const masterTick = 5 * time.Second
		capture := &coretest.MetricCapture{}
		subs, scs, wls := &[]*fakeConstruct{}, &[]*fakeConstruct{}, &[]*fakeWorkload{}
		r := New(
			Sinks{Metrics: capture},
			testRegistry(subs, scs, wls),
			Options{
				MasterTick:        masterTick,
				MinMetricInterval: 10 * time.Second,
				SendShards:        1,
				SendBatchMax:      1,
				SendDeadline:      50 * time.Millisecond,
			},
		)
		res := buildTestResolved("alpha")
		res.SeriesBudget = 3
		if err := r.AddBlueprint(res); err != nil {
			t.Fatal(err)
		}
		cc := &countingConstruct{interval: 10 * time.Second, emitN: 3}
		injectConstruct(t, r, "alpha", "budgeted-inst", cc, 10*time.Second)

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- r.Run(ctx) }()
		defer func() {
			cancel()
			synctest.Wait()
			<-done
		}()

		// Within the first 55s (< seriesBudgetWindow=60s), the 10s construct ticks multiple times,
		// but the 3-series per-minute budget must cap delivered series at 3.
		time.Sleep(55 * time.Second)
		synctest.Wait()
		firstWindow := len(capture.All())
		if firstWindow != 3 {
			t.Fatalf("series delivered in first 55s = %d, want 3 (SeriesBudget=3)", firstWindow)
		}

		// Advancing another 25s crosses the 60s budgetReset ticker so one more 3-series batch lands.
		time.Sleep(25 * time.Second)
		synctest.Wait()
		secondWindow := len(capture.All())
		if secondWindow != 6 {
			t.Fatalf("series delivered after 80s (second budget window) = %d, want 6", secondWindow)
		}
	})
}
