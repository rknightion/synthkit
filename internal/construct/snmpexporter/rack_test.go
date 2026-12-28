// SPDX-License-Identifier: AGPL-3.0-only

package snmpexporter

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core/coretest"
)

func TestRackFeedTransfer(t *testing.T) {
	a := target{Device: Device{ID: "a", peer: "b"}}
	b := target{Device: Device{ID: "b", peer: "a"}}
	now := time.Unix(0, 0)
	e, err := build(&Config{Devices: []Device{{ID: "a", Modules: []string{"infrapower_pdu"}, Location: "dry"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Tick(t.Context(), now, coretest.World(nil, nil, nil)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		scope string
		want  float64
	}{{"feed:a", 2000}, {"feed:b", 0}, {"", 1000}, {"feed:other", 1000}} {
		eval := func(_ time.Time, mode, key string) (bool, float64) {
			return mode == "pdu_near_limit" && (tc.scope == "" || key == tc.scope), 1
		}
		// Below the current target, the transfer cannot invent extra watts.
		x, y := a.feedPower(now, eval, 2000), b.feedPower(now, eval, 2000)
		if x != tc.want || x+y != 2000 {
			t.Fatalf("scope %q: %g + %g", tc.scope, x, y)
		}
	}
}
