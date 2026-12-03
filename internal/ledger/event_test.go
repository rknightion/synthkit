// SPDX-License-Identifier: AGPL-3.0-only

package ledger_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/ledger"
)

func TestNewEventGUID(t *testing.T) {
	const childEnv = "SYNTHKIT_TEST_EVENT_GUID_CHILD"
	const prefix = "event-guid="
	const batchSize = 256
	if os.Getenv(childEnv) == "1" {
		for range batchSize {
			fmt.Println(prefix + ledger.NewEventGUID())
		}
		return
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	guid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	seen := make(map[string]string, 2*batchSize)
	// Each process starts from scratch. A process-local deterministic sequence
	// might produce unique IDs within a process but must not repeat on restart.
	for _, process := range []string{"first", "reconstructed"} {
		t.Run(process, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, executable, "-test.run=^TestNewEventGUID$")
			cmd.Env = append(os.Environ(), childEnv+"=1")
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("minting subprocess: %v\n%s", err, output)
			}
			count := 0
			for line := range strings.Lines(string(output)) {
				id, ok := strings.CutPrefix(strings.TrimSpace(line), prefix)
				if !ok {
					continue
				}
				if !guid.MatchString(id) {
					t.Fatalf("%q is not a lowercase UUIDv4", id)
				}
				if prior, ok := seen[id]; ok {
					if prior == process {
						t.Fatalf("GUID %s repeated within a process", id)
					}
					t.Fatalf("GUID %s repeated across reconstruction", id)
				}
				seen[id] = process
				count++
			}
			if count != batchSize {
				t.Fatalf("minted %d GUIDs, want %d", count, batchSize)
			}
		})
	}
}
