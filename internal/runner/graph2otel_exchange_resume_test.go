// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestGraph2otelExchangeResumeLogHandoffs(t *testing.T) {
	const name = "exchange-resume"
	const tenant = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	reg := Catalog()
	bp := loadGraph2otelCase(t, reg, name, "", `    tenant:
      id: `+tenant+`
      domain: tenant.example.com
      user_count: 2
      sites: [{name: office, country: GB, time_zone: UTC}]
    exchange_config: {enabled: true}
    selfobs_collectors: {enabled: true}
    selfobs_exporter: {enabled: true}
`)
	metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
	metrics.Capture, logs.Capture = true, true
	r := New(Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	if err := r.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var read int
	collectors := map[string]string{
		"m365.exchange_accepted_domain":          "m365.exchange_accepted_domains",
		"m365.exchange_dkim_config":              "m365.exchange_dkim",
		"m365.exchange_audit_config":             "m365.exchange_audit_config",
		"m365.exchange_org_config":               "m365.exchange_org_config",
		"m365.exchange_connector":                "m365.exchange_connectors",
		"m365.exchange_mailbox":                  "m365.exchange_mailboxes",
		"m365.exchange_transport_rule":           "m365.exchange_transport_rules",
		"m365.exchange_audit_bypass":             "m365.exchange_audit_bypass",
		"m365.exchange_connection_filter_policy": "m365.exchange_connection_filter",
		"m365.exchange_outbound_spam_policy":     "m365.exchange_outbound_spam",
		"m365.exchange_remote_domain":            "m365.exchange_remote_domains",
		"m365.inbox_rule":                        "m365.inbox_rules",
		"m365.mailbox_delegation":                "m365.mailbox_delegation",
		"m365.mailbox_usage":                     "m365.mailbox_usage",
	}
	transport := func(c string) string {
		if c == "m365.mailbox_usage" {
			return "graph"
		}
		return "exchange_online"
	}
	var firstLogs, firstPoll map[string]float64
	want := map[string]float64{}
	// At six hours both inventory and reports are due again.
	for i, minute := range []int{0, 1, 2, 3, 360} {
		if minute == 1 || minute == 2 {
			if _, err := r.SetGraph2otelArea(t.Context(), name, "exchange-config", minute == 2); err != nil {
				t.Fatal(err)
			}
		}
		now := start.Add(time.Duration(minute) * time.Minute)
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		frames := logs.Captured()
		fresh := map[string]float64{}
		for _, frame := range frames[read:] {
			for _, rec := range frame.Records {
				if i == 0 && rec.EventName == "graph2otel.startup" {
					continue
				}
				c := collectors[rec.EventName]
				if c == "" || !rec.ObservedTime.Equal(now) || rec.Attrs["tenant_id"] != tenant || rec.Attrs["ingest_transport"] != transport(c) {
					t.Fatalf("minute %d: unexpected offer %s from %v", minute, rec.EventName, rec.Attrs["ingest_transport"])
				}
				fresh[c]++
				want[c]++
			}
		}
		read = len(frames)
		switch minute {
		case 0:
			firstLogs = fresh
			if fresh["m365.exchange_mailboxes"] != 2 || fresh["m365.exchange_transport_rules"] == 0 || fresh["m365.inbox_rules"] == 0 || fresh["m365.mailbox_delegation"] == 0 || fresh["m365.mailbox_usage"] != 2 {
				t.Fatalf("incomplete Exchange fixture: %v", fresh)
			}
		case 1, 3:
			if len(fresh) != 0 {
				t.Fatalf("minute %d: unexpected logs %v", minute, fresh)
			}
		default:
			if !maps.Equal(fresh, firstLogs) {
				t.Fatalf("minute %d: incomplete replay %v, want %v", minute, fresh, firstLogs)
			}
		}
		resources := metrics.Captured()
		if len(resources) != i+1 {
			t.Fatalf("missing metric resource at minute %d", minute)
		}
		got, poll := map[string]float64{}, map[string]float64{}
		for _, m := range resources[i].Metrics {
			if m.Name == "graph2otel.http.client.request.duration" || m.Name == "graph2otel.exo.http.client.request.duration" {
				for _, p := range m.Histograms {
					poll[m.Name] += float64(p.Count)
				}
			}
			for _, p := range m.Numbers {
				c, _ := p.Attrs["io.m7kni.exporter.collector.name"].(string)
				if c == "" {
					continue
				}
				key := c + "/"
				switch m.Name {
				case "graph2otel.collection.outcomes":
					key += p.Attrs["result"].(string)
				case "graph2otel.collection.last_timestamp":
					key += "last"
				case "graph2otel.ingest.source_records":
					key += "rows"
				case "graph2otel.record.outcomes":
					key += p.Attrs["outcome"].(string)
				case "graph2otel.ingest.emitted_points":
					// Exchange gauges are read from the standing snapshot on
					// resume. Only a scheduled refresh offers new gauge points.
					if p.Attrs["signal"] == "metric" {
						poll[key+"metric"] += p.Value
						continue
					}
					if p.Attrs["signal"] != "log" {
						continue
					}
					if _, dup := got[c]; dup || p.Attrs["ingest_transport"] != transport(c) || p.Attrs["tenant_id"] != tenant || !p.Time.Equal(now) || !p.Start.Equal(start) {
						t.Fatalf("invalid log counter %s at minute %d", c, minute)
					}
					got[c] = p.Value
					continue
				default:
					continue
				}
				poll[key] = p.Value
			}
		}
		switch minute {
		case 0:
			firstPoll = poll
			if poll["graph2otel.http.client.request.duration"] == 0 || poll["graph2otel.exo.http.client.request.duration"] == 0 ||
				poll["m365.mailbox_usage/fetched"] == 0 || poll["m365.mailbox_usage/metric"] == 0 || poll["m365.exchange_mailboxes/metric"] == 0 {
				t.Fatalf("missing initial requests, rows or points: %v", poll)
			}
			for _, c := range collectors {
				if _, ok := poll[c+"/rows"]; !ok || poll[c+"/success"] != 1 || poll[c+"/last"] != float64(start.Unix()) {
					t.Fatalf("missing initial poll for %s", c)
				}
			}
		case 1:
			if len(got)+len(poll) != 0 {
				t.Fatal("muted Exchange accounting")
			}
			continue
		case 360:
			for _, c := range collectors {
				if poll[c+"/metric"] != 2*firstPoll[c+"/metric"] {
					t.Errorf("scheduled gauge refresh missing for %s", c)
				}
				if poll[c+"/success"] != 2 || poll[c+"/last"] != float64(now.Unix()) {
					t.Errorf("scheduled poll missing for %s", c)
				}
			}
		default:
			if !maps.Equal(poll, firstPoll) {
				t.Errorf("minute %d: poll accounting changed: %v, want %v", minute, poll, firstPoll)
			}
		}
		if !maps.Equal(got, want) {
			t.Errorf("minute %d: cumulative log handoffs disagree with offers: mailbox usage %g want %g, mailboxes %g want %g; got %v, want %v", minute, got["m365.mailbox_usage"], want["m365.mailbox_usage"], got["m365.exchange_mailboxes"], want["m365.exchange_mailboxes"], got, want)
		}
	}
}
