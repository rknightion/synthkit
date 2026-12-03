// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"strings"
	"testing"
)

func TestDashboardRejectsInvalidDurationBeforeWitness(t *testing.T) {
	c := pinnedCatalogue(t)
	const series = "graph2otel_collector_expected_interval_seconds"
	for _, tc := range []struct{ suffix, reason string }{
		{"[0s]", "greater than zero"},
		{"[1m1h]", "descending"},
		{"[1h1h]", "descending"},
		{"[9223372036855ms]", "out of range"},
		{"[9223372036s855ms]", "out of range"},
		{"[18446744073709551616s]", "out of range"},
		{"[1.5h]", "syntax"},
		{"[1s2]", "syntax"},
		{"[1m 2s]", "expected ]"},
		{"[1m] offset 1m1h", "descending"},
		{"[1m] offset 293y", "out of range"},
	} {
		t.Run(tc.suffix, func(t *testing.T) {
			d := dashboard{targets: []dashboardQuery{{"panel-duration/A", "Duration probe", "prometheus", "rate(" + series + tc.suffix + ")"}}}
			r, err := dashboardRequirements("teams", d, c)
			if len(r) != 0 || err == nil || !strings.Contains(err.Error(), "panel-duration/A (Duration probe)") || !strings.Contains(err.Error(), tc.reason) {
				t.Errorf("invalid duration returned %d requirements and %v; want planning error containing %q", len(r), err, tc.reason)
			}
		})
	}
}

func TestDashboardRetainsValidRangeAndOffsetDurations(t *testing.T) {
	const series = "graph2otel_collector_expected_interval_seconds"
	for _, tc := range []struct{ window, offset string }{
		{"1w2d3h4m5s6ms", "0s"},
		{"9223372036s854ms", "-1h30m"},
		{"0h1m", "0"},
		{"$__range", "$__interval"},
		{"$__rate_interval", "1m"},
	} {
		t.Run(tc.window+"/"+tc.offset, func(t *testing.T) {
			x, err := parseQuery("prometheus", "rate("+series+"["+tc.window+"] offset "+tc.offset+")")
			if err != nil {
				t.Fatal(err)
			}
			if x.args[0].window != tc.window || x.args[0].offset != tc.offset {
				t.Fatalf("duration plan lost window %s or offset %s", tc.window, tc.offset)
			}
		})
	}
	if _, err := parseQuery("loki", `count_over_time({service_name="graph2otel"} | event_name="teams.network_site" [$__auto])`); err != nil {
		t.Fatalf("Loki $__auto stopped being admitted: %v", err)
	}
}
