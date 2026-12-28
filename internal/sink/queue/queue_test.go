// SPDX-License-Identifier: AGPL-3.0-only

package queue

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// identityShard routes by a caller-supplied key so tests can force shard placement.
func identityShard(i int) func(int) uint64 { return func(int) uint64 { return uint64(i) } }

func TestDrainRequiresPositiveSenderExit(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	exited := make(chan struct{})
	q := New[int](Options{Shards: 1, BatchMax: 1, Capacity: 2}, func(ctx context.Context, _ []int) error {
		close(entered)
		<-ctx.Done()
		<-release
		close(exited)
		return ctx.Err()
	}, identityShard(0), nil)
	q.Start()
	_ = q.Write(context.Background(), []int{1})
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if !errors.Is(q.DrainJoined(ctx), context.DeadlineExceeded) {
		t.Fatal("drain claimed sender exit")
	}
	select {
	case <-q.Done():
		t.Fatal("abandoned sender marked done")
	default:
	}
	close(release)
	joined, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if err := q.DrainJoined(joined); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	default:
		t.Fatal("sender not joined")
	}
}

func TestDefaultCapacityMatchesConfiguredSurface(t *testing.T) {
	if got := (Options{}).withDefaults().Capacity; got != 500000 {
		t.Fatalf("default capacity=%d, want 500000", got)
	}
}

func TestWriteRoutesAndIsNonBlockingUnderCapacity(t *testing.T) {
	var mu sync.Mutex
	var got []int
	flush := func(_ context.Context, b []int) error { mu.Lock(); got = append(got, b...); mu.Unlock(); return nil }
	q := New[int](Options{Shards: 1, BatchMax: 100, Deadline: time.Hour, Capacity: 100, Sink: "test"},
		flush, func(int) uint64 { return 0 }, nil)
	q.Start()
	defer q.Drain(context.Background())

	if err := q.Write(context.Background(), []int{1, 2, 3}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	// Depth reflects queued-but-unflushed items immediately after Write.
	if d := q.Depth(); d < 0 || d > 3 {
		t.Fatalf("Depth=%d, want 0..3", d)
	}
}

func drainGot(mu *sync.Mutex, got *[]int) func() []int {
	return func() []int { mu.Lock(); defer mu.Unlock(); out := append([]int(nil), (*got)...); return out }
}

func TestFlushOnBatchMax(t *testing.T) {
	var mu sync.Mutex
	var batches [][]int
	flush := func(_ context.Context, b []int) error {
		mu.Lock()
		batches = append(batches, append([]int(nil), b...))
		mu.Unlock()
		return nil
	}
	q := New[int](Options{Shards: 1, BatchMax: 3, Deadline: time.Hour, Capacity: 100, Sink: "t"}, flush, func(int) uint64 { return 0 }, nil)
	q.Start()
	defer q.Drain(context.Background())

	_ = q.Write(context.Background(), []int{1, 2, 3, 4, 5, 6})
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(batches) >= 2 })
	mu.Lock()
	defer mu.Unlock()
	if len(batches[0]) != 3 || len(batches[1]) != 3 {
		t.Fatalf("want two 3-item batches, got %v", batches)
	}
}

func TestFlushOnDeadline(t *testing.T) {
	var mu sync.Mutex
	var batches [][]int
	flush := func(_ context.Context, b []int) error {
		mu.Lock()
		batches = append(batches, append([]int(nil), b...))
		mu.Unlock()
		return nil
	}
	q := New[int](Options{Shards: 1, BatchMax: 100, Deadline: 50 * time.Millisecond, Capacity: 100, Sink: "t"}, flush, func(int) uint64 { return 0 }, nil)
	q.Start()
	defer q.Drain(context.Background())

	_ = q.Write(context.Background(), []int{1, 2}) // below BatchMax — only the deadline can flush it
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(batches) == 1 && len(batches[0]) == 2 })
}

// waitFor polls cond up to 2s; fails the test on timeout.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition not met within 2s")
}

