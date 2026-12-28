// SPDX-License-Identifier: AGPL-3.0-only

package queue

import (
	"context"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// Empty queues must not reserve payload storage for the channel or idle senders.
func TestIdleCapacityDoesNotReservePayloads(t *testing.T) {
	type payload [256]byte
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	q := New[payload](Options{Shards: 8, BatchMax: 5000, Deadline: time.Hour, Capacity: 100000},
		func(context.Context, []payload) error { return nil }, func(payload) uint64 { return 0 }, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := q.DrainJoined(ctx); err != nil {
			t.Errorf("drain: %v", err)
		}
	})
	q.Start()
	// The barrier reaches every sender after it has started, without sending any payloads.
	if err := q.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(q)
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("started idle queue allocated %d bytes", allocated)
	if allocated > 4*1024*1024 {
		t.Fatalf("started idle queue exceeded the 4 MiB allocation budget: got %d bytes", allocated)
	}
}

func TestFlushReleasesPayloads(t *testing.T) {
	const payloadSize = 4 * 1024 * 1024
	type payload *[payloadSize]byte
	var delivered []byte
	q := New[payload](Options{Shards: 1, BatchMax: 32, Deadline: time.Hour, Capacity: 32},
		func(_ context.Context, batch []payload) error {
			for _, item := range batch {
				delivered = append(delivered, item[0])
			}
			return nil
		}, func(payload) uint64 { return 0 }, nil)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := q.DrainJoined(ctx); err != nil {
			t.Errorf("drain: %v", err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := q.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	want := []byte{1, 2, 3, 4}
	batch := make([]payload, len(want))
	for i, marker := range want {
		batch[i] = new([payloadSize]byte)
		batch[i][0] = marker
	}
	if err := q.Write(ctx, batch); err != nil {
		t.Fatal(err)
	}
	clear(batch) // Only the queue owns the references from here.
	if err := q.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(delivered, want) || q.Depth() != 0 {
		t.Fatalf("delivered %v, depth %d; want %v, depth 0", delivered, q.Depth(), want)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(q)
	retained := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	t.Logf("queue retained %d heap bytes after delivering 16 MiB of payloads", retained)
	if retained > payloadSize/2 {
		t.Fatalf("flushed payloads remain live: heap grew by %d bytes", retained)
	}
}

func BenchmarkPayloadDelivery(b *testing.B) {
	type payload struct {
		key  uint64
		data [248]byte
	}
	q := New[payload](Options{Capacity: 10000, BatchMax: 1000}, func(context.Context, []payload) error { return nil }, func(p payload) uint64 { return p.key }, nil)
	q.Start()
	defer q.Drain(context.Background())
	batch := make([]payload, 1000)
	for i := range batch {
		batch[i].key = uint64(i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := q.Write(context.Background(), batch); err != nil {
			b.Fatal(err)
		}
		if err := q.Flush(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}

func TestSkewedQueueRetention(t *testing.T) {
	type payload struct {
		key uint64
		pad [248]byte
	}
	release := make(chan struct{})
	var fast atomic.Int64
	q := New[payload](Options{Shards: 2, Capacity: 2048, BatchMax: 1}, func(_ context.Context, b []payload) error {
		if b[0].key == 0 {
			<-release
		} else {
			fast.Add(int64(len(b)))
		}
		return nil
	}, func(p payload) uint64 { return p.key }, nil)
	q.Start()
	defer func() {
		close(release)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := q.DrainJoined(ctx); err != nil {
			t.Errorf("drain: %v", err)
		}
	}()
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	batch := make([]payload, 256)
	for i := 1; i < len(batch); i++ {
		batch[i].key = 1
	}
	for i := 0; i < 1000; i++ {
		if err := q.Write(ctx, batch); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	for fast.Load() != 255000 {
		select {
		case <-deadline.C:
			t.Fatal("fast shard did not drain")
		default:
			runtime.Gosched()
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(q)
	retained := int64(after.HeapAlloc) - int64(before.HeapAlloc)
	t.Logf("1000 blocked items after 255000 fast items drained: retained=%d bytes", retained)
	if retained > 4*1024*1024 {
		t.Fatalf("skew retains %d bytes for 1000 blocked 256-byte items", retained)
	}
}
