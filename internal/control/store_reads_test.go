// SPDX-License-Identifier: AGPL-3.0-only

package control

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/ha"
)

type pausedControlBackend struct {
	StateBackend
	entered, release chan struct{}
}

func (b *pausedControlBackend) CompareAndSwap(ctx context.Context, key Key, rev Revision, data []byte) (Revision, error) {
	if b.entered != nil {
		close(b.entered)
		<-b.release
	}
	return b.StateBackend.CompareAndSwap(ctx, key, rev, data)
}

func TestPublishedReadsDuringControlCommit(t *testing.T) {
	ctx := t.Context()
	gate := ha.AlwaysLeader{}
	file, err := NewFileBackend(FileBackendOptions{Gate: gate, Paths: map[Key]string{Control: filepath.Join(t.TempDir(), "control.json")}})
	if err != nil {
		t.Fatal(err)
	}
	backend := &pausedControlBackend{StateBackend: file}
	store, err := NewBackendStore(ctx, backend, gate, 1)
	if err != nil {
		t.Fatal(err)
	}
	kinds := []string{"ec2"}
	if _, err := store.SeedDisabledKinds(ctx, kinds); err != nil {
		t.Fatal(err)
	}
	health := store.PersistHealth()
	backend.entered, backend.release = make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := store.UpdateContext(ctx, func(st *State) { st.DisabledKinds[0] = "rds" })
		done <- err
	}()
	select {
	case <-backend.entered:
	case err := <-done:
		t.Fatalf("update returned before CAS: %v", err)
	case <-time.After(5 * time.Second):
		close(backend.release)
		t.Fatal("update never reached CAS")
	}

	read := make(chan bool, 1)
	go func() {
		snapshot, last, startup := store.Snapshot(), store.PersistHealth(), store.StartupKinds()
		read <- slices.Equal(snapshot.DisabledKinds, kinds) && last == health && slices.Equal(startup, kinds)
	}()
	select {
	case ok := <-read:
		if !ok {
			t.Error("pending commit changed published state, health or startup kinds")
		}
	case <-time.After(time.Second):
		t.Error("published reads blocked behind control persistence")
	}
	close(backend.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := store.Snapshot().DisabledKinds; !slices.Equal(got, []string{"rds"}) {
		t.Errorf("disabled kinds after commit = %v, want [rds]", got)
	}
}
