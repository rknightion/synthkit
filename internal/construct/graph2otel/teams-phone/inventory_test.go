// SPDX-License-Identifier: AGPL-3.0-only

package teamsphone

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestPhoneInventoryProjectsQualifiedOwnersAndIdleReserve(t *testing.T) {
	world, voice := phoneInventoryFixture(t)
	got, err := projectInventory(world, voice)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(3600, 0)
	numbers, users := projectNumbers(now, "numbers", got.numbers), projectUsers(now, "users", got.users)
	reserved := voice.Numbers()
	accounts := voice.ResourceAccounts()
	numberAttrs := func(i int, status string) map[string]any {
		return map[string]any{"id": reserved[i].ID, "telephone_number": reserved[i].E164, "snapshot_id": "numbers", "assignment_status": status}
	}
	wantSubscriber := numberAttrs(0, "userAssigned")
	wantSubscriber["assignment_target_id"], wantSubscriber["number_type"] = world.Users[0].ID, "callingPlan"
	wantApp := numberAttrs(1, "voiceApplicationAssigned")
	wantApp["assignment_target_id"], wantApp["number_type"] = accounts[0].ID, "operatorConnect"
	wantNumbers := []twin{
		{"m365.teams.phone_number", "Teams Phone number assignment", wantSubscriber},
		{"m365.teams.phone_number", "Teams Phone number assignment", wantApp},
		{"m365.teams.phone_number", "Teams Phone number assignment", numberAttrs(2, "unassigned")},
		{"m365.teams.phone_inventory_snapshot", "Teams Phone inventory poll complete", map[string]any{"collector": "teams.phone_numbers", "snapshot_id": "numbers", "entity_count": "3"}},
	}
	if !reflect.DeepEqual(numbers.logs, wantNumbers) {
		t.Fatalf("number logs: got %#v, want %#v", numbers.logs, wantNumbers)
	}
	assertGauge(t, numbers.metrics[1], "m365.teams.phone_numbers.unassigned", "{number}", []otlp.NumberPoint{{Time: now, Value: 1}})
	userAttrs := func(id, upn, kind string) map[string]any {
		return map[string]any{"id": id, "user_principal_name": upn, "snapshot_id": "users", "account_type": kind}
	}
	wantUser := userAttrs(world.Users[0].ID, world.Users[0].UPN, "user")
	wantUser["telephone_numbers"] = fmt.Sprintf(`[{"telephoneNumber":%q}]`, reserved[0].E164)
	wantAccount := userAttrs(accounts[0].ID, accounts[0].UPN, "resourceAccount")
	wantAccount["telephone_numbers"] = fmt.Sprintf(`[{"telephoneNumber":%q}]`, reserved[1].E164)
	wantUsers := []twin{
		{"m365.teams.user_configuration", "Teams Phone user configuration", wantUser},
		{"m365.teams.user_configuration", "Teams Phone user configuration", wantAccount},
		{"m365.teams.user_configuration", "Teams Phone user configuration", userAttrs(accounts[1].ID, accounts[1].UPN, "resourceAccount")},
		{"m365.teams.phone_inventory_snapshot", "Teams Phone inventory poll complete", map[string]any{"collector": "teams.user_configuration", "snapshot_id": "users", "entity_count": "3"}},
	}
	if !reflect.DeepEqual(users.logs, wantUsers) {
		t.Fatalf("user logs: got %#v, want %#v", users.logs, wantUsers)
	}
	wantDevices := []twin{{"m365.teams.sip_device", "Teams SIP device snapshot", map[string]any{
		"device_id": voice.SIPDevices()[0].ID, "device_type": "sip", "software_update_readout": "not_reported",
	}}}
	if devices := projectDevices(got.devices); !reflect.DeepEqual(devices, wantDevices) {
		t.Fatalf("device logs: got %#v, want %#v", devices, wantDevices)
	}
}

func TestPhoneAdapterRequiresQualifiedSubscriber(t *testing.T) {
	world, voice := phoneInventoryFixture(t)
	// Neither a matching UPN nor a user at the same site can replace the owner ID.
	mismatch := *world
	mismatch.Users = append([]common.User(nil), world.Users...)
	mismatch.Users[0].ID = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	got, err := projectInventory(&mismatch, voice)
	if err == nil || !strings.Contains(err.Error(), "no matching qualified owner") || !reflect.DeepEqual(got, inventory{}) {
		t.Fatalf("projected a full or partial inventory with no qualified owner: got %#v, err %v", got, err)
	}
}

func TestPhoneAdapterRequiresVoiceInventory(t *testing.T) {
	world, voice := phoneInventoryFixture(t)
	for _, tc := range []struct {
		name  string
		world *common.World
		voice *voicefacts.Inventory
	}{
		{name: "absent voice inventory", world: world},
		{name: "absent world", voice: voice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := projectInventory(tc.world, tc.voice)
			if err == nil || !strings.Contains(err.Error(), "requires the tenant world and shared voice inventory") || !reflect.DeepEqual(got, inventory{}) {
				t.Fatalf("projected inventory without both inputs: got %#v, err %v", got, err)
			}
		})
	}
}

func phoneInventoryFixture(t *testing.T) (*common.World, *voicefacts.Inventory) {
	t.Helper()
	count := 1
	world, err := common.NewWorld("voice-fixture", common.TenantConfig{UserCount: &count,
		Sites: []common.SiteConfig{{Name: "office", Country: "GB", TimeZone: "Europe/London", PhoneCount: 3}},
	})
	if err != nil {
		t.Fatal(err)
	}
	site, numbers := world.Sites[0].ID, world.PhoneRanges[0].Numbers
	voice, err := voicefacts.New(world, voicefacts.Spec{
		Numbers: []voicefacts.NumberSpec{
			{E164: numbers[0], Route: callfacts.CallingPlan, SubscriberID: world.Users[0].ID},
			{E164: numbers[1], Route: callfacts.OperatorConnect, AppKey: "numbered"},
		},
		Queues: []voicefacts.QueueSpec{
			{Key: "numbered", Name: "Example Numbered Queue", SiteID: site},
			{Key: "unnumbered", Name: "Example Unnumbered Queue", SiteID: site},
		},
		SIPDevices: []voicefacts.SIPDeviceSpec{{Key: "desk", SiteID: site}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return world, voice
}
