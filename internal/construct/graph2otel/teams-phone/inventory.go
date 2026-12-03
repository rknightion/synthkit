// SPDX-License-Identifier: AGPL-3.0-only

package teamsphone

import (
	"fmt"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
)

type inventory struct {
	numbers []numberRow
	users   []userRow
	devices []deviceRow
}

// projectInventory prepares phone rows from resolved facts only. It does not
// register a collector, run a poll or infer optional source fields.
func projectInventory(world *common.World, voice *voicefacts.Inventory) (inventory, error) {
	if world == nil || voice == nil {
		return inventory{}, fmt.Errorf("teams-phone requires the tenant world and shared voice inventory")
	}
	numbers, accounts, devices := voice.Numbers(), voice.ResourceAccounts(), voice.SIPDevices()
	inv := inventory{
		numbers: make([]numberRow, 0, len(numbers)),
		users:   make([]userRow, 0, len(world.Users)+len(accounts)),
		devices: make([]deviceRow, 0, len(devices)),
	}
	// Match by owner kind as well as ID. An app's configuration object is
	// not its addressable resource account and does not belong in this map.
	owners := make(map[voicefacts.Assignment]int, cap(inv.users))
	for _, user := range world.Users {
		owners[voicefacts.Assignment{Kind: voicefacts.SubscriberAssignment, TargetID: user.ID}] = len(inv.users)
		inv.users = append(inv.users, userRow{id: user.ID, upn: user.UPN, accountType: "user"})
	}
	for _, account := range accounts {
		owners[voicefacts.Assignment{Kind: voicefacts.ResourceAccountAssignment, TargetID: account.ID}] = len(inv.users)
		inv.users = append(inv.users, userRow{id: account.ID, upn: account.UPN, accountType: "resourceAccount"})
	}
	for _, number := range numbers {
		row := numberRow{id: number.ID, telephone: number.E164, status: "unassigned"}
		switch number.Route {
		case callfacts.CallingPlan:
			row.numberType = "callingPlan"
		case callfacts.DirectRouting:
			row.numberType = "directRouting"
		case callfacts.OperatorConnect:
			row.numberType = "operatorConnect"
		}
		if assignment := number.Assignment; assignment.Kind != voicefacts.Unassigned {
			idx, ok := owners[assignment]
			if !ok {
				return inventory{}, fmt.Errorf("teams-phone number %s has no matching qualified owner", number.ID)
			}
			row.target = assignment.TargetID
			switch assignment.Kind {
			case voicefacts.SubscriberAssignment:
				row.status = "userAssigned"
			case voicefacts.ResourceAccountAssignment:
				row.status = "voiceApplicationAssigned"
			}
			inv.users[idx].telephoneNumbers = []telephoneAssignment{{Telephone: number.E164}}
		}
		inv.numbers = append(inv.numbers, row)
	}
	for _, device := range devices {
		inv.devices = append(inv.devices, deviceRow{id: device.ID})
	}
	return inv, nil
}