func TestPerShardOrderPreserved(t *testing.T) {
	var mu sync.Mutex
	var got []int
	flush := func(_ context.Context, b []int) error { mu.Lock(); got = append(got, b...); mu.Unlock(); return nil }
	// single shard so all items share one ordered sender
	q := New[int](Options{Shards: 1, BatchMax: 10, Deadline: 20 * time.Millisecond, Capacity: 1000, Sink: "t"}, flush, func(int) uint64 { return 0 }, nil)
	in := make([]int, 1000)
	for i := range in {
		in[i] = i
	}
	_ = q.Write(context.Background(), in)
	// Reuse the caller's value storage before any sender can consume it.
	// Every queued item must retain its original value and order.
	for i := range in {
		in[i] = -1
	}
	q.Start()
	q.Drain(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if len(got) != len(in) {
		t.Fatalf("delivered %d items, want %d", len(got), len(in))
	}
	for i := range got {
		if got[i] != i {
			t.Fatalf("order broken at %d: %v", i, got[:i+1])
		}
	}
}

func TestDrainFlushesAllAndIsIdempotent(t *testing.T) {
	var mu sync.Mutex
	n := 0
	flush := func(_ context.Context, b []int) error { mu.Lock(); n += len(b); mu.Unlock(); return nil }
	q := New[int](Options{Shards: 2, BatchMax: 1000, Deadline: time.Hour, Capacity: 1000, Sink: "t"}, flush, func(v int) uint64 { return uint64(v) }, nil)
	q.Start()
	_ = q.Write(context.Background(), []int{1, 2, 3, 4, 5})
	q.Drain(context.Background())
	q.Drain(context.Background()) // second call must not panic/block
	mu.Lock()
	defer mu.Unlock()
	if n != 5 {
		t.Fatalf("drained %d items, want 5", n)
	}
}

func TestBackpressureBlocksWhenFull(t *testing.T) {
	release := make(chan struct{})
	var blockedObs int32
	flush := func(_ context.Context, _ []int) error { <-release; return nil } // stall the sender
	obs := testObs{blocked: func(string, time.Duration) { atomic.AddInt32(&blockedObs, 1) }}
	// Shards=1, Capacity=1 → channel holds 1; sender grabs 1 and stalls in flush; further Writes block.
	q := New[int](Options{Shards: 1, BatchMax: 1, Deadline: time.Hour, Capacity: 1, Sink: "t"}, flush, func(int) uint64 { return 0 }, obs)
	q.Start()

	done := make(chan struct{})
	go func() { _ = q.Write(context.Background(), []int{1, 2, 3}); close(done) }()
	select {
	case <-done:
		t.Fatal("Write returned while queue was full + sender stalled")
	case <-time.After(100 * time.Millisecond):
	}
	close(release) // let the sender drain
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Write never unblocked after sender resumed")
	}
	q.Drain(context.Background())
	if atomic.LoadInt32(&blockedObs) == 0 {
		t.Fatal("expected EnqueueBlocked to fire at least once")
	}
}

// testObs adapts callbacks to the Observer interface; either callback may be nil.
type testObs struct {
	blocked func(string, time.Duration)
	flushed func(FlushEvent)
}

func (o testObs) EnqueueBlocked(sink string, d time.Duration) {
	if o.blocked != nil {
		o.blocked(sink, d)
	}
}

func (o testObs) FlushObserved(ev FlushEvent) {
	if o.flushed != nil {
		o.flushed(ev)
	}
}

