// SPDX-License-Identifier: AGPL-3.0-only

package redfish

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/syslog"
)

func TestFailedSyslogHandoffDoesNotConsumeFault(t *testing.T) {
	rx, err := syslog.New(syslog.Config{Receiver: "loki", Device: "test-bmc"})
	if err != nil {
		t.Fatal(err)
	}
	target := target{node: &fixture.GPUNode{}, receiver: rx}
	now := time.Unix(600, 0)
	f := faults{psu: true}
	if err := target.events(t.Context(), &core.World{}, now, f); err == nil {
		t.Fatal("missing writer accepted")
	}
	logs := &coretest.LogCapture{}
	if err := target.events(t.Context(), coretest.World(nil, logs, nil), now, f); err != nil {
		t.Fatal(err)
	}
	if len(logs.Streams) != 1 || len(logs.Streams[0].Lines) != 1 || logs.Streams[0].Lines[0].Body != "Severity: Critical, Category: System Health, MessageID: PSU0003, Message: The power input for power supply 1 is lost." {
		t.Fatalf("recovered handoff: %v", logs.Streams)
	}
}
