// SPDX-License-Identifier: AGPL-3.0-only

// Package queue decouples synthetic-telemetry delivery from the tick: a construct's
// Write enqueues (non-blocking under capacity) and background senders batch-and-ship.
// Payload-agnostic and stdlib-only — it never imports the OTel SDK, constructs, or
// blueprints, so it stays on the synthetic-data side of the self-obs isolation seam.
package queue

import (
	"context"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rknightion/synthkit/internal/operationalerr"
)

// Options configures one queue. Zero values fall back to defaults (see withDefaults).
type Options struct {
	Shards   int           // parallel ordered senders (SEND_SHARDS, default 8)
	BatchMax int           // items per send; 1 metric series = 1 item (SEND_BATCH_MAX, default 5000)
	Deadline time.Duration // partial-batch flush deadline (SEND_BATCH_DEADLINE, default 5s)
	Capacity int           // total buffered items before backpressure (SEND_QUEUE_CAPACITY, default 500000)
	Sink     string        // "promrw"|"loki"|"otlp"|"pyroscope" — selfobs/log attribution
}

func (o Options) withDefaults() Options {
	if o.Shards <= 0 {
		o.Shards = 8
	}
	if o.BatchMax <= 0 {
		o.BatchMax = 5000
	}
	if o.Deadline <= 0 {
		o.Deadline = 5 * time.Second
	}
	if o.Capacity <= 0 {
		o.Capacity = 500000
	}
	return o
}

// Observer is the stdlib-only seam for the queue events not visible via pushhook. It imports
// neither the OTel SDK nor any construct/blueprint package, so the synthetic-delivery queue can
// report its operational events WITHOUT pulling the self-obs SDK onto the synthetic-data side.
type Observer interface {
	// EnqueueBlocked fires when a tick blocked enqueuing because a shard buffer was full
	// (backpressure). d is the time spent blocked.
	EnqueueBlocked(sink string, d time.Duration)
	// FlushObserved fires once per completed flush of a shard's pending batch with sanitized
	// attempted/dropped counts, completion sequence, duration, and closed failure code.
	// Called on the sender's own goroutine AFTER the (unchanged) synthetic flush; a nil observer
	// is never called.
	FlushObserved(FlushEvent)
}

// FlushEvent is the sanitized completion record for one shard flush.
type FlushEvent struct {
	Sink      string
	Shard     int
	Sequence  uint64
	Attempted int
	Dropped   int
	Duration  time.Duration
	Code      operationalerr.Code
}

// Queue buffers items of type T between produce (tick) and deliver (sink).
type Queue[T any] struct {
	opts  Options
	flush func(context.Context, []T) error
	shard func(T) uint64
	obs   Observer // may be nil

	chans       []chan *entry[T]
	flushReq    []chan chan error // per-shard synchronous-flush barrier (used by Flush)
	flushSerial chan struct{}     // context-bounded serialization of reporting barriers
	pending     int64             // atomic: enqueued-but-not-yet-flushed, for Depth()

	startOnce  sync.Once
	started    atomic.Bool
	stopOnce   sync.Once
	stop       chan struct{}
	wg         sync.WaitGroup
	sequence   uint64
	done       chan struct{}
	sendCtx    context.Context
	sendCancel context.CancelFunc

	logMu   sync.Mutex
	lastLog time.Time
}

type entry[T any] struct {
	value   T
	receipt *writeReceipt
}

type writeReceipt struct {
	remaining atomic.Int64
	once      sync.Once
	done      func(error)
}

func (r *writeReceipt) finish(n int, err error) {
	if err != nil {
		r.once.Do(func() { r.done(err) })
	}
	if r.remaining.Add(-int64(n)) == 0 {
		r.once.Do(func() { r.done(nil) })
	}
}

type receiptPart struct {
	index   int
	receipt *writeReceipt
}

