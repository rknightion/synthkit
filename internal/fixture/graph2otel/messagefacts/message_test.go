// SPDX-License-Identifier: AGPL-3.0-only

package messagefacts_test

import (
	"strings"
	"testing"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
)

const nonce = "00000000-0000-4000-8000-000000000001"

func mailWorld(t *testing.T, tenantID string) *common.World {
	t.Helper()
	count := 4
	// Reuse the seed and domain so a different tenant cannot pass by virtue of
	// getting different mailbox IDs or addresses from the shared world.
	world, err := common.NewWorld("fictional-mail", common.TenantConfig{
		ID: tenantID, Domain: "mail.example.org", UserCount: &count,
	})
	if err != nil {
		t.Fatal(err)
	}
	return world
}

func member(world *common.World, index int) messagefacts.Member {
	return messagefacts.Member{TenantID: world.TenantID, UserID: world.Users[index].ID}
}

func TestEpisodeKeepsSourceIDsSeparate(t *testing.T) {
	world := mailWorld(t, "")
	sender := member(world, 0)
	first, second := member(world, 1), member(world, 2)
	e, err := messagefacts.New(world, nonce, &sender, second, first)
	if err != nil {
		t.Fatal(err)
	}
	rows := e.Deliveries()
	if e.Sender().Address != world.Users[0].UPN || e.Sender().UserID != sender.UserID ||
		len(rows) != 2 || rows[0].Recipient.Address != world.Users[2].UPN || rows[0].Recipient.UserID != second.UserID ||
		rows[1].Recipient.Address != world.Users[1].UPN || rows[1].Recipient.UserID != first.UserID {
		t.Fatalf("episode did not preserve the selected world mailboxes: sender=%+v deliveries=%+v", e.Sender(), rows)
	}
	internet, network := e.InternetID(), e.NetworkID()
	left, right, ok := strings.Cut(string(internet), "@")
	if !ok || !strings.HasPrefix(left, "<") || len(left) <= 1 || right != world.Domain+">" {
		t.Fatalf("not a synthetic Internet Message-ID at the sender domain: %q", internet)
	}
	for _, id := range []string{string(network), string(rows[0].TraceID), string(rows[1].TraceID)} {
		if common.CanonicalTenantID(id) != id || id == "" {
			t.Fatalf("expected a GUID-shaped synthetic provider ID, got %q", id)
		}
	}
	if string(network) == string(rows[0].TraceID) || string(network) == string(rows[1].TraceID) || rows[0].TraceID == rows[1].TraceID {
		t.Fatal("network and per-recipient trace IDs alias")
	}
	if !e.MatchesNetwork(world.TenantID, network) || !e.MatchesInternet(world.TenantID, internet) {
		t.Fatal("episode did not recognise its own pivot keys")
	}
	if e.MatchesNetwork(world.TenantID, messagefacts.NetworkMessageID(rows[0].TraceID)) ||
		e.MatchesNetwork(world.TenantID, messagefacts.NetworkMessageID(internet)) ||
		e.MatchesInternet(world.TenantID, messagefacts.InternetMessageID(network)) {
		t.Fatal("episode recognised an ID from the wrong source namespace")
	}
	// A recipient-order change must not change the episode or the provider ID
	// associated with a particular recipient.
	again, err := messagefacts.New(world, nonce, &sender, first, second)
	if err != nil || again.InternetID() != internet || again.NetworkID() != network ||
		again.Deliveries()[0] != rows[1] || again.Deliveries()[1] != rows[0] {
		t.Fatalf("rebuilding the same facts shifted the IDs: %v", err)
	}
	rows[0] = messagefacts.Delivery{}
	if got, ok := e.Delivery(second); !ok || got != again.Deliveries()[1] {
		t.Fatal("mutating the result of Deliveries changed the passive episode")
	}
}

