// SPDX-License-Identifier: AGPL-3.0-only

package engine_test

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/rknightion/synthkit/internal/chatsim/engine"
)

type shutdownPanelCapture struct {
	*capture
	release <-chan struct{}
	states  []string
}

func (p *shutdownPanelCapture) Panel(_ context.Context, s engine.Snapshot) error {
	p.states = append(p.states, s.State)
	if p.release != nil && s.State == engine.StateWaiting {
		<-p.release
	}
	return nil
}

func TestRunPanelShutdown(t *testing.T) {
	for _, tc := range []struct {
		name       string
		blockFirst bool
		want       []string
	}{
		{"deadline", true, []string{engine.StateWaiting}},
		{"normal", false, []string{engine.StateWaiting, engine.StateEnded}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m, _, dir, c, _ := freestyle(t)
				p := &shutdownPanelCapture{capture: c}
				if tc.blockFirst {
					release := make(chan struct{})
					p.release = release
					defer close(release) // Hold the first send until after Run returns.
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				in, done := make(chan engine.Event), make(chan error, 1)
				go func() { done <- engine.Run(ctx, m, engine.RealClock{}, in, dir, p, nil) }()
				synctest.Wait()
				if !slices.Equal(p.states, []string{engine.StateWaiting}) {
					t.Fatalf("panel before stop: got %v, want [waiting]", p.states)
				}
				in <- engine.Event{Kind: engine.EvControl, Command: "stop"}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				if !slices.Equal(p.states, tc.want) {
					t.Errorf("panel after stop: got %v, want %v", p.states, tc.want)
				}
			})
		})
	}
}