// New builds a queue. flush borrows a batch slice for the duration of the sink call.
// shard returns a stable routing key (same identity → same ordered sender). obs may be nil.
func New[T any](opts Options, flush func(context.Context, []T) error, shard func(T) uint64, obs Observer) *Queue[T] {
	opts = opts.withDefaults()
	q := &Queue[T]{opts: opts, flush: flush, shard: shard, obs: obs, stop: make(chan struct{}), done: make(chan struct{}), flushSerial: make(chan struct{}, 1)}
	perShard := opts.Capacity / opts.Shards
	if perShard < 1 {
		perShard = 1
	}
	q.chans = make([]chan *entry[T], opts.Shards)
	q.flushReq = make([]chan chan error, opts.Shards)
	for i := range q.chans {
		q.chans[i] = make(chan *entry[T], perShard)
		q.flushReq[i] = make(chan chan error) // unbuffered: a Flush barrier rendezvous
	}
	return q
}

// Write routes each item to shard(item) % Shards, blocking only when a shard is at
// capacity (backpressure). Satisfies core.{Metric,Log,Trace,Pyroscope}Writer.
func (q *Queue[T]) Write(ctx context.Context, batch []T) error {
	return q.write(ctx, batch, nil)
}

// WriteObserved reports the terminal local outcome of one nonempty write. A
// failed sink call or unsent tail fails the whole write; success requires all
// items, even across shards and flushes. done may run before enqueue returns.
// The callback must not block on the sender or producer. Empty batches do not
// invoke it. This is not a protocol acknowledgement or drain receipt.
func (q *Queue[T]) WriteObserved(ctx context.Context, batch []T, done func(error)) error {
	if len(batch) == 0 || done == nil {
		return q.Write(ctx, batch)
	}
	r := &writeReceipt{done: done}
	r.remaining.Store(int64(len(batch)))
	return q.write(ctx, batch, r)
}

func (q *Queue[T]) write(ctx context.Context, batch []T, receipt *writeReceipt) error {
	// Each slot owns an independent value copy. Sharing backing arrays across
	// shards would let one stalled item retain already-consumed neighbours.
	for i, value := range batch {
		if err := q.enqueue(ctx, value, receipt); err != nil {
			if receipt != nil {
				receipt.finish(len(batch)-i, err)
			}
			return err
		}
	}
	return nil
}

func (q *Queue[T]) enqueue(ctx context.Context, value T, receipt *writeReceipt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-q.stop:
		return context.Canceled
	default:
	}
	item := &entry[T]{value: value, receipt: receipt}
	ch := q.chans[int(q.shard(value)%uint64(q.opts.Shards))]
	// Increment before sending: the sender can flush before enqueue returns.
	atomic.AddInt64(&q.pending, 1)
	select {
	case ch <- item:
		return nil
	default:
	}
	start := time.Now()
	select {
	case ch <- item:
	case <-ctx.Done():
		atomic.AddInt64(&q.pending, -1)
		return ctx.Err()
	}
	blocked := time.Since(start)
	if q.obs != nil {
		q.obs.EnqueueBlocked(q.opts.Sink, blocked)
	}
	q.warnFull(blocked)
	return nil
}

// Depth is the current enqueued-but-unflushed item count (for a selfobs observable gauge).
func (q *Queue[T]) Depth() int { return int(atomic.LoadInt64(&q.pending)) }

// SetObserver sets the backpressure observer. Must be called before Start/Run/Write
// (set-once-before-use, mirroring the runner's tick/cycle observer contract); nil allowed.
// The runner uses this to inject self-obs, which is constructed after the runner.
func (q *Queue[T]) SetObserver(obs Observer) { q.obs = obs }

const warnCooldown = 30 * time.Second

// warnFull logs a rate-limited WARN the first time a shard blocks and at most once per
// cooldown thereafter — a full queue means delivery is slower than generation.
func (q *Queue[T]) warnFull(blocked time.Duration) {
	q.logMu.Lock()
	defer q.logMu.Unlock()
	if !q.lastLog.IsZero() && time.Since(q.lastLog) < warnCooldown {
		return
	}
	q.lastLog = time.Now()
	log.Printf("queue: %s sink full — enqueue blocked %v (delivery slower than generation; applying backpressure)", q.opts.Sink, blocked)
}

