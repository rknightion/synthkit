// SPDX-License-Identifier: AGPL-3.0-only

package devicefacts_test

import (
	"regexp"
	"slices"
	"testing"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
)

func testWorld(t *testing.T, tenant string, count int) *common.World {
	t.Helper()
	w, err := common.NewWorld("device-roster-proof", common.TenantConfig{
		ID: tenant, UserCount: &count,
		Sites: []common.SiteConfig{
			{Name: "site-a", Country: "GB", TimeZone: "Europe/London"},
			{Name: "site-b", Country: "GB", TimeZone: "Europe/London"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func roster(t *testing.T, w *common.World, count int) []devicefacts.Device {
	t.Helper()
	rows, err := devicefacts.NewRoster(w, count)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != count {
		t.Fatalf("roster has %d rows, want %d", len(rows), count)
	}
	return rows
}

func TestRosterIdentityDomains(t *testing.T) {
	// Change only the tenant ID: declaration seed, census, names and site IDs
	// coincide. The three product identifiers must still be tenant scoped.
	w := testWorld(t, "00000000-0000-8000-8000-000000000001", 32)
	other := testWorld(t, "00000000-0000-8000-8000-000000000002", 32)
	rows := roster(t, w, 32)
	if again := roster(t, testWorld(t, w.TenantID, 32), 32); !slices.Equal(rows, again) {
		t.Fatal("rebuilt world changed the roster")
	}
	guid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-8[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	machine := regexp.MustCompile(`^[0-9a-f]{40}$`)
	seen := make(map[string]bool)
	for _, cohort := range [][]devicefacts.Device{rows, roster(t, other, 32)} {
		for i, d := range cohort {
			ids := []string{string(d.IntuneID), string(d.EntraID), string(d.DefenderID)}
			if !guid.MatchString(ids[0]) || !guid.MatchString(ids[1]) || !machine.MatchString(ids[2]) {
				t.Fatalf("row %d has unexpected ID shapes: %q", i, ids)
			}
			for _, id := range ids {
				if seen[id] || id == w.Users[i].ID || id == w.Users[i].SiteID {
					t.Fatalf("row %d reuses identifier %q", i, id)
				}
				seen[id] = true
			}
		}
	}
	// Distinct product keys describe one row and one existing user/site pair.
	// A smaller cohort or a separate projection can resolve the same device.
	shorter := roster(t, w, 4)
	if !slices.Equal(shorter, rows[:4]) {
		t.Fatal("changing the count reassigned an existing device")
	}
	byMachine := make(map[devicefacts.DefenderMachineID]devicefacts.Device)
	for i, d := range rows {
		u := w.Users[i]
		if d.UserID != u.ID || d.SiteID != u.SiteID || d.SiteID != w.Sites[i%2].ID || d.Name != identity.New(w.Seed).DeviceName(uint64(i)) {
			t.Fatalf("row %d did not preserve its world user, site and fictional name", i)
		}
		byMachine[d.DefenderID] = d
	}
	for _, d := range shorter {
		if byMachine[d.DefenderID] != d {
			t.Fatal("Defender machine lookup did not resolve to the same synthetic device and Intune/Entra keys")
		}
	}
	// Consumers own their returned slice, not the world or another projection.
	shorter[0] = devicefacts.Device{}
	if !slices.Equal(rows[:4], roster(t, w, 4)) {
		t.Fatal("editing a result contaminated a different projection")
	}
}

func TestRosterCountAdmission(t *testing.T) {
	w := testWorld(t, "", 2)
	malformed := *w
	malformed.TenantID = ""
	tooLarge := *w
	tooLarge.Users = make([]common.User, devicefacts.MaxDevices+1)
	for _, tc := range []struct {
		name  string
		world *common.World
		count int
	}{
		{"invalid tenant", &malformed, 1},
		{"above allocation ceiling", &tooLarge, len(tooLarge.Users)},
		{"above user count", w, 3},
		{"negative", w, -1},
		{"missing world", nil, 1},
	} {
		rows, err := devicefacts.NewRoster(tc.world, tc.count)
		if err == nil || len(rows) != 0 {
			t.Fatalf("%s: got %d rows, err=%v; want rejection without rows", tc.name, len(rows), err)
		}
	}
	roster(t, w, 0)
	roster(t, testWorld(t, w.TenantID, 0), 0)
	roster(t, w, len(w.Users))
}
