// SPDX-License-Identifier: AGPL-3.0-only

package m365audit

import (
	"maps"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// WithMessageAttribution projects the shared network message key on an existing
// synthetic audit observation. The caller supplies the same tenant and transport
// it will emit under, and sourceID from the observation's explicit message
// reference (empty if absent). The episode alone is not source evidence.
// This function owns network_message_id and leaves all other fields untouched.
func WithMessageAttribution(record otlp.LogRecord, tenant string, transport common.Transport, sourceID messagefacts.NetworkMessageID, episode messagefacts.Episode) otlp.LogRecord {
	const key = "network_message_id"
	// The pinned Graph Audit Query mapper reads auditData.NetworkMessageId;
	// its quarantine release sample witnesses this operation and record type.
	// Activity does not map that field. Do not generalise to policy operations
	// or use the actor, release destination, or object ID as a message reference.
	if transport == common.TransportAuditQuery && record.EventName == "m365.audit" &&
		record.Attrs["record_type"] == "Quarantine" && record.Attrs["operation"] == "QuarantineReleaseMessage" &&
		episode.MatchesNetwork(tenant, sourceID) {
		record.Attrs = maps.Clone(record.Attrs)
		record.Attrs[key] = string(episode.NetworkID())
	} else if _, exists := record.Attrs[key]; exists {
		record.Attrs = maps.Clone(record.Attrs)
		delete(record.Attrs, key)
	}
	return record
}
