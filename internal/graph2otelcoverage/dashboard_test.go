// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
)

var pinnedBoards = []struct {
	id, file, hash                          string
	panels, targets, variables, annotations int
}{
	{"teams", "graph2otel-teams.json", "0f9c43efdcc3ada41ed44d64659af13c980dd63b5eb2c767813bc200bdb3bc2a", 173, 200, 3, 0},
	{"main", "graph2otel.json", "cc6948e300eacde40d6b8cf4b0d58526fa5776e45b79979b0bffc6274c1e9860", 493, 544, 8, 1},
}

func TestPinnedDashboardDiscovery(t *testing.T) {
	for _, tc := range pinnedBoards {
		t.Run(tc.id, func(t *testing.T) {
			data := pinned(t, tc.file, tc.hash)
			d, err := readDashboard(data)
			if err != nil {
				t.Fatal(err)
			}
			if d.panels != tc.panels || len(d.targets) != tc.targets || len(d.variables) != tc.variables || len(d.annotations) != tc.annotations {
				t.Fatalf("got %d panels, %d targets, %d variable and %d annotation queries; want %d, %d, %d, %d", d.panels, len(d.targets), len(d.variables), len(d.annotations), tc.panels, tc.targets, tc.variables, tc.annotations)
			}
			if tc.id == "teams" && (d.variables[0].site != "variable/tenant" || !strings.Contains(d.variables[0].expr, "graph2otel_collector_availability")) {
				t.Fatalf("tenant picker query was not preserved: %+v", d.variables[0])
			}
			if tc.id == "main" && (d.annotations[0].lang != "loki" || !strings.Contains(d.annotations[0].expr, "graph2otel.startup")) {
				t.Fatalf("process-start annotation query was not preserved: %+v", d.annotations[0])
			}
		})
	}
}

func pinned(t *testing.T, name, wantHash string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/pinned/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != wantHash {
		t.Fatalf("%s: SHA-256 = %s, want %s", name, got, wantHash)
	}
	return data
}