func TestEpisodeRejectsWrongTenantAndUnknownIDs(t *testing.T) {
	world := mailWorld(t, "00000000-0000-4000-8000-000000000010")
	foreign := mailWorld(t, "00000000-0000-4000-8000-000000000020")
	sender, foreignSender := member(world, 0), member(foreign, 0)
	recipient, foreignRecipient := member(world, 1), member(foreign, 1)
	if recipient.UserID != foreignRecipient.UserID || world.Users[1].UPN != foreign.Users[1].UPN {
		t.Fatal("fixture must reuse the directory ID and address under different tenants")
	}
	e, err := messagefacts.New(world, nonce, &sender, recipient)
	if err != nil {
		t.Fatal(err)
	}
	other, err := messagefacts.New(foreign, nonce, &foreignSender, foreignRecipient)
	if err != nil {
		t.Fatal(err)
	}
	later, err := messagefacts.New(world, "00000000-0000-4000-8000-000000000002", &sender, recipient)
	if err != nil {
		t.Fatal(err)
	}
	for _, unrelated := range []messagefacts.Episode{other, later} {
		if unrelated.NetworkID() == e.NetworkID() || unrelated.InternetID() == e.InternetID() ||
			unrelated.Deliveries()[0].TraceID == e.Deliveries()[0].TraceID {
			t.Error("message identity leaked between tenants or episodes")
		}
		if e.MatchesNetwork(world.TenantID, unrelated.NetworkID()) || e.MatchesInternet(world.TenantID, unrelated.InternetID()) {
			t.Error("unrelated ID resolved in this episode")
		}
	}
	if e.MatchesNetwork(foreign.TenantID, e.NetworkID()) || e.MatchesInternet(foreign.TenantID, e.InternetID()) {
		t.Error("real pivot ID resolved under a foreign tenant")
	}
	unknown := messagefacts.Member{TenantID: world.TenantID, UserID: nonce}
	for _, notRecipient := range []messagefacts.Member{foreignRecipient, member(world, 2), unknown} {
		if _, ok := e.Delivery(notRecipient); ok {
			t.Error("non-recipient resolved to a delivery")
		}
	}
	for _, test := range []struct {
		name      string
		sender    messagefacts.Member
		recipient messagefacts.Member
	}{
		{"foreign sender", foreignSender, recipient},
		{"foreign recipient", sender, foreignRecipient},
		{"unknown sender", unknown, recipient},
		{"unknown recipient", sender, unknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := messagefacts.New(world, nonce, &test.sender, test.recipient); err == nil {
				t.Fatal("non-member admitted to email episode")
			}
		})
	}
}

func TestEpisodeBoundsAndReservedSender(t *testing.T) {
	count := messagefacts.MaxRecipients + 1
	world, err := common.NewWorld("fictional-bounded-mail", common.TenantConfig{Domain: "example.net", UserCount: &count})
	if err != nil {
		t.Fatal(err)
	}
	members := make([]messagefacts.Member, count)
	for i := range members {
		members[i] = member(world, i)
	}
	e, err := messagefacts.New(world, nonce, nil, members[:len(members)-1]...)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Deliveries()) != count-1 || e.Sender().UserID != "" || !strings.HasSuffix(e.Sender().Address, "@example.org") ||
		!strings.HasSuffix(string(e.InternetID()), "@example.org>") {
		t.Fatalf("inbound episode has the wrong mailbox or fan-out: %+v", e.Sender())
	}
	for _, invalid := range [][]messagefacts.Member{nil, members, {members[0], members[0]}} {
		if _, err := messagefacts.New(world, nonce, nil, invalid...); err == nil {
			t.Errorf("invalid recipient list accepted (length %d)", len(invalid))
		}
	}
	if _, err := messagefacts.New(world, "", nil, members[0]); err == nil {
		t.Error("accepted an empty nonce")
	}
	unsafe := *world
	unsafe.Domain = "mail.invalid"
	if _, err := messagefacts.New(&unsafe, nonce, nil, members[0]); err == nil {
		t.Error("accepted a domain outside the reserved example domains")
	}
	unsafe = *world
	unsafe.Users = append([]common.User(nil), world.Users...)
	unsafe.Users[0].UPN = "fictional@mail.invalid"
	if _, err := messagefacts.New(&unsafe, nonce, nil, members[0]); err == nil {
		t.Error("accepted a recipient mailbox outside the world domain")
	}
	oversized := *world
	oversized.Users = make([]common.User, 50_001)
	copy(oversized.Users, world.Users)
	if _, err := messagefacts.New(&oversized, nonce, nil, members[0]); err == nil {
		t.Error("accepted a census larger than the admitted synthetic world ceiling")
	}
}