// Start launches the sender goroutines once (idempotent).
func (q *Queue[T]) Start() { q.StartContext(context.Background()) }

// StartContext binds delivery, independently of producer cancellation. Set once before use.
func (q *Queue[T]) StartContext(ctx context.Context) {
	q.startOnce.Do(func() {
		q.started.Store(true)
		q.sendCtx, q.sendCancel = context.WithCancel(ctx)
		for i := range q.chans {
			q.wg.Add(1)
			go func(shard int) { defer q.wg.Done(); q.sender(shard) }(i)
		}
		go func() { q.wg.Wait(); close(q.done) }()
	})
}

// sender accumulates items for one shard and flushes on BatchMax or Deadline. It also
// services synchronous Flush barriers (RunOnce) and the stop signal (shutdown). Items for
// a given identity always reach the same sender, so per-identity order is preserved
// (protects cumulative counters / I3).
func (q *Queue[T]) sender(shard int) {
	ch := q.chans[shard]
	var pending []T
	var parts []receiptPart
	appendItem := func(item *entry[T]) {
		if item.receipt != nil {
			parts = append(parts, receiptPart{index: len(pending), receipt: item.receipt})
		}
		pending = append(pending, item.value)
	}
	// A successful later flush cannot erase a failed background batch. Report
	// the first closed failure code at the next explicit barrier, then start a
	// new reporting interval. This is not a durable receipt or a retry buffer.
	var unreported error
	flush := func() error {
		if err := q.flushPending(shard, &pending, parts); err != nil && unreported == nil {
			unreported = err
		}
		parts = resetBatch(parts, q.opts.BatchMax)
		return unreported
	}
	timer := time.NewTimer(q.opts.Deadline)
	defer timer.Stop()

	resetTimer := func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(q.opts.Deadline)
	}
	// drainAndFlush pulls every item currently buffered in ch into pending, then ships it
	// all. Returns a sanitized flush error. Safe because callers ensure no concurrent Write
	// is in flight at a barrier (RunOnce ticks synchronously before Flush) — and even if
	// items arrive after, they are simply caught by the next flush.
	drainAndFlush := func() error {
		for {
			select {
			case item := <-ch:
				appendItem(item)
			default:
				return flush()
			}
		}
	}

	for {
		select {
		case item := <-ch:
			appendItem(item)
			if len(pending) >= q.opts.BatchMax {
				_ = flush()
				resetTimer()
			}
		case <-timer.C:
			_ = flush()
			timer.Reset(q.opts.Deadline)
		case ack := <-q.flushReq[shard]:
			ack <- drainAndFlush() // synchronous barrier: report errors back to Flush
			unreported = nil
			resetTimer()
		case <-q.stop:
			_ = drainAndFlush() // final flush on shutdown; errors already logged
			return
		}
	}
}

// flushPending ships *pending in ≤BatchMax slices, sequentially (preserves order),
// decrements Depth by what it shipped, and resets the slice. Errors are logged here (the
// live path) and also returned as a sanitized error (so the Flush barrier can surface them to RunOnce). The
// real sink owns its own HTTP timeout + retry, so flush uses a background context that
// outlives a cancelled run context (matters during shutdown drain).
func (q *Queue[T]) flushPending(shard int, pending *[]T, parts []receiptPart) error {
	items := *pending
	if len(items) == 0 {
		return nil
	}
	var firstCode operationalerr.Code
	var dropped int
	var start0 time.Time
	if q.obs != nil {
		start0 = time.Now()
	}
	for start := 0; start < len(items); start += q.opts.BatchMax {
		end := start + q.opts.BatchMax
		if end > len(items) {
			end = len(items)
		}
		err := q.flush(q.sendCtx, items[start:end])
		for len(parts) > 0 && parts[0].index < end {
			parts[0].receipt.finish(1, err)
			parts = parts[1:]
		}
		if err != nil {
			code := operationalerr.CodeOf(err)
			if firstCode == operationalerr.CodeNone {
				firstCode = code
			}
			dropped += end - start
			log.Printf("queue: %s sink flush of %d items failed: code=%s", q.opts.Sink, end-start, code)
		}
	}
	atomic.AddInt64(&q.pending, -int64(len(items)))
	var result error
	if firstCode != operationalerr.CodeNone {
		result = operationalerr.New(firstCode)
	}
	sequence := atomic.AddUint64(&q.sequence, 1)
	// Self-obs flush observation (depth/latency/batch + flush span). Additive and guarded — the
	// synthetic flush above is byte-for-byte unchanged whether or not an observer is set.
	if q.obs != nil {
		q.obs.FlushObserved(FlushEvent{Sink: q.opts.Sink, Shard: shard,
			Sequence: sequence, Attempted: len(items), Dropped: dropped,
			Duration: time.Since(start0), Code: firstCode})
	}
	*pending = resetBatch(items, q.opts.BatchMax)
	return result
}

