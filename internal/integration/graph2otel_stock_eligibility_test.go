// SPDX-License-Identifier: AGPL-3.0-only

package integration

import (
	"path/filepath"
	"testing"
)

func TestGraph2otelStockEntraAndExchangeEligibility(t *testing.T) {
	for _, stock := range []struct {
		name          string
		mailboxes     int
		processWriter bool
	}{
		{"graph2otel-small-tenant", 72, true},
		{"graph2otel-midsize", 2000, false},
		{"graph2otel-global-enterprise", 22000, false},
	} {
		t.Run(stock.name, func(t *testing.T) {
			capture := duRun(t, filepath.Join("..", "..", "blueprints", stock.name+".yaml"))
			logs := map[[2]string]int{}
			for _, res := range capture.otlpLogs.resources {
				for _, record := range res.Records {
					transport, _ := record.Attrs["ingest_transport"].(string)
					logs[[2]string{record.EventName, transport}]++
				}
			}
			for _, key := range [][2]string{{"entra.signin", "graph"}, {"entra.signin", "blob"}, {"entra.graph_activity", "blob"}} {
				if logs[key] == 0 {
					t.Errorf("stock native logs missing %s via %s", key[0], key[1])
				}
			}
			if got := logs[[2]string{"m365.exchange_mailbox", "exchange_online"}]; got != stock.mailboxes {
				t.Errorf("stock native mailbox records = %d, want %d", got, stock.mailboxes)
			}
			metrics := map[string]int{}
			for _, res := range capture.otlpMetrics.resources {
				for _, metric := range res.Metrics {
					metrics[metric.Name]++
				}
			}
			for _, name := range []string{"entra.signin.count", "entra.graph_activity.request.duration", "m365.exchange.mailboxes"} {
				if metrics[name] == 0 {
					t.Errorf("stock native metric missing %s", name)
				}
			}
			for _, name := range []string{"graph2otel.build_info", "graph2otel.series.total"} {
				if got := metrics[name] > 0; got != stock.processWriter {
					t.Errorf("stock process metric %s present = %t, want %t", name, got, stock.processWriter)
				}
			}
		})
	}
}
