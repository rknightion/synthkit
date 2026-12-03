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
	{"teams", "graph2otel-teams.json", "f6f2a20861dcfad32a25f4c375d4c1a20bdf26b4e4e9aab3fad469f1ad392a4c", 173, 200, 3, 0},
	{"main", "graph2otel.json", "815af62448b36b7068346b67554618b5df6ae3ac0accb1e6b7428e0289da74ec", 488, 539, 8, 1},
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
