// SPDX-License-Identifier: AGPL-3.0-only

package integration

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/bpsource"
	"github.com/rknightion/synthkit/internal/construct/graph2otel"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/runner"
	"go.yaml.in/yaml/v4"
)

func TestGraph2otelMidsizeBusinessDay(t *testing.T) {
	const dir = "../../blueprints"
	reg := runner.Catalog()
	manager := bpsource.NewManager(bpsource.Options{
		BakedDir: dir, DataDir: t.TempDir(), BlueprintNames: []string{"*"}, Registry: reg,
	})
	loaded, diags := manager.ResolveOffline()
	if len(diags) != 0 {
		t.Fatalf("wildcard load: %v", diags)
	}
	var all []*blueprint.Resolved
	for _, item := range loaded {
		all = append(all, item.Resolved)
	}
	if err := blueprint.ValidateSet(all); err != nil {
		t.Fatal(err)
	}

	logs := &duOTLPLogCapture{}
	r := runner.New(runner.Sinks{OTLPLogs: logs}, reg, runner.Options{})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})

	// Resolve source identities independently of the tenant tags on the emitted legs.
	type desk struct {
		name                string
		agents              map[string]string
		zones               map[string]bool
		answered, abandoned int
	}
	queues := map[string]*desk{}
	owners := map[string]string{}
	attendants := map[string]bool{}
	var midsize, peer string
	for _, bp := range all {
		if bp.Name != "graph2otel-midsize" && bp.Name != "graph2otel-small-tenant" {
			continue
		}
		if err := r.AddBlueprint(bp); err != nil {
			t.Fatal(err)
		}
		world, inv := midsizeReplayInventory(t, dir, bp)
		for _, account := range inv.ResourceAccounts() {
			owners[account.ID] = world.TenantID
		}
		for _, sub := range inv.Subscribers() {
			owners[sub.User.ID] = world.TenantID
		}
		for _, a := range inv.Attendants() {
			owners[a.App.ID] = world.TenantID
		}
		for _, q := range inv.Queues() {
			owners[q.App.ID] = world.TenantID
		}
		if bp.Name == "graph2otel-small-tenant" {
			peer = world.TenantID
			continue
		}
		midsize = world.TenantID
		zone := map[string]string{}
		for _, s := range world.Sites {
			zone[s.ID] = s.TimeZone
		}
		seats := map[string]bool{}
		for _, q := range inv.Queues() {
			d := &desk{name: q.App.Name, agents: map[string]string{}, zones: map[string]bool{}}
			queues[q.App.ID] = d
			for _, a := range q.Agents {
				if a.OptedIn {
					seats[a.User.ID] = true
					d.agents[a.User.UPN] = zone[a.User.SiteID]
				}
			}
		}
		if len(seats) != 9 {
			t.Fatalf("distinct staffed seats = %d, want 9", len(seats))
		}
	}
	if midsize == "" || peer == "" || midsize == peer || len(queues) != 3 {
		t.Fatal("expected distinct stock tenants and three midsize queues")
	}

	// Wednesday in winter, 09:00 to 17:00 UK time. Poll every five minutes.
	start := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	peerLegs := 0
	reports := map[string]int{}
	// Graph call IDs and VAAC conference IDs are separate namespaces.
	conferences := map[string]string{}
	for now := start; !now.After(start.Add(8 * time.Hour)); now = now.Add(5 * time.Minute) {
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		for _, res := range logs.resources {
			for _, row := range res.Records {
				a := row.Attrs
				var id string
				switch row.EventName {
				case "teams.pstn_call", "teams.direct_routing_call":
					account, _ := a["user_id"].(string)
					if owners[account] == "" || owners[account] != a["tenant_id"] {
						t.Fatalf("%s has unknown number owner or wrong tenant", row.EventName)
					}
					if owners[account] == midsize {
						reports[row.EventName]++
					}
					continue
				case "teams.call_queue_call":
					id, _ = a["queue"].(string)
				case "teams.auto_attendant_call":
					id, _ = a["auto_attendant"].(string)
				default:
					continue
				}
				if owners[id] == "" || owners[id] != a["tenant_id"] {
					t.Fatalf("%s has unknown app or wrong tenant", row.EventName)
				}
				if conference, _ := a["conference_id"].(string); conference != "" {
					if previous := conferences[conference]; previous != "" && previous != owners[id] {
						t.Fatal("voice conference crossed tenants")
					}
					conferences[conference] = owners[id]
				}
				if owners[id] == peer {
					peerLegs++
					continue
				}
				if row.EventName == "teams.auto_attendant_call" {
					if a["result"] == "transferred_to_cq" {
						attendants[id] = true
					}
					continue
				}
				d := queues[id]
				if d == nil {
					t.Fatal("queue leg has no midsize roster")
				}
				switch a["result"] {
				case "agent_joined_conference":
					agent, _ := a["agent_name"].(string)
					if d.agents[agent] == "" {
						t.Fatalf("%s answered outside its staffed roster", d.name)
					}
					d.zones[d.agents[agent]] = true
					d.answered++
				case "disconnected":
					if a["call_queue_target_type"] == "Disconnect" {
						d.abandoned++
					}
				}
			}
		}
		logs.resources = nil // RunOnce has flushed this tick.
	}
	if reports["teams.pstn_call"] == 0 || reports["teams.direct_routing_call"] == 0 {
		t.Errorf("missing midsize phone route: %v", reports)
	}
	if peerLegs == 0 || len(attendants) != 2 {
		t.Errorf("peer legs=%d midsize attendants transferring=%d", peerLegs, len(attendants))
	}
	for _, d := range queues {
		t.Logf("%s answered=%d abandoned=%d zones=%v", d.name, d.answered, d.abandoned, d.zones)
		if d.answered == 0 || d.abandoned == 0 || !d.zones["Europe/London"] || !d.zones["Europe/Berlin"] || !d.zones["Europe/Athens"] {
			t.Errorf("%s missing queue outcomes or answering zones", d.name)
		}
	}
}

func midsizeReplayInventory(t *testing.T, dir string, bp *blueprint.Resolved) (*common.World, *voicefacts.Inventory) {
	t.Helper()
	raw, err := os.ReadFile(dir + "/" + bp.Name + ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Integrations struct {
			Graph2otel struct {
				Tenant   common.TenantConfig
				Voice    voicefacts.Declaration
				Workload struct {
					Employee float64 `yaml:"employee_starts_per_seat_busy_hour"`
					Inbound  float64 `yaml:"offered_inbound_per_busy_hour"`
				} `yaml:"teams_call_workload"`
			}
		}
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	cfg := doc.Integrations.Graph2otel
	topology, err := graph2otel.ResolveDeclaration(cfg.Tenant, bp.Constructs[0].Fixtures)
	if err != nil {
		t.Fatal(err)
	}
	world := topology.NewWorld()
	inv, err := voicefacts.NewFromDeclaration(world, cfg.Voice)
	if err != nil {
		t.Fatal(err)
	}
	if bp.Name == "graph2otel-midsize" {
		w := cfg.Workload
		peak := w.Employee*float64(len(world.Users)) + w.Inbound
		if len(world.Users) != 2000 || w.Employee != .40 || w.Inbound != 9*(48.0/4) || peak >= 6000 {
			t.Fatalf("users=%d workload=%+v peak=%g", len(world.Users), w, peak)
		}
	}
	return world, inv
}
