// SPDX-License-Identifier: AGPL-3.0-only
package fleet

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/ha"
	"github.com/rknightion/synthkit/internal/sink/httpretry"
)

func TestHAEveryFleetOperationRedirectAndFence(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1); w.WriteHeader(200) }))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 307) }))
	defer source.Close()
	g := ha.NewGate()
	_ = g.Activate(context.Background(), func(context.Context) error { return nil })
	c := NewClient(source.URL, "user", "token")
	c.SetDelivery(httpretry.Delivery{Gate: g, HTTPTimeout: time.Second}, ha.Bounded{Gate: g, Timeout: time.Second, Margin: time.Second, Crash: func() { t.Error("unexpected watchdog") }})
	col := Collector{ID: "collector"}
	operations := []func() error{func() error { return c.RegisterCollector(context.Background(), col) }, func() error { _, err := c.GetConfig(context.Background(), col); return err }, func() error { return c.UnregisterCollector(context.Background(), col.ID) }}
	for _, op := range operations {
		if err := op(); err == nil {
			t.Fatal("redirect credited as successful Fleet operation")
		}
	}
	if redirected.Load() != 0 {
		t.Fatal("Fleet followed ungated redirect")
	}
	g.Revoke()
	for _, op := range operations {
		if err := op(); !errors.Is(err, ha.ErrNotLeader) {
			t.Fatal("Fleet fence identity lost", err)
		}
	}
}

func TestHAFleetAggregateCleanupSharesDeadlineAndJoins(t *testing.T) {
	t.Run("serial", func(t *testing.T) { checkFleetCleanup(t, false) })
	t.Run("latePeer", func(t *testing.T) { checkFleetCleanup(t, true) })
}

func checkFleetCleanup(t *testing.T, latePeer bool) {
	// Delay only the peer's observation. The client must still finish on its deadline.
	returned := make(chan struct{})
	release := sync.OnceFunc(func() { close(returned) })
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if latePeer {
			<-returned
			requests.Add(1)
			return
		}
		requests.Add(1)
		select {
		case <-time.After(20 * time.Millisecond):
			w.WriteHeader(200)
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer release()
	g := ha.NewGate()
	_ = g.Activate(context.Background(), func(context.Context) error { return nil })
	c := NewController(Config{FMURL: srv.URL, Token: "token", Delivery: httpretry.Delivery{Gate: g, HTTPTimeout: time.Second}, Bounded: ha.Bounded{Gate: g, Timeout: 50 * time.Millisecond, Margin: 100 * time.Millisecond, Crash: func() { t.Error("unjoined cleanup") }}})
	attempts := &cleanupTransport{t: t}
	c.client.http.Transport = attempts
	for i := 0; i < 10; i++ {
		c.registered[fmt.Sprint(i)] = true
	}
	err := c.Cleanup(context.Background())
	started, joinErr := attempts.markReturn()
	n := requests.Load()
	release()
	srv.Close()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("aggregate cleanup restarted individual deadlines", err)
	}
	if latePeer && (n != 0 || requests.Load() != 1) {
		t.Fatalf("expected one delayed peer observation: before=%d after=%d", n, requests.Load())
	}
	if joinErr != nil {
		t.Fatal(joinErr)
	}
	if started < 1 || started >= 10 {
		t.Fatalf("aggregate cleanup admitted %d of 10 attempts", started)
	}
	if observed := requests.Load(); observed < 1 || int(observed) > started {
		t.Fatalf("peer observed %d requests for %d attempts", observed, started)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := g.Wait(ctx); err != nil {
		t.Fatal(err)
	}
}

// The peer may still process submitted bytes after the client has joined.
// Order admission, completion and Cleanup's return on the client side.
type cleanupTransport struct {
	t                 *testing.T
	mu                sync.Mutex
	started, finished int
	returned          bool
}

func (tr *cleanupTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.mu.Lock()
	if tr.returned || req.Context().Err() != nil {
		tr.t.Errorf("cleanup admitted an attempt after return or cancellation: returned=%t err=%v", tr.returned, req.Context().Err())
	}
	if tr.started != tr.finished {
		tr.t.Error("concurrent unregister attempts on one controller")
	}
	tr.started++
	tr.mu.Unlock()
	defer func() {
		tr.mu.Lock()
		tr.finished++
		tr.mu.Unlock()
	}()
	return http.DefaultTransport.RoundTrip(req)
}

func (tr *cleanupTransport) markReturn() (int, error) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.returned = true
	if tr.started != tr.finished {
		return tr.started, fmt.Errorf("aggregate cleanup detached workers: admitted=%d completed=%d", tr.started, tr.finished)
	}
	return tr.started, nil
}

func TestHAFleetAggregateCleanupDetectsDetachedWorker(t *testing.T) {
	// Simulate an owner returning while its unregister worker is still at the peer.
	entered, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	client := NewClient(srv.URL, "user", "token")
	attempts := &cleanupTransport{t: t}
	client.http.Transport = attempts
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- client.UnregisterCollector(ctx, "collector") }()
	select {
	case <-entered:
	case <-ctx.Done():
		close(release)
		<-done
		t.Fatal("worker did not reach the peer")
	}
	started, joinErr := attempts.markReturn()
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if started != 1 || joinErr == nil {
		t.Fatalf("missed detached worker: admitted=%d join error=%v", started, joinErr)
	}
}
