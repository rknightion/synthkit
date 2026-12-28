// SPDX-License-Identifier: AGPL-3.0-only

//go:build race

package app

import "testing"

func TestRaceGateProof(t *testing.T) {
	t.Fatal("deliberate race shard failure")
}
