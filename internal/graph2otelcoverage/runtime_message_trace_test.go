// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"maps"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func checkMessageTrace(t *testing.T, c catalogue, reqs []requirement, metrics []otlp.MetricResource, logs []otlp.LogResource, end time.Time) {
	t.Helper()
	const event = "m365.message_trace"
	const messages, bytes = event + ".messages", event + ".bytes"
	mailboxes := map[any]bool{}
	var traceLogs []otlp.LogResource
	for _, frame := range logs {
		var rows []otlp.LogRecord
		for _, r := range frame.Records {
			switch r.EventName {
			case "m365.exchange_mailbox":
				mailboxes[r.Attrs["user_principal_name"]] = true
			case event:
				rows = append(rows, r)
			}
		}
		if len(rows) > 0 {
			frame.Records = rows
			traceLogs = append(traceLogs, frame)
		}
	}
	type series struct{ name, status string }
	want, got := map[series]float64{}, map[series]float64{}
	seen := map[string]bool{}
	var inbound, outbound bool
	for _, frame := range traceLogs {
		for _, r := range frame.Records {
			a := r.Attrs
			status, _ := a["status"].(string)
			id, _ := a["message_trace_id"].(string)
			size, _ := a["size"].(float64)
			lag := r.ObservedTime.Sub(r.Time)
			if id == "" || seen[id] || size <= 0 || !mailboxes[a["recipient_address"]] || a["ingest_transport"] != "exchange_online" ||
				a["received_time"] != r.Time.UTC().Format(time.RFC3339Nano) || r.ObservedTime.Minute()%10 != 0 || lag < 15*time.Minute || lag >= 25*time.Minute {
				t.Fatalf("invalid delivery, duplicate trace or wrong source window at %s", r.ObservedTime)
			}
			seen[id] = true
			if _, relay := a["to_ip"]; relay {
				outbound = true
				if !mailboxes[a["sender_address"]] {
					t.Fatal("relay sender outside tenant")
				}
			} else {
				inbound = true
				if mailboxes[a["sender_address"]] {
					t.Fatal("inbound sender in tenant")
				}
			}
			want[series{messages, status}]++
			want[series{bytes, status}] += size
		}
	}
	var traceMetrics []otlp.MetricResource
	interval := false
	for _, frame := range metrics {
		var items []otlp.Metric
		for _, m := range frame.Metrics {
			switch m.Name {
			case "graph2otel.collector.expected_interval":
				for _, p := range m.Numbers {
					if p.Attrs["io.m7kni.exporter.collector.name"] == event && p.Value == 600 {
						interval = true
					}
				}
			case messages, bytes:
				items = append(items, m)
				for _, p := range m.Numbers {
					if p.Time.Equal(end) {
						status, _ := p.Attrs["status"].(string)
						got[series{m.Name, status}] = p.Value
					}
				}
			}
		}
		if len(items) > 0 {
			frame.Metrics = items
			traceMetrics = append(traceMetrics, frame)
		}
	}
	if !inbound || !outbound || !interval || !maps.Equal(got, want) {
		t.Fatalf("inbound=%t outbound=%t interval=%t totals=%v want=%v", inbound, outbound, interval, got, want)
	}
	in, err := observed(c, fixtureTenant, traceMetrics, traceLogs)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, req := range reqs {
		if req.signal.family != "exchange-trace" || req.expr != nil {
			continue
		}
		count++
		t.Run("remove/"+req.id, func(t *testing.T) {
			if yes, err := in.witness(req); !yes || err != nil {
				t.Fatalf("missing registered signal: %v", err)
			}
			name := req.signal.name
			removed, err := observed(c, fixtureTenant, withoutMetric(traceMetrics, name), withoutEvent(traceLogs, name))
			if err != nil {
				t.Fatal(err)
			}
			if yes, err := removed.witness(req); yes || err != nil {
				t.Fatalf("removed signal retained witness: %v", err)
			}
		})
	}
	if count != 3 {
		t.Fatalf("tested %d message trace removals, want 3", count)
	}
}