func TestFlushObservedFiresWithItemsAndError(t *testing.T) {
	wantErr := errors.New("raw-canary-boom")
	var fail atomic.Bool
	flush := func(_ context.Context, _ []int) error {
		if fail.Load() {
			return wantErr
		}
		return nil
	}
	type obsRec struct {
		e FlushEvent
	}
	var mu sync.Mutex
	var recs []obsRec
	obs := testObs{flushed: func(e FlushEvent) {
		mu.Lock()
		defer mu.Unlock()
		recs = append(recs, obsRec{e})
	}}
	q := New[int](Options{Shards: 1, BatchMax: 1000, Deadline: time.Hour, Capacity: 1000, Sink: "t"}, flush, func(int) uint64 { return 0 }, obs)

	// First flush: 3 items, success.
	if err := q.Write(context.Background(), []int{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if err := q.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Second flush: errors propagate to the observer.
	fail.Store(true)
	if err := q.Write(context.Background(), []int{4, 5}); err != nil {
		t.Fatal(err)
	}
	_ = q.Flush(context.Background())
	q.Drain(context.Background())

	mu.Lock()
	defer mu.Unlock()
	// Empty drains (no pending) must NOT fire the observer — flushPending returns early on len 0.
	var nonEmpty []obsRec
	for _, r := range recs {
		if r.e.Attempted > 0 {
			nonEmpty = append(nonEmpty, r)
		}
	}
	if len(nonEmpty) != 2 {
		t.Fatalf("want 2 non-empty flush observations, got %d (%+v)", len(nonEmpty), recs)
	}
	if nonEmpty[0].e.Sink != "t" || nonEmpty[0].e.Attempted != 3 || nonEmpty[0].e.Dropped != 0 || nonEmpty[0].e.Code != "" || nonEmpty[0].e.Sequence == 0 {
		t.Fatalf("first flush obs wrong: %+v", nonEmpty[0])
	}
	if nonEmpty[1].e.Attempted != 2 || nonEmpty[1].e.Dropped != 2 || nonEmpty[1].e.Code == "" {
		t.Fatalf("second flush obs should carry items=2 + error: %+v", nonEmpty[1])
	}
	if nonEmpty[1].e.Sequence <= nonEmpty[0].e.Sequence || nonEmpty[0].e.Shard != 0 || nonEmpty[1].e.Shard != 0 {
		t.Fatalf("flush sequence/shard wrong: %+v", nonEmpty)
	}
}

func TestFlushEventCountsOnlyFailedSubBatchesAndSanitizesFailure(t *testing.T) {
	const batchMax = 2
	raw := "raw-canary-should-not-escape"
	var calls int
	var got FlushEvent
	obs := testObs{flushed: func(ev FlushEvent) { got = ev }}
	flush := func(_ context.Context, b []int) error {
		calls++
		if len(b) == batchMax {
			return errors.New(raw)
		}
		return nil
	}
	q := New[int](Options{Shards: 1, BatchMax: batchMax, Deadline: time.Hour, Capacity: 10, Sink: "t"}, flush, func(int) uint64 { return 0 }, obs)
	pending := []int{1, 2, 3}
	atomic.StoreInt64(&q.pending, int64(len(pending)))
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	err := q.flushPending(0, &pending, nil)
	if err == nil || err.Error() == raw || strings.Contains(err.Error(), raw) {
		t.Fatalf("Flush error leaked raw text or was nil: %v", err)
	}
	if calls != 2 || got.Attempted != 3 || got.Dropped != 2 || got.Sequence == 0 {
		t.Fatalf("unexpected partial flush event: calls=%d event=%+v", calls, got)
	}
	if strings.Contains(logs.String(), raw) {
		t.Fatalf("queue log leaked raw error: %q", logs.String())
	}
	if q.Depth() != 0 {
		t.Fatalf("depth after failed flush=%d, want 0", q.Depth())
	}
	if cap(pending) > batchMax {
		t.Fatalf("oversized flush kept its backing array: capacity %d", cap(pending))
	}
}

func TestRunStartsAndDrainsOnContextCancel(t *testing.T) {
	var mu sync.Mutex
	n := 0
	flush := func(_ context.Context, b []int) error { mu.Lock(); n += len(b); mu.Unlock(); return nil }
	q := New[int](Options{Shards: 1, BatchMax: 1000, Deadline: time.Hour, Capacity: 1000, Sink: "t"}, flush, func(int) uint64 { return 0 }, nil)
	ctx, cancel := context.WithCancel(context.Background())
	ran := make(chan struct{})
	go func() { q.Run(ctx, time.Second); close(ran) }()
	_ = q.Write(context.Background(), []int{1, 2, 3})
	cancel()
	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after ctx cancel")
	}
	mu.Lock()
	defer mu.Unlock()
	if n != 3 {
		t.Fatalf("Run drained %d, want 3", n)
	}
}

func TestFlushIsSynchronousReusableAndReturnsErrors(t *testing.T) {
	var mu sync.Mutex
	n := 0
	failNext := false
	flush := func(_ context.Context, b []int) error {
		mu.Lock()
		defer mu.Unlock()
		if failNext {
			return errFlush
		}
		n += len(b)
		return nil
	}
	q := New[int](Options{Shards: 2, BatchMax: 1000, Deadline: time.Hour, Capacity: 1000, Sink: "t"}, flush, func(v int) uint64 { return uint64(v) }, nil)
	q.Start()
	defer q.Drain(context.Background())

	_ = q.Write(context.Background(), []int{1, 2, 3})
	if err := q.Flush(context.Background()); err != nil { // barrier: all 3 shipped, no stop
		t.Fatalf("Flush: %v", err)
	}
	mu.Lock()
	got := n
	mu.Unlock()
	if got != 3 {
		t.Fatalf("after first Flush n=%d, want 3", got)
	}
	// Queue is still usable — second round (proves NOT one-shot).
	_ = q.Write(context.Background(), []int{4, 5})
	if err := q.Flush(context.Background()); err != nil {
		t.Fatalf("second Flush: %v", err)
	}
	mu.Lock()
	got = n
	mu.Unlock()
	if got != 5 {
		t.Fatalf("after second Flush n=%d, want 5", got)
	}
	// A failing flush surfaces through Flush's return.
	mu.Lock()
	failNext = true
	mu.Unlock()
	_ = q.Write(context.Background(), []int{6})
	if err := q.Flush(context.Background()); err == nil {
		t.Fatal("Flush returned nil despite a failing sink")
	}
}

var errFlush = errors.New("flush boom")

// Ensure drainGot helper compiles (used to suppress unused warning).
var _ = drainGot
