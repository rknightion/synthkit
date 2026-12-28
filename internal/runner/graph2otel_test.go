// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const graph2otelDecl = `name: graph-smoke
environments:
  - name: prod
integrations:
  graph2otel:
`

func TestGraph2otelDefaultAndSelectedCollectors(t *testing.T) {
	selected, err := os.ReadFile("../../e2e/fixtures/graph2otel-foundation.yaml")
	if err != nil {
		t.Fatal(err)
	}
	const tenant = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	type gauge struct {
		unit, key string
		values    map[string]float64
	}
	for _, tc := range []struct {
		name    string
		yaml    []byte
		network bool
		want    map[string]gauge
	}{
		{"default", []byte(graph2otelDecl + "    {}\n"), false, nil},
		// The small tenant has no findings in this window. All seven Graph polls still register.
		{"selected_risk", []byte(graph2otelDecl + "    tenant: {id: " + tenant + "}\n    entra_risk: {enabled: true}\n    selfobs_collectors: {enabled: true}\n"), false, map[string]gauge{
			"graph2otel.collector.expected_interval": {"s", "io.m7kni.exporter.collector.name", riskIntervals},
		}},
		{"selected", selected, true, map[string]gauge{
			"graph2otel.collector.expected_interval": {"s", "io.m7kni.exporter.collector.name", map[string]float64{
				"teams.call_records": 300, "teams.network_topology": 3600, "teams.pstn_gateways": 3600, "teams.sip_device_policy": 3600,
			}},
			"teams.network_subnet.csv_coverage": {"{subnet}", "coverage", map[string]float64{"covered": 1, "uncovered": 0, "no_csv": 0}},
			"teams.pstn_gateway.count":          {"{gateway}", "enabled", map[string]float64{"true": 1}},
			// Four intervals, four network gauges, four availability points, seven collection
			// instruments per completed poll (three network and one call), and one build point.
			// Exporter adds 4 source, 9 outcome, 5 handoff, 7 HTTP and 13 delivery series.
			"graph2otel.series.total": {"{series}", "", map[string]float64{"": 79}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := Catalog()
			resolved, err := blueprint.Load(tc.yaml, reg)
			if err != nil {
				t.Fatal(err)
			}
			metrics := otlp.NewMetrics("", "", "", true)
			metrics.Capture = true
			logs := otlp.NewLogs("", "", "", true)
			logs.Capture = true
			r := New(Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				r.DrainQueues(ctx)
			})
			if err := r.AddBlueprint(resolved); err != nil {
				t.Fatal(err)
			}
			now := time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)
			if err := r.RunOnce(t.Context(), now); err != nil {
				t.Fatal(err)
			}
			logResources := logs.Captured()
			if tc.want == nil {
				if len(logResources) != 0 {
					t.Fatalf("default emitted logs: %+v", logResources)
				}
			} else {
				var startup, network []otlp.LogResource
				for _, res := range logResources {
					switch res.Attrs["graph2otel.event_domain"] {
					case "graph2otel":
						startup = append(startup, res)
					case "teams":
						network = append(network, res)
					default:
						t.Fatalf("unexpected log resource: %+v", res)
					}
				}
				assertGraph2otelStartup(t, startup, now, tenant)
				if tc.network {
					assertGraph2otelNetworkLogs(t, network, now, tenant)
				} else if len(network) != 0 {
					t.Fatalf("risk-only declaration emitted Teams logs: %+v", network)
				}
			}
			resources := metrics.Captured()
			if len(tc.want) == 0 && len(resources) != 0 {
				t.Fatalf("default emitted native metrics: %+v", resources)
			}
			missing := maps.Clone(tc.want)
			health := map[string]otlp.Metric{}
			exporter := map[string]int{}
			if tc.network {
				exporter = map[string]int{
					"graph2otel.http.client.request.duration": 1, "graph2otel.teams_admin.http.client.request.duration": 6,
					"graph2otel.ingest.source_records": 4, "graph2otel.record.outcomes": 9, "graph2otel.ingest.emitted_points": 5,
					"graph2otel.series.active": 24, "graph2otel.otlp.delivery.degraded": 2,
					"graph2otel.otlp.delivery.export_attempts": 2, "graph2otel.otlp.delivery.export_successes": 2,
					"graph2otel.otlp.delivery.export_failures": 2, "graph2otel.otlp.delivery.force_flush_failures": 2,
					"graph2otel.otlp.delivery.shutdown_failures": 2, "graph2otel.otlp.logs.dropped_records": 1,
				}
			}
			for _, res := range resources {
				if !maps.Equal(res.Attrs, map[string]any{"service.name": "graph2otel"}) || res.Scope != (otlp.Scope{Name: "github.com/rknightion/graph2otel"}) {
					t.Fatalf("unexpected metric resource or scope: %+v", res)
				}
				for _, m := range res.Metrics {
					if m.Name == "graph2otel.build_info" || m.Name == "graph2otel.collector.availability" || m.Name == "graph2otel.collector.watermark_timestamp" || strings.HasPrefix(m.Name, "graph2otel.collection.") || strings.HasPrefix(m.Name, "io.m7kni.exporter.collector.") {
						if _, duplicate := health[m.Name]; duplicate {
							t.Fatalf("duplicate native metric: %s", m.Name)
						}
						health[m.Name] = m
						continue
					}
					if n, ok := exporter[m.Name]; ok {
						if len(m.Numbers)+len(m.Histograms) != n {
							t.Errorf("%s: want %d exporter points, got %+v", m.Name, n, m)
						}
						delete(exporter, m.Name)
						continue
					}
					want, ok := missing[m.Name]
					if !ok || m.Kind != otlp.MetricGauge || m.Unit != want.unit {
						t.Fatalf("unexpected or duplicate native gauge: %+v", m)
					}
					got := map[string]float64{}
					for _, p := range m.Numbers {
						var value string
						attrs := map[string]any{} // The process total is not tenant-scoped.
						if want.key != "" {
							value, _ = p.Attrs[want.key].(string)
							attrs = map[string]any{want.key: value, "tenant_id": tenant}
						}
						if _, duplicate := got[value]; duplicate || !p.Time.Equal(now) || !p.Start.IsZero() || !maps.Equal(p.Attrs, attrs) {
							t.Fatalf("%s: duplicate or incorrectly stamped gauge point: %+v", m.Name, p)
						}
						got[value] = p.Value
					}
					if !maps.Equal(got, want.values) {
						t.Errorf("%s points = %v, want %v", m.Name, got, want.values)
					}
					delete(missing, m.Name)
				}
			}
			if len(exporter) != 0 {
				t.Errorf("missing exporter instruments: %v", exporter)
			}
			if len(missing) != 0 {
				t.Fatalf("missing native gauges: %v", missing)
			}
			if tc.want != nil {
				assertGraph2otelFirstHealth(t, health, now, tenant, tc.network)
			}
		})
	}
}

func assertGraph2otelStartup(t *testing.T, resources []otlp.LogResource, at time.Time, tenant string) {
	t.Helper()
	if len(resources) != 1 || !maps.Equal(resources[0].Attrs, map[string]any{"service.name": "graph2otel", "graph2otel.event_domain": "graph2otel"}) || resources[0].Scope != (otlp.Scope{Name: "github.com/rknightion/graph2otel"}) || len(resources[0].Records) != 1 {
		t.Fatalf("want a single startup record in the pinned scope, got %+v", resources)
	}
	r := resources[0].Records[0]
	fp, _ := r.Attrs["config.fingerprint"].(string)
	if r.EventName != "graph2otel.startup" || r.Severity != otlp.SeverityInfo || !r.Time.Equal(at) || !r.ObservedTime.Equal(at) ||
		!regexp.MustCompile(`^[a-f0-9]{16}$`).MatchString(fp) || r.Body != "graph2otel dev started; config fingerprint "+fp ||
		!maps.Equal(r.Attrs, map[string]any{"tenant_id": tenant, "config.tenant_count": 1, "config.fingerprint": fp, "version": "dev", "go.version": "go1.27.5"}) {
		t.Fatalf("incorrect startup record: %+v", r)
	}
}

// The fixture models one second per Teams admin list: three for topology,
// one for gateways and two for policy. Each collector polls hourly.
var graph2otelNetworkPollDurations = map[string]float64{"teams.network_topology": 3, "teams.pstn_gateways": 1, "teams.sip_device_policy": 2}

var graph2otelNetworkCollectionGauges = map[string]struct {
	unit  string
	value func(float64, time.Time) float64
}{
	"graph2otel.collection.budget":                       {"1", func(d float64, _ time.Time) float64 { return d / 3600 }},
	"graph2otel.collection.success":                      {"1", func(float64, time.Time) float64 { return 1 }},
	"graph2otel.collection.staleness":                    {"s", func(float64, time.Time) float64 { return 0 }},
	"graph2otel.collection.last_timestamp":               {"s", func(_ float64, at time.Time) float64 { return float64(at.Unix()) }},
	"io.m7kni.exporter.collector.last_success.timestamp": {"s", func(_ float64, at time.Time) float64 { return float64(at.Unix()) }},
}

func assertGraph2otelFirstHealth(t *testing.T, got map[string]otlp.Metric, now time.Time, tenant string, network bool) {
	t.Helper()
	const attrCollector = "io.m7kni.exporter.collector.name"
	type point struct {
		attrs map[string]any
		value float64
	}
	check := func(name, unit string, sum bool, want map[string]point) {
		t.Helper()
		m, ok := got[name]
		delete(got, name)
		kind, start := otlp.MetricGauge, time.Time{}
		if sum {
			kind, start = otlp.MetricSum, now
		}
		if !ok || m.Kind != kind || m.Unit != unit || m.Monotonic != sum || len(m.Numbers) != len(want) {
			t.Errorf("incorrect %s instrument or census: %+v", name, m)
			return
		}
		for _, p := range m.Numbers {
			collector, _ := p.Attrs[attrCollector].(string)
			w, ok := want[collector]
			delete(want, collector)
			if !ok || !maps.Equal(p.Attrs, w.attrs) || p.Value != w.value || !p.Time.Equal(now) || !p.Start.Equal(start) {
				t.Errorf("%s: unexpected, duplicate or incorrectly timed point: %+v", name, p)
			}
		}
	}
	available := map[string]point{}
	outcomes := map[string]point{}
	wantDur := map[string]float64{}
	intervals := map[string]float64{}
	if !network {
		cursors := map[string]point{}
		for name, interval := range riskIntervals {
			available[name] = point{map[string]any{attrCollector: name, "tenant_id": tenant, "collector.transport": "graph", "state": "healthy_empty", "reason": "empty"}, 1}
			outcomes[name] = point{map[string]any{attrCollector: name, "tenant_id": tenant, "result": "empty", "ingest_transport": "graph"}, 1}
			wantDur[name], intervals[name] = 1, interval
			if name != "entra.risk" && name != "entra.risky_agents" {
				// All five event windows close at noon minus both 15-minute lags.
				cursors[name] = point{map[string]any{attrCollector: name, "tenant_id": tenant}, float64(time.Date(2026, 12, 7, 11, 30, 0, 0, time.UTC).Unix())}
			}
		}
		check("graph2otel.collector.watermark_timestamp", "s", false, cursors)
	} else {
		// Calls and call metrics share one real record poll. At cold start no
		// source version can be ready yet, so it completes empty, not starting.
		const calls = "teams.call_records"
		callDuration := (100 * time.Millisecond).Seconds() // One list operation; no versions examined.
		available[calls] = point{map[string]any{attrCollector: calls, "tenant_id": tenant, "collector.transport": "graph", "state": "healthy_empty", "reason": "empty"}, 1}
		check("graph2otel.build_info", "1", false, map[string]point{"": {map[string]any{"version": "dev", "go.version": "go1.27.5"}, 1}})
		outcomes[calls] = point{map[string]any{attrCollector: calls, "tenant_id": tenant, "result": "empty", "ingest_transport": "graph"}, 1}
		wantDur[calls], intervals[calls] = callDuration, 300
		for collector, duration := range graph2otelNetworkPollDurations {
			available[collector] = point{map[string]any{attrCollector: collector, "tenant_id": tenant, "collector.transport": "teams_admin", "state": "healthy", "reason": "success"}, 1}
			outcomes[collector] = point{map[string]any{attrCollector: collector, "tenant_id": tenant, "result": "success", "ingest_transport": "teams_admin"}, 1}
			wantDur[collector], intervals[collector] = duration, 3600
		}
	}
	check("graph2otel.collection.outcomes", "{run}", true, outcomes)
	durMetric, ok := got["io.m7kni.exporter.collector.duration"]
	delete(got, "io.m7kni.exporter.collector.duration")
	if !ok || durMetric.Kind != otlp.MetricHistogram || durMetric.Unit != "s" || len(durMetric.Histograms) != len(wantDur) {
		t.Errorf("incorrect io.m7kni.exporter.collector.duration instrument or census: %+v", durMetric)
	} else {
		remaining := maps.Clone(wantDur)
		for _, h := range durMetric.Histograms {
			collector, _ := h.Attrs[attrCollector].(string)
			d, ok := remaining[collector]
			delete(remaining, collector)
			if !ok || !maps.Equal(h.Attrs, map[string]any{attrCollector: collector, "tenant_id": tenant}) || h.Count != 1 || h.Sum != d || !h.Time.Equal(now) || !h.Start.Equal(now) {
				t.Errorf("io.m7kni.exporter.collector.duration: unexpected point: %+v", h)
			}
		}
	}
	for name, gauge := range graph2otelNetworkCollectionGauges {
		want := map[string]point{}
		for collector, interval := range intervals {
			value := gauge.value(wantDur[collector], now)
			if name == "graph2otel.collection.budget" {
				value = wantDur[collector] / interval
			}
			want[collector] = point{map[string]any{attrCollector: collector, "tenant_id": tenant}, value}
		}
		check(name, gauge.unit, false, want)
	}
	check("graph2otel.collector.availability", "{collector}", false, available)
	if len(got) != 0 {
		t.Errorf("unexpected health or process metrics: %v", got)
	}
}

func assertGraph2otelNetworkLogs(t *testing.T, resources []otlp.LogResource, at time.Time, tenant string) {
	t.Helper()
	if len(resources) != 1 || !maps.Equal(resources[0].Attrs, map[string]any{"service.name": "graph2otel", "graph2otel.event_domain": "teams"}) || resources[0].Scope != (otlp.Scope{Name: "github.com/rknightion/graph2otel"}) {
		t.Fatalf("want one Teams log resource in the pinned scope, got %+v", resources)
	}
	// Pinned graph2otel 752c2ae Teams admin mappers; the values below are the
	// identities and joins of the one-site foundation fixture, not capture values.
	want := map[string]struct {
		body  string
		attrs map[string]any
	}{
		"teams.network_region": {"network region GB", map[string]any{"network_region_identity": "GB", "network_region_central_site": "West"}},
		"teams.network_site":   {"network site West", map[string]any{"network_site_identity": "West", "network_site_network_region_id": "GB"}},
		"teams.network_subnet": {"network subnet 192.0.2.0/24", map[string]any{
			"network_subnet_identity": "192.0.2.0", "network_subnet_cidr": "192.0.2.0/24", "network_subnet_mask_bits": 24,
			"network_subnet_network_site_id": "West", "network_subnet_csv_site": "West", "network_subnet_csv_coverage": "covered",
		}},
		"teams.pstn_gateway":              {"PSTN gateway ", map[string]any{"pstn_gateway_gateway_site_id": "West", "pstn_gateway_enabled": "true"}},
		"teams.sip_devices_configuration": {"SIP devices configuration Global", map[string]any{"sip_devices_identity": "Global", "sip_devices_bulk_sign_in": "Disabled"}},
		"teams.ip_phone_policy":           {"IP phone policy Global", map[string]any{"ip_phone_policy_identity": "Global", "ip_phone_policy_sign_in_mode": "UserSignIn"}},
	}
	for _, rec := range resources[0].Records {
		event, ok := want[rec.EventName]
		if !ok {
			t.Fatalf("unexpected or duplicate network event %q", rec.EventName)
		}
		delete(want, rec.EventName)
		if rec.EventName == "teams.pstn_gateway" {
			fqdn, _ := rec.Attrs["pstn_gateway_fqdn"].(string)
			if !strings.HasSuffix(fqdn, ".tenant.example.com") || rec.Attrs["pstn_gateway_identity"] != fqdn {
				t.Fatalf("gateway identity does not join its generated tenant trunk: %+v", rec.Attrs)
			}
			event.body += fqdn
		}
		if rec.Body != event.body || rec.Severity != otlp.SeverityInfo || !rec.Time.IsZero() || !rec.ObservedTime.Equal(at) {
			t.Fatalf("%s: want INFO configuration snapshot with body %q and collection time %s only, got %+v", rec.EventName, event.body, at, rec)
		}
		hash, _ := rec.Attrs["config_sha256"].(string)
		if decoded, err := hex.DecodeString(hash); err != nil || len(decoded) != sha256.Size {
			t.Fatalf("%s: invalid config_sha256 %q", rec.EventName, hash)
		}
		event.attrs["config_hash_version"] = 1
		event.attrs["tenant_id"] = tenant
		event.attrs["ingest_transport"] = "teams_admin"
		for key, value := range event.attrs {
			if rec.Attrs[key] != value {
				t.Errorf("%s attribute %s = %v, want %v", rec.EventName, key, rec.Attrs[key], value)
			}
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing network snapshot events: %v", want)
	}
}

func TestGraph2otelEffectiveTenantClaims(t *testing.T) {
	reg := Catalog()
	const given = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	cfg := "    teams_calls: {enabled: true}\n"
	generated := loadGraph2otelCase(t, reg, "first", "", cfg)
	captured := captureGraph2otelSet(t, reg, generated)
	var generatedID string
	for _, res := range captured {
		for _, metric := range res.Metrics {
			if metric.Name == "graph2otel.collector.expected_interval" && len(metric.Numbers) == 1 {
				generatedID, _ = metric.Numbers[0].Attrs["tenant_id"].(string)
			}
		}
	}
	if generatedID == "" || generatedID == given {
		t.Fatalf("expected a distinct generated tenant ID from the real runner, got %q", generatedID)
	}
	for _, tc := range []struct {
		name     string
		first    *blueprint.Resolved
		secondID string
		conflict bool
	}{
		{"explicit-explicit", loadGraph2otelCase(t, reg, "first", given, cfg), strings.ToUpper(given), true},
		{"generated-explicit", generated, strings.ToUpper(generatedID), true},
		{"distinct", generated, given, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := loadGraph2otelCase(t, reg, "second", tc.secondID, cfg)
			err := blueprint.ValidateSet([]*blueprint.Resolved{tc.first, other})
			if tc.conflict {
				if err == nil || !strings.Contains(err.Error(), `graph2otel tenant "`+strings.ToLower(tc.secondID)+`"`) {
					t.Fatalf("expected effective tenant collision, got %v", err)
				}
			} else if err != nil {
				t.Fatalf("distinct tenants failed set validation: %v", err)
			}
		})
	}
}

func TestGraph2otelProcessWriterClaims(t *testing.T) {
	reg := Catalog()
	const firstID = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	const secondID = "bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb"
	const process = "    selfobs_exporter: {enabled: true}\n"
	const collector = "    teams_calls: {enabled: true}\n"
	first := loadGraph2otelCase(t, reg, "first", firstID, process+collector)
	second := loadGraph2otelCase(t, reg, "second", secondID, process)
	if err := blueprint.ValidateSet([]*blueprint.Resolved{first, second}); err == nil {
		var points []otlp.NumberPoint
		for _, res := range captureGraph2otelSet(t, reg, first, second) {
			for _, m := range res.Metrics {
				if m.Name == "graph2otel.series.total" {
					points = append(points, m.Numbers...)
				}
			}
		}
		t.Errorf("expected duplicate process writers to fail set validation; runner emitted process points %+v", points)
	} else if !strings.Contains(err.Error(), "graph2otel process writer") {
		t.Fatalf("expected process writer collision, got %v", err)
	}

	// The writer counts its own buffered series, not every tenant's export.
	// Two Teams-only tenants can coexist with it and with one another.
	second = loadGraph2otelCase(t, reg, "second", secondID, collector+"    selfobs_exporter: {enabled: false}\n")
	third := loadGraph2otelCase(t, reg, "third", "", collector)
	set := []*blueprint.Resolved{first, second, third}
	if err := blueprint.ValidateSet(set); err != nil {
		t.Fatalf("one process writer with distinct Teams tenants was rejected: %v", err)
	}
	processPoints := 0
	tenants := map[string]bool{}
	for _, res := range captureGraph2otelSet(t, reg, set...) {
		if !maps.Equal(res.Attrs, map[string]any{"service.name": "graph2otel"}) {
			t.Fatalf("unexpected process or tenant resource identity: %v", res.Attrs)
		}
		for _, m := range res.Metrics {
			switch m.Name {
			case "graph2otel.series.total":
				// One interval, one empty Graph read, one source counter and 13 delivery points.
				if len(m.Numbers) != 1 || m.Numbers[0].Value != 16 || len(m.Numbers[0].Attrs) != 0 {
					t.Fatalf("unexpected series.total points: %+v", m.Numbers)
				}
				processPoints++
			case "graph2otel.collector.expected_interval":
				for _, p := range m.Numbers {
					id, _ := p.Attrs["tenant_id"].(string)
					if id == "" || tenants[id] {
						t.Fatalf("absent or duplicate tenant on collector point: %+v", p)
					}
					tenants[id] = true
				}
			}
		}
	}
	if processPoints != 1 || len(tenants) != 3 || !tenants[firstID] || !tenants[secondID] {
		t.Fatalf("got %d process points and tenants %v, want one process point and three tenants", processPoints, tenants)
	}
}

func loadGraph2otelCase(t *testing.T, reg *core.Registry, name, id, cfg string) *blueprint.Resolved {
	t.Helper()
	decl := strings.Replace(graph2otelDecl, "name: graph-smoke", "name: "+name, 1)
	if id != "" {
		decl += fmt.Sprintf("    tenant: {id: %s}\n", id)
	}
	res, err := blueprint.Load([]byte(decl+cfg), reg)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func captureGraph2otelSet(t *testing.T, reg *core.Registry, set ...*blueprint.Resolved) []otlp.MetricResource {
	t.Helper()
	metrics := otlp.NewMetrics("", "", "", true)
	metrics.Capture = true
	r := New(Sinks{OTLPMetrics: metrics}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	for _, res := range set {
		if err := r.AddBlueprint(res); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.RunOnce(context.Background(), time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	return metrics.Captured()
}

func TestGraph2otelStrictLoading(t *testing.T) {
	reg := Catalog()
	if _, err := blueprint.Load([]byte(graph2otelDecl+"    teams_calls: {enabled: false}\n"), reg); err != nil {
		t.Fatalf("registered disabled family could not be loaded: %v", err)
	}
	for _, tc := range []struct{ config, field string }{
		{"    unknown_family: {enabled: true}\n", "unknown_family"},
		{"    teams_calls: {enabled: false, data_rate: 5}\n", "data_rate"},
		{"    tenant: {unknown_name: test}\n", "unknown_name"},
		{"    teams_calls: true\n", "cannot unmarshal !!bool"},
	} {
		_, err := blueprint.Load([]byte(graph2otelDecl+tc.config), reg)
		if err == nil || !strings.Contains(err.Error(), tc.field) {
			t.Errorf("invalid declaration for %s yielded %v", tc.field, err)
		}
	}
}
