// SPDX-License-Identifier: AGPL-3.0-only

package selfobsexporter

import (
	"fmt"
	"time"
)

// RunResult is the scheduler's reconciled classification of a completed run.
type RunResult string

const (
	RunEmpty   RunResult = "empty"
	RunSuccess RunResult = "success"
	RunPartial RunResult = "partial"
	RunFailure RunResult = "failure"
)

// RecordCounts is the collector's immutable logical source-record snapshot.
type RecordCounts struct {
	Fetched, Mapped, Emitted, Deduped, Filtered, Dropped, Errored uint64
}

// CompletedPoll is supplied only for a witnessed source poll, not a configured interval.
type CompletedPoll struct {
	Attribution Attribution
	FinishedAt  time.Time
	Result      RunResult
	Records     RecordCounts
}

const (
	sourceRecords      = "graph2otel.ingest.source_records"
	recordOutcomes     = "graph2otel.record.outcomes"
	collectionOutcomes = "graph2otel.collection.outcomes"
)

// ObservePoll adds one scheduler completion to cumulative outcome counters.
// The scheduler owns classification and reconciliation; do not reconstruct
// its source counts from logs or discard mismatched counts from a failed run.
func (p *Projection) ObservePoll(poll CompletedPoll) error {
	a := poll.Attribution
	if !a.valid() || p.start.IsZero() || poll.FinishedAt.Before(p.start) {
		return fmt.Errorf("graph2otel poll: missing collector attribution or invalid completion time")
	}
	switch poll.Result {
	case RunEmpty, RunSuccess, RunPartial, RunFailure:
	default:
		return fmt.Errorf("graph2otel poll: unsupported result %q", poll.Result)
	}

	// The source records counter receives the same fetched value even when
	// zero; individual outcomes with zero observations have no point.
	r := poll.Records
	add := map[counterKey]uint64{
		{sourceRecords, a.CollectorSource, a.TrafficClass, ""}:           r.Fetched,
		{collectionOutcomes, a.CollectorSource, "", string(poll.Result)}: 1,
	}
	for _, outcome := range []struct {
		name  string
		count uint64
	}{
		{"fetched", r.Fetched}, {"mapped", r.Mapped}, {"emitted", r.Emitted}, {"deduped", r.Deduped},
		{"filtered", r.Filtered}, {"dropped", r.Dropped}, {"errored", r.Errored},
	} {
		if outcome.count != 0 {
			add[counterKey{recordOutcomes, a.CollectorSource, "", outcome.name}] = outcome.count
		}
	}
	return p.addCounters(add)
}

// Window collectors without a checkpoint start cold (collector/scheduler.go).
// These are the logpipeline, jobpipeline, o365pipeline and direct window
// implementations in the pinned collectors. Blob-offset polls are separate.
func windowCollector(name string) bool {
	switch name {
	case "entra.agent_risk_detections", "entra.directory_audits", "entra.network_access_traffic",
		"entra.provisioning", "entra.risk_detections", "entra.security_alerts", "entra.security_incidents",
		"entra.signins.interactive", "entra.service_principal_risk_detections",
		"intune.audit_events", "intune.autopilot_events", "intune.enrollment_events",
		"m365.activity", "m365.unified_audit", "m365.message_trace", "mdca.discovery_parse",
		"teams.call_records", "teams.pstn_calls", "teams.direct_routing_calls", "teams.voice_apps":
		return true
	}
	return false
}
