// SPDX-License-Identifier: AGPL-3.0-only

package webservice

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/ledger"
)

func TestProjectBatchAppLogSessionID(t *testing.T) {
	workload, _ := buildWS(t, nil)
	now := time.Date(2026, 6, 15, 13, 0, 0, 0, time.UTC)
	const sessionID = "00000000-0000-4000-8000-000000000001"
	const downstream = "test-downstream"
	request := &ledger.Request{
		Correlation: ledger.Correlation{SessionID: sessionID},
		Start:       now,
		Duration:    20 * time.Millisecond,
		Outcome:     ledger.OutcomeServerError,
		StatusCode:  502,
		Calls:       []ledger.Call{{Kind: "service", Target: downstream, Failed: true}},
	}

	logs := &coretest.LogCapture{}
	if err := workload.ProjectBatch(t.Context(), now, coretest.World(nil, logs, nil), []*ledger.Request{request}); err != nil {
		t.Fatalf("ProjectBatch: %v", err)
	}

	seen := make(map[string]bool)
	for _, stream := range logs.Streams {
		service := stream.Labels["service_name"]
		if _, exists := stream.Labels["session_id"]; exists {
			t.Errorf("%s: session_id used as a stream label", service)
		}
		for _, line := range stream.Lines {
			seen[service] = true
			if got := line.Meta["session_id"]; got != sessionID {
				t.Errorf("%s: structured metadata session_id = %q, want %q", service, got, sessionID)
			}
			var body map[string]json.RawMessage
			if err := json.Unmarshal([]byte(line.Body), &body); err != nil {
				t.Fatalf("%s: decode app log body: %v", service, err)
			}
			if _, exists := body["session_id"]; exists {
				t.Errorf("%s: session_id present in the app log body", service)
			}
		}
	}
	for _, service := range []string{workload.Name(), downstream} {
		if !seen[service] {
			t.Errorf("no app log lines emitted for %s", service)
		}
	}
}
