// SPDX-License-Identifier: AGPL-3.0-only

package integration

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
)

func TestGlobalCareBusinessHours(t *testing.T) {
	data, err := os.ReadFile("../../blueprints/graph2otel-global-enterprise.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := runner.Catalog()
	resolved, err := blueprint.Load(data, reg)
	if err != nil {
		t.Fatal(err)
	}
	logs := &duOTLPLogCapture{}
	r := runner.New(runner.Sinks{OTLPLogs: logs, OTLPMetrics: &duOTLPMetricCapture{}}, reg, runner.Options{})
	if err := r.AddBlueprint(resolved); err != nil {
		t.Fatal(err)
	}

	// Wednesday 14:00 to 15:00 UTC is 15:00 in London, 16:00 in Frankfurt
	// and 10:00 in New York. Allow the reports' 15-minute publication lag.
	start := time.Date(2026, 6, 17, 14, 0, 0, 0, time.UTC)
	for _, minute := range []int{0, 30, 60, 75} {
		if err := r.RunOnce(t.Context(), start.Add(time.Duration(minute)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	r.DrainQueues(ctx)

	apps := map[string]string{}
	transfers, queues := map[string]string{}, map[string]string{}
	inbound := map[string]int{}
	for _, res := range logs.resources {
		for _, record := range res.Records {
			a := record.Attrs
			switch record.EventName {
			case "teams.auto_attendant", "teams.call_queue":
				prefix := strings.TrimPrefix(record.EventName, "teams.")
				apps[a[prefix+"_id"].(string)] = a[prefix+"_name"].(string)
			}
			if record.Time.Before(start) || !record.Time.Before(start.Add(time.Hour)) {
				continue
			}
			switch record.EventName {
			case "teams.pstn_call", "teams.direct_routing_call":
				name := a["user_display_name"].(string)
				number := a["callee_number"].(string)
				switch name {
				case "UK Reception":
					if a["call_type"] != "ucap_in" || a["connectivity_type"] != "calling_plan" || !strings.HasPrefix(number, "+441632960") {
						t.Fatal("wrong UK ingress")
					}
				case "Germany Reception", "US Reception":
					prefix, trunk := "+496990009", "sbc-emea."
					if name == "US Reception" {
						prefix, trunk = "+121255501", "sbc-americas."
					}
					if a["call_type"] != "ByotInUcap" || !strings.HasPrefix(number, prefix) || !strings.HasPrefix(a["trunk_fqdn"].(string), trunk) {
						t.Fatalf("wrong regional ingress for %s", name)
					}
					if a["successful_call"] != true {
						continue
					}
				default:
					t.Fatal("unexpected phone route")
				}
				inbound[name]++
			case "teams.auto_attendant_call":
				if a["result"] == "transferred_to_cq" {
					transfers[a["conference_id"].(string)] = a["auto_attendant"].(string)
				}
			case "teams.call_queue_call":
				queues[a["conference_id"].(string)] = a["queue"].(string)
			}
		}
	}
	legs := map[string]int{}
	for conference, queue := range queues {
		if id := transfers[conference]; id != "" && conference != "" {
			country := strings.TrimSuffix(apps[id], " Reception")
			if apps[queue] != country+" Consumer Care" {
				t.Fatal("attendant transferred outside its market")
			}
			legs[country]++
		}
	}
	for _, country := range []string{"UK", "Germany", "US"} {
		n := inbound[country+" Reception"]
		t.Logf("%s business hour: %d connected inbound reports, %d joined queue legs", country, n, legs[country])
		if n == 0 || legs[country] == 0 {
			t.Errorf("missing inbound or queue evidence for %s", country)
		}
	}
}
