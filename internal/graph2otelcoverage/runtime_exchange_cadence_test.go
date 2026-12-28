// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	logspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"
)

func TestRegisteredExchangeGaugeCadence(t *testing.T) {
	var mu sync.Mutex
	var metrics metricspb.ExportMetricsServiceRequest
	var logs logspb.ExportLogsServiceRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unzip, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer unzip.Close()
		payload, err := io.ReadAll(unzip)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		merge := proto.UnmarshalOptions{Merge: true}
		switch r.URL.Path {
		case "/v1/metrics":
			err = merge.Unmarshal(payload, &metrics)
		case "/v1/logs":
			err = merge.Unmarshal(payload, &logs)
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	reg := runner.Catalog()
	run := runner.New(runner.Sinks{OTLPMetrics: otlp.NewMetrics(srv.URL, "", "", false), OTLPLogs: otlp.NewLogs(srv.URL, "", "", false)}, reg, runner.Options{SendShards: 1, SendDrainDeadline: 3 * time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	users := map[string]int{fixtureTenant: 8, "bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb": 5}
	for tenant, count := range users {
		raw := fmt.Sprintf(`name: exchange-%d
environments: [{name: prod}]
integrations:
  graph2otel:
    tenant: {id: %s, domain: tenant-%d.example.com, user_count: %d}
    exchange_config: {enabled: true}
`, count, tenant, count, count)
		bp, err := blueprint.Load([]byte(raw), reg)
		if err != nil {
			t.Fatal(err)
		}
		if err := run.AddBlueprint(bp); err != nil {
			t.Fatal(err)
		}
	}

	wantNames := []string{
		"m365.exchange.accepted_domains", "m365.exchange.audit_config.enabled", "m365.exchange.connectors", "m365.exchange.connectors.without_tls",
		"m365.exchange.dkim.signing", "m365.exchange.mailboxes", "m365.exchange.mailboxes.setting_enabled", "m365.exchange.org_config.setting_enabled",
		"m365.exchange.audit_bypass.enabled_count", "m365.exchange.audit_bypass.examined",
		"m365.exchange.connection_filter.ip_allow_list_length", "m365.exchange.connection_filter.ip_block_list_length",
		"m365.exchange.connection_filter.policies", "m365.exchange.outbound_spam.policies", "m365.exchange.outbound_spam.recipient_limit",
		"m365.exchange.remote_domains", "m365.exchange.transport_rules", "m365.exchange.transport_rules.redirecting",
		"m365.inbox_rules.mailboxes_covered", "m365.inbox_rules.mailboxes_total", "m365.inbox_rules.rules",
		"m365.mailbox.delegation.assignments", "m365.mailbox.delegation.mailboxes_covered", "m365.mailbox.delegation.mailboxes_total",
		"m365.mailbox_usage.quota_status.mailboxes", "m365.mailbox_usage.storage_used_bytes",
	}
	type series struct{ tenant, name, dimensions string }
	var standing map[series]float64
	start := time.Date(2026, 12, 21, 0, 0, 17, 0, time.UTC)
	for _, tick := range []struct {
		offset                time.Duration
		gauge, hourly, report bool
	}{
		{0, true, true, true},
		{5 * time.Second, false, false, false},
		{59 * time.Second, false, false, false},
		{65 * time.Second, true, false, false},
		{65 * time.Second, false, false, false},
		{119 * time.Second, false, false, false},
		{121 * time.Second, true, false, false},
		{8*time.Minute + 45*time.Second, true, false, false},
		{9*time.Minute + time.Second, true, false, false},
		{time.Hour + 3*time.Second, true, true, false},
		{time.Hour + 3*time.Second, false, false, false},
		{time.Hour + time.Minute, true, false, false},
		{2 * time.Hour, true, false, false},
		{2*time.Hour + 3*time.Second, false, true, false},
		{6*time.Hour - time.Second, true, true, false},
		{6 * time.Hour, true, false, true},
		{6 * time.Hour, false, false, false},
	} {
		at := start.Add(tick.offset)
		if err := run.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		metricFrames, logFrames := metrics.ResourceMetrics, logs.ResourceLogs
		metrics.Reset()
		logs.Reset()
		mu.Unlock()
		points := map[series]float64{}
		instruments := map[[2]string]bool{}
		for _, frame := range metricFrames {
			for _, scope := range frame.ScopeMetrics {
				for _, m := range scope.Metrics {
					if !strings.HasPrefix(m.Name, "m365.") {
						continue
					}
					gauge := m.GetGauge()
					if len(gauge.GetDataPoints()) == 0 {
						t.Fatalf("%v: %s is not a populated native gauge", tick.offset, m.Name)
					}
					for _, p := range gauge.DataPoints {
						if p.TimeUnixNano != uint64(at.UnixNano()) || p.StartTimeUnixNano != 0 {
							t.Fatalf("%v: %s has stale or invented point clock", tick.offset, m.Name)
						}
						key := series{name: m.Name}
						var dimensions []string
						for _, a := range p.Attributes {
							if a.Key == "tenant_id" {
								key.tenant = a.Value.GetStringValue()
							} else {
								dimensions = append(dimensions, fmt.Sprintf("%s=%s", a.Key, a.Value.GetStringValue()))
							}
						}
						slices.Sort(dimensions)
						key.dimensions = strings.Join(dimensions, ";")
						if _, exists := points[key]; exists {
							t.Fatalf("%v: duplicate or replayed point for %+v", tick.offset, key)
						}
						points[key] = p.GetAsDouble()
						instruments[[2]string{key.tenant, key.name}] = true
						if key.name == "m365.exchange.mailboxes" && (users[key.tenant] == 0 || points[key] != float64(users[key.tenant])) {
							t.Fatalf("%v: wrong tenant mailbox census for %+v", tick.offset, key)
						}
					}
				}
			}
		}
		if !tick.gauge {
			if len(points) != 0 {
				t.Errorf("%v: got %d points before next metric observation", tick.offset, len(points))
			}
		} else {
			if len(instruments) != len(users)*len(wantNames) {
				t.Fatalf("%v: got %d tenant gauges, want %d", tick.offset, len(instruments), len(users)*len(wantNames))
			}
			for tenant := range users {
				for _, name := range wantNames {
					if !instruments[[2]string{tenant, name}] {
						t.Errorf("%v: missing native %s for tenant %s", tick.offset, name, tenant)
					}
				}
			}
			if standing == nil {
				standing = points
			} else if !reflect.DeepEqual(points, standing) {
				t.Errorf("%v: observed points differ from standing inventory", tick.offset)
			}
		}
		rows := map[[2]string]int{}
		for _, frame := range logFrames {
			for _, scope := range frame.ScopeLogs {
				for _, r := range scope.LogRecords {
					var tenant, transport string
					for _, a := range r.Attributes {
						switch a.Key {
						case "tenant_id":
							tenant = a.Value.GetStringValue()
						case "ingest_transport":
							transport = a.Value.GetStringValue()
						}
					}
					wantTransport := "exchange_online"
					if r.EventName == "m365.mailbox_usage" {
						wantTransport = "graph"
					}
					if r.TimeUnixNano != 0 || r.ObservedTimeUnixNano != uint64(at.UnixNano()) || transport != wantTransport {
						t.Fatalf("%v: unexpected log or wrong route/clock: %s", tick.offset, r.EventName)
					}
					rows[[2]string{tenant, r.EventName}]++
				}
			}
		}
		want := map[[2]string]int{}
		for tenant, count := range users {
			if tick.hourly {
				for name, n := range map[string]int{
					"accepted_domain": 1, "audit_config": 1, "connector": 2, "dkim_config": 1, "mailbox": count, "org_config": 1,
					"audit_bypass": 1, "connection_filter_policy": 1, "outbound_spam_policy": 1, "remote_domain": 1, "transport_rule": 3,
				} {
					want[[2]string{tenant, "m365.exchange_" + name}] = n
				}
			}
			if tick.report {
				want[[2]string{tenant, "m365.inbox_rule"}] = (count + 3) / 4
				want[[2]string{tenant, "m365.mailbox_delegation"}] = 2 // One deputy with FullAccess and SendAs.
				want[[2]string{tenant, "m365.mailbox_usage"}] = count
			}
		}
		if !reflect.DeepEqual(rows, want) {
			t.Errorf("%v: unexpected native log counts: got %v, want %v", tick.offset, rows, want)
		}
	}
}
