// SPDX-License-Identifier: AGPL-3.0-only

package m365audit_test

import (
	"maps"
	"reflect"
	"testing"
	"time"

	m365audit "github.com/rknightion/synthkit/internal/construct/graph2otel/m365-audit"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	auditTenant     = "11111111-1111-4111-8111-111111111111"
	auditMailbox    = "22222222-2222-4222-8222-222222222222"
	auditNonce      = "33333333-3333-4333-8333-333333333333"
	auditMailboxUPN = "mailbox@example.com"
)

func auditEpisode(t *testing.T, tenant, nonce string) messagefacts.Episode {
	t.Helper()
	episode, err := messagefacts.New(&common.World{
		TenantID: tenant, Domain: "example.com",
		Users: []common.User{{ID: auditMailbox, UPN: auditMailboxUPN}},
	}, nonce, nil, messagefacts.Member{TenantID: tenant, UserID: auditMailbox})
	if err != nil {
		t.Fatal(err)
	}
	return episode
}

func releaseObservation() otlp.LogRecord {
	eventTime := time.Date(2026, 1, 1, 12, 34, 56, 0, time.UTC)
	return otlp.LogRecord{
		EventName: "m365.audit", Time: eventTime, ObservedTime: eventTime.Add(time.Hour),
		Body: "QuarantineReleaseMessage by System release [Quarantine]", Severity: otlp.SeverityInfo,
		Attrs: map[string]any{
			"id":        "44444444-4444-4444-8444-444444444444",
			"operation": "QuarantineReleaseMessage", "record_type": "Quarantine",
			"service": "Quarantine", "workload": "Quarantine", "result_status": "Successful",
			"user_id": "System release", "user_key": "Quarantine", "user_type": "System",
		},
	}
}

func TestMessageAttributionPreservesAuditObservation(t *testing.T) {
	episode := auditEpisode(t, auditTenant, auditNonce)
	input := releaseObservation()
	want := releaseObservation()
	want.Attrs["network_message_id"] = string(episode.NetworkID())

	got := m365audit.WithMessageAttribution(input, auditTenant, common.TransportAuditQuery, episode.NetworkID(), episode)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("projected record = %+v, want %+v", got, want)
	}
	if !maps.Equal(input.Attrs, releaseObservation().Attrs) {
		t.Errorf("projection mutated source attributes: %v", input.Attrs)
	}
}

func TestMessageAttributionOmitsUnsupportedReference(t *testing.T) {
	episode := auditEpisode(t, auditTenant, auditNonce)
	other := auditEpisode(t, auditTenant, "55555555-5555-4555-8555-555555555555")
	key := episode.NetworkID()
	for _, tc := range []struct {
		name      string
		change    func(*otlp.LogRecord)
		tenant    string
		transport common.Transport
		source    messagefacts.NetworkMessageID
	}{
		{"missing source", nil, auditTenant, common.TransportAuditQuery, ""},
		{"another episode", nil, auditTenant, common.TransportAuditQuery, other.NetworkID()},
		{"wrong tenant", nil, "66666666-6666-4666-8666-666666666666", common.TransportAuditQuery, key},
		{"Activity feed", nil, auditTenant, common.TransportO365Activity, key},
		{"generic Graph route", nil, auditTenant, common.TransportGraph, key},
		{"mailbox access", func(r *otlp.LogRecord) {
			r.Attrs["operation"] = "MailItemsAccessed"
			r.Attrs["record_type"] = "ExchangeItemAggregated"
		}, auditTenant, common.TransportAuditQuery, key},
		{"policy metadata", func(r *otlp.LogRecord) {
			r.Attrs["record_type"] = "UpdateQuarantineMetadata"
		}, auditTenant, common.TransportAuditQuery, key},
		{"unknown operation on quarantine record", func(r *otlp.LogRecord) {
			delete(r.Attrs, "operation")
		}, auditTenant, common.TransportAuditQuery, key},
		{"unrelated event", func(r *otlp.LogRecord) {
			r.EventName = "defender.quarantine"
		}, auditTenant, common.TransportAuditQuery, key},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := releaseObservation()
			// Even exact lookalikes in other source fields are not a message reference.
			input.Attrs["release_to"] = auditMailboxUPN
			input.Attrs["object_id"] = string(key)
			if tc.change != nil {
				tc.change(&input)
			}
			want := input
			want.Attrs = maps.Clone(input.Attrs)
			input.Attrs["network_message_id"] = string(key) // A pre-populated pivot is not proof.

			got := m365audit.WithMessageAttribution(input, tc.tenant, tc.transport, tc.source, episode)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("projected record = %+v, want %+v", got, want)
			}
			if input.Attrs["network_message_id"] != string(key) {
				t.Error("projection mutated the source pivot")
			}
		})
	}
}
