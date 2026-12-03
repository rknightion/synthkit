// SPDX-License-Identifier: AGPL-3.0-only

package queue

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestWriteObservedCanceledUnsubmittedTail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		accepted, blocked, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
		q := New[int](Options{Shards: 1, BatchMax: 1, Capacity: 1}, func(_ context.Context, items []int) error {
			switch items[0] {
			case 1:
				close(accepted)
			case 2:
				close(blocked)
				<-release
			case 4:
				t.Error("unsubmitted tail reached the sink")
			}
			return nil
		}, identityShard(0), nil)
		q.Start()
		defer q.Drain(t.Context())
		defer close(release)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		receipts, done := make(chan error, 2), make(chan error, 1)
		go func() { done <- q.WriteObserved(ctx, []int{1, 2, 3, 4}, func(err error) { receipts <- err }) }()
		<-accepted
		<-blocked
		synctest.Wait()
		select {
		case err := <-receipts:
			t.Fatalf("prefix reported as a whole write: %v", err)
		default:
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("enqueue: %v", err)
		}
		if err := <-receipts; !errors.Is(err, context.Canceled) {
			t.Fatalf("terminal receipt for unsent tail: %v", err)
		}
	})
}

func TestWriteObservedWaitsForAllShards(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		second, release := make(chan struct{}), make(chan struct{})
		q := New[int](Options{Shards: 2, BatchMax: 1}, func(_ context.Context, items []int) error {
			if items[0] == 1 {
				<-release
			} else {
				close(second)
			}
			return nil
		}, func(v int) uint64 { return uint64(v) }, nil)
		q.Start()
		defer q.Drain(t.Context())
		defer func() {
			if release != nil {
				close(release)
			}
		}()
		receipts := make(chan error, 2)
		if err := q.WriteObserved(t.Context(), []int{1, 2}, func(err error) { receipts <- err }); err != nil {
			t.Fatal(err)
		}
		<-second
		synctest.Wait()
		select {
		case err := <-receipts:
			t.Fatalf("fast shard reported as the whole write: %v", err)
		default:
		}
		close(release)
		if err := q.Flush(t.Context()); err != nil {
			t.Fatal(err)
		}
		release = nil
		if err := <-receipts; err != nil || len(receipts) != 0 {
			t.Fatalf("whole write should report one success: first=%v remaining=%d", err, len(receipts))
		}
	})
}

func TestWriteObservedCoalescedFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rejected := errors.New("whole coalesced sink write failed")
		q := New[int](Options{Shards: 1, BatchMax: 2, Deadline: time.Hour}, func(_ context.Context, items []int) error {
			if len(items) != 2 || items[0] != 1 || items[1] != 2 {
				t.Errorf("writes changed grouping: %v", items)
			}
			return rejected
		}, identityShard(0), nil)
		q.Start()
		defer q.Drain(t.Context())
		first, second := make(chan error, 1), make(chan error, 1)
		if err := q.WriteObserved(t.Context(), []int{1}, func(err error) { first <- err }); err != nil {
			t.Fatal(err)
		}
		if err := q.WriteObserved(t.Context(), []int{2}, func(err error) { second <- err }); err != nil {
			t.Fatal(err)
		}
		if got1, got2 := <-first, <-second; !errors.Is(got1, rejected) || !errors.Is(got2, rejected) {
			t.Fatalf("cannot attribute partial acceptance to a queued write: first=%v second=%v", got1, got2)
		}
	})
}