func resetBatch[T any](items []T, batchMax int) []T {
	clear(items)
	// A barrier can collect more than one batch. Release storage grown for that
	// burst and keep the capacity that ordinary size-triggered flushes can reuse.
	if len(items) > batchMax {
		return nil
	}
	return items[:0]
}

// Drain stops the senders after flushing pending items, bounded by ctx. Idempotent.
func (q *Queue[T]) Drain(ctx context.Context) {
	// Preserve the legacy wait-only non-HA API. HA uses DrainJoined explicitly.
	q.stopOnce.Do(func() { close(q.stop) })
	if !q.started.Load() {
		return
	}
	select {
	case <-q.done:
	case <-ctx.Done():
		log.Printf("queue: %s sink drain exceeded deadline", q.opts.Sink)
	}
}

// Done closes only after the real sender functions have exited.
func (q *Queue[T]) Done() <-chan struct{} { return q.done }

// DrainJoined never treats a timed-out wait as completion. The caller must crash
// without release if its global shutdown deadline expires.
func (q *Queue[T]) DrainJoined(ctx context.Context) error {
	q.Start()
	q.stopOnce.Do(func() { close(q.stop) })
	stop := context.AfterFunc(ctx, q.sendCancel)
	defer stop()
	select {
	case <-q.done:
		q.sendCancel()
		return nil
	case <-ctx.Done():
		q.sendCancel()
		return ctx.Err()
	}
}

// Run starts the senders and blocks until ctx is cancelled, then drains within a short
// detached deadline (drainDeadline; ≤0 ⇒ 30s) so the last buffered items still ship on
// shutdown. The runner calls this on its own goroutine joined to the runner WaitGroup.
func (q *Queue[T]) Run(ctx context.Context, drainDeadline time.Duration) {
	q.Start()
	<-ctx.Done()
	if drainDeadline <= 0 {
		drainDeadline = 30 * time.Second
	}
	drainCtx, cancel := context.WithTimeout(context.Background(), drainDeadline)
	defer cancel()
	q.Drain(drainCtx)
}

// Flush synchronously ships everything currently buffered and returns the joined flush
// error, including background failures since the prior barrier, WITHOUT stopping
// the senders — so the queue stays reusable (RunOnce can be called
// again). Callers must ensure no Write is concurrently in flight (RunOnce ticks
// synchronously before calling Flush). Bounded by ctx.
func (q *Queue[T]) Flush(ctx context.Context) error {
	select {
	case q.flushSerial <- struct{}{}:
		defer func() { <-q.flushSerial }()
	case <-ctx.Done():
		return ctx.Err()
	}
	q.Start() // idempotent: senders must run to service the barrier
	acks := make([]chan error, len(q.flushReq))
	for i := range q.flushReq {
		ack := make(chan error, 1)
		acks[i] = ack
		select {
		case q.flushReq[i] <- ack:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	var errs []error
	for _, ack := range acks {
		select {
		case err := <-ack:
			errs = append(errs, err)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.Join(errs...)
}
