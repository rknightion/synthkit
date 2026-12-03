// SPDX-License-Identifier: AGPL-3.0-only

// Package messagefacts describes the identities of a fictional mail episode.
// It provides no mail content, events, timing, transport or delivery verdicts.
package messagefacts

import (
	"errors"
	"net/mail"
	"slices"
	"strings"

	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

// Member names a mailbox by tenant and directory user ID, not by address.
type Member struct{ TenantID, UserID string }

// Mailbox is a synthetic address. An external sender has no directory user ID.
type Mailbox struct{ UserID, Address string }

// InternetMessageID is the RFC 5322 Message-ID used by Exchange trace, Defender
// EmailEvents, post-delivery and quarantine in graph2otel 752c2ae.
type InternetMessageID string

// NetworkMessageID is the separate tenant-local key used by Defender mail
// records and message-specific Graph quarantine audit, not Exchange trace.
type NetworkMessageID string

// MessageTraceID is the provider's Get-MessageTraceV2 ID, not a message pivot.
type MessageTraceID string

// Delivery is one recipient's identity and trace key, not a delivery outcome.
type Delivery struct {
	Recipient Mailbox
	TraceID   MessageTraceID
}

// Episode holds one tenant's exact mail facts for consumers that already know
// they are observing the same fictional episode.
type Episode struct {
	tenantID   string
	internetID InternetMessageID
	networkID  NetworkMessageID
	sender     Mailbox
	deliveries []Delivery
}

// MaxRecipients bounds a single fictional episode, not a provider limit.
const MaxRecipients = 8

// This adapter admits up to the shared topology's current census ceiling.
const maxWorldUsers = 50_000

// New resolves one episode against a shared synthetic world. A nil sender
// selects a fictional external sender; recipients must be tenant members.
// The caller supplies one fresh non-zero GUID per new episode and shares it
// across projections. Reconstructing with the same inputs preserves the facts;
// a world seed or a recurring tick key is not a fresh episode nonce.
func New(world *common.World, nonce string, sender *Member, recipients ...Member) (Episode, error) {
	if world == nil || !canonicalGUID(world.TenantID) || !exampleDomain(world.Domain) {
		return Episode{}, errors.New("mail episode requires a synthetic tenant world")
	}
	if len(world.Users) > maxWorldUsers {
		return Episode{}, errors.New("mail episode tenant census is out of bounds")
	}
	if !canonicalGUID(nonce) {
		return Episode{}, errors.New("mail episode requires a canonical non-zero GUID nonce")
	}
	if len(recipients) == 0 || len(recipients) > MaxRecipients {
		return Episode{}, errors.New("mail episode recipient count is out of bounds")
	}
	members := make(map[string]Mailbox, len(recipients)+1)
	for _, r := range recipients {
		if r.TenantID != world.TenantID || !canonicalGUID(r.UserID) {
			return Episode{}, errors.New("mail recipient must reference a directory user in this tenant")
		}
		if _, duplicate := members[r.UserID]; duplicate {
			return Episode{}, errors.New("mail episode has duplicate recipients")
		}
		members[r.UserID] = Mailbox{}
	}
	if sender != nil {
		if sender.TenantID != world.TenantID || !canonicalGUID(sender.UserID) {
			return Episode{}, errors.New("mail sender must reference a directory user in this tenant")
		}
		members[sender.UserID] = Mailbox{}
	}
	for _, u := range world.Users {
		if len(u.ID) != 36 {
			continue
		}
		if previous, wanted := members[u.ID]; wanted {
			if previous.Address != "" || !mailboxAt(u.UPN, world.Domain) {
				return Episode{}, errors.New("mail episode requires unique synthetic world mailboxes")
			}
			members[u.ID] = Mailbox{UserID: u.ID, Address: u.UPN}
		}
	}

	for _, m := range members {
		if m.Address == "" {
			return Episode{}, errors.New("mail participant is not in this tenant's directory")
		}
	}

	e := Episode{tenantID: world.TenantID}
	senderDomain := world.Domain
	if sender == nil {
		senderDomain = "example.net"
		if senderDomain == world.Domain {
			senderDomain = "example.org"
		}
		e.sender.Address = "external-" + world.TenantID + "@" + senderDomain
	} else {
		e.sender = members[sender.UserID]
	}
	e.internetID = InternetMessageID("<" + fixture.HexID(world.TenantID, 32, "mail", "internet", nonce) + "@" + senderDomain + ">")
	e.networkID = NetworkMessageID(mailGUID(world.TenantID, "network", nonce, ""))
	e.deliveries = make([]Delivery, 0, len(recipients))
	for _, r := range recipients {
		e.deliveries = append(e.deliveries, Delivery{
			Recipient: members[r.UserID],
			TraceID:   MessageTraceID(mailGUID(world.TenantID, "trace", nonce, r.UserID)),
		})
	}
	return e, nil
}

// Sender returns the episode's sender mailbox.
func (e Episode) Sender() Mailbox { return e.sender }

// Deliveries returns one trace identity per recipient in input order, as a copy.
func (e Episode) Deliveries() []Delivery { return slices.Clone(e.deliveries) }

// Delivery returns the trace identity for a selected recipient in this tenant.
func (e Episode) Delivery(recipient Member) (Delivery, bool) {
	if recipient.TenantID != e.tenantID {
		return Delivery{}, false
	}
	for _, d := range e.deliveries {
		if d.Recipient.UserID == recipient.UserID {
			return d, true
		}
	}
	return Delivery{}, false
}

// InternetID returns the header identifier shared by the episode's recipients.
func (e Episode) InternetID() InternetMessageID { return e.internetID }

// NetworkID returns the Defender mail identifier shared by the episode's recipients.
func (e Episode) NetworkID() NetworkMessageID { return e.networkID }

// MatchesInternet reports an exact header-ID match within this tenant.
func (e Episode) MatchesInternet(tenantID string, id InternetMessageID) bool {
	return tenantID == e.tenantID && id != "" && e.internetID == id
}

// MatchesNetwork reports an exact network-ID match within this tenant.
func (e Episode) MatchesNetwork(tenantID string, id NetworkMessageID) bool {
	return tenantID == e.tenantID && id != "" && e.networkID == id
}

func canonicalGUID(id string) bool { return id != "" && common.CanonicalTenantID(id) == id }

func exampleDomain(domain string) bool {
	if len(domain) > 253 {
		return false
	}
	for _, reserved := range []string{"example.com", "example.net", "example.org"} {
		if domain == reserved || strings.HasSuffix(domain, "."+reserved) {
			return true
		}
	}
	return false
}

func mailboxAt(address, domain string) bool {
	if len(address) > 254 {
		return false
	}
	parsed, err := mail.ParseAddress(address)
	return err == nil && parsed.Address == address && strings.HasSuffix(address, "@"+domain)
}

func mailGUID(tenantID, namespace, nonce, userID string) string {
	h := fixture.HexID(tenantID, 32, "mail", namespace, nonce, userID)
	// UUIDv8. Keep the synthetic network and trace spaces disjoint even
	// when a caller compares the raw strings instead of the Go types.
	prefix := "0"
	if namespace == "trace" {
		prefix = "1"
	}
	return prefix + h[1:8] + "-" + h[8:12] + "-8" + h[13:16] + "-8" + h[17:20] + "-" + h[20:]
}
