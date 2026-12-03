// SPDX-License-Identifier: AGPL-3.0-only

package teamsnetwork

import (
	"context"
	"net/netip"
	"reflect"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestNetworkTwinsJoinWorldAndRepeatOnEveryPoll(t *testing.T) {
	w := &common.World{
		Sites: []common.Site{
			{ID: "site-a", Name: "Office A", Country: "GB", Latitude: 51.5, Longitude: -0.1, Subnets: []netip.Prefix{netip.MustParsePrefix("10.23.4.0/24")}},
			{ID: "site-b", Name: "Office B", Country: "GB", Latitude: 53.0, Longitude: -1.0, Subnets: []netip.Prefix{netip.MustParsePrefix("10.23.5.0/24")}},
			{ID: "site-c", Name: "Office C", Country: "DE", Latitude: 50.1, Longitude: 8.7, Subnets: []netip.Prefix{netip.MustParsePrefix("10.23.6.0/24")}},
		},
		Trunks: []common.Trunk{
			{SiteID: "site-a", FQDN: "hub-gateway.example.net"},
			{SiteID: "site-b", FQDN: "branch-gateway.example.net"},
		},
	}
	family, err := (Config{Enabled: true}).Build()
	if err != nil || family.Emit == nil {
		t.Fatalf("enabled network family did not build an emitter: %v", err)
	}
	for i, name := range []string{"teams.network_topology", "teams.pstn_gateways", "teams.sip_device_policy"} {
		if len(family.Collectors) != 3 {
			t.Fatalf("collector registrations: %v", family.Collectors)
		}
		c := family.Collectors[i]
		if c.Name != name || c.Transport != "teams_admin" || c.Interval != time.Hour {
			t.Fatalf("unexpected collector: %#v", c)
		}
	}
	start := time.Date(2027, 1, 10, 12, 38, 0, 0, time.UTC)
	var first []otlp.LogRecord
	for _, step := range []struct {
		after time.Duration
		poll  bool
	}{{0, true}, {22 * time.Minute, false}, {time.Hour, true}, {time.Hour, false}, {2 * time.Hour, true}} {
		at := start.Add(step.after)
		out := &recordingEmitter{t: t}
		if err := family.Emit(context.Background(), &common.Tick{World: w, Now: at, Emitter: out}); err != nil {
			t.Fatal(err)
		}
		if len(out.metrics) != 2 || len(out.metrics["teams.network_subnet.csv_coverage"].Numbers) != 3 || out.metrics["teams.network_subnet.csv_coverage"].Numbers[0].Value != 3 || len(out.metrics["teams.pstn_gateway.count"].Numbers) != 1 || out.metrics["teams.pstn_gateway.count"].Numbers[0].Value != 2 {
			t.Fatalf("at %v: gauges did not retain snapshot counts: %+v", at, out.metrics)
		}
		if !step.poll {
			if len(out.logs) != 0 {
				t.Fatalf("at %v: twins emitted between polls", at)
			}
			continue
		}
		have := map[string]int{}
		for _, log := range out.logs {
			if !log.Time.IsZero() || log.Severity != otlp.SeverityInfo {
				t.Fatalf("expected an info snapshot with no independent source timestamp: %+v", log)
			}
			have[log.EventName]++
		}
		want := map[string]int{"teams.network_region": 2, "teams.network_site": 3, "teams.network_subnet": 3, "teams.pstn_gateway": 2, "teams.sip_devices_configuration": 1, "teams.ip_phone_policy": 2}
		if !reflect.DeepEqual(have, want) {
			t.Fatalf("at %v: got snapshot events %v, want %v", at, have, want)
		}
		assertWorldJoins(t, w, out.logs)
		if first == nil {
			first = out.logs
		} else if !reflect.DeepEqual(first, out.logs) {
			t.Fatalf("at %v: twin content changed without a change to the world", at)
		}
	}
}

func TestCompletedPollsDescribeEachDueSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name   string
		trunks []common.Trunk
		result common.PollResult
	}{
		{"populated gateways", []common.Trunk{{SiteID: "site-a", FQDN: "gateway.example.net"}}, common.PollSuccess},
		{"empty gateways", nil, common.PollEmpty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &common.World{Sites: []common.Site{{ID: "site-a", Name: "Office A", Country: "GB"}}, Trunks: tc.trunks}
			family, err := (Config{Enabled: true}).Build()
			if err != nil {
				t.Fatal(err)
			}
			start := time.Date(2027, 1, 10, 12, 38, 0, 0, time.UTC)
			for _, step := range []struct {
				after time.Duration
				poll  bool
			}{{0, true}, {time.Minute, false}, {time.Hour, true}, {time.Hour, false}, {4 * time.Hour, true}} {
				tick := &common.Tick{World: w, Now: start.Add(step.after), Emitter: &recordingEmitter{t: t}, Polls: &common.PollBatch{}}
				if err := family.Emit(context.Background(), tick); err != nil {
					t.Fatal(err)
				}
				var want []common.CompletedPoll
				if step.poll {
					want = []common.CompletedPoll{
						{Collector: "teams.network_topology", Finished: tick.Now, Duration: 3 * time.Second, Result: common.PollSuccess},
						{Collector: "teams.pstn_gateways", Finished: tick.Now, Duration: time.Second, Result: tc.result},
						{Collector: "teams.sip_device_policy", Finished: tick.Now, Duration: 2 * time.Second, Result: common.PollSuccess},
					}
				}
				if got := tick.Polls.Completed(); !reflect.DeepEqual(got, want) {
					t.Fatalf("at %v: completed polls = %+v, want %+v", step.after, got, want)
				}
			}
		})
	}
}

func assertWorldJoins(t *testing.T, w *common.World, logs []otlp.LogRecord) {
	t.Helper()
	regions, sites, subnets := map[string]any{}, map[string]any{}, map[string]any{}
	for _, log := range logs {
		a := log.Attrs
		switch log.EventName {
		case "teams.network_region":
			regions[a["network_region_identity"].(string)] = a["network_region_central_site"]
		case "teams.network_site":
			sites[a["network_site_identity"].(string)] = a["network_site_network_region_id"]
			for _, key := range []string{"network_site_latitude", "network_site_longitude"} {
				if _, present := a[key]; present {
					t.Errorf("unsourced admin site field %q should not be emitted", key)
				}
			}
			_, addressSet := a["network_site_site_address"]
			_, policySet := a["network_site_location_policy"]
			managedHub := a["network_site_identity"] == w.Sites[0].Name
			if addressSet != managedHub || policySet != managedHub {
				t.Errorf("optional settings don't match managed hub status: %v", a)
			}
		case "teams.network_subnet":
			cidr := a["network_subnet_cidr"].(string)
			subnets[cidr] = a["network_subnet_network_site_id"]
			if a["network_subnet_csv_site"] != subnets[cidr] || a["network_subnet_csv_coverage"] != "covered" {
				t.Errorf("subnet does not match same-world CSV site: %v", a)
			}
		case "teams.pstn_gateway":
			switch fqdn := a["pstn_gateway_fqdn"]; fqdn {
			case w.Trunks[0].FQDN:
				if a["pstn_gateway_gateway_site_id"] != w.Sites[0].Name || a["pstn_gateway_proxy_sbc"] != nil || a["pstn_gateway_gateway_site_lbr_enabled"] != "true" {
					t.Errorf("primary gateway did not join to the managed hub or had a proxy: %v", a)
				}
			case w.Trunks[1].FQDN:
				if a["pstn_gateway_gateway_site_id"] != w.Sites[1].Name || a["pstn_gateway_proxy_sbc"] != w.Trunks[0].FQDN || a["pstn_gateway_media_relay_routing_location_override"] != "EUR1" {
					t.Errorf("secondary gateway did not join to the branch and primary proxy: %v", a)
				}
			default:
				t.Errorf("gateway %v not in world", fqdn)
			}
		}
	}
	for _, site := range w.Sites {
		if sites[site.Name] != site.Country || sites[regions[site.Country].(string)] != site.Country {
			t.Errorf("site %q does not join to its region and its region's central site", site.Name)
		}
		for _, subnet := range site.Subnets {
			if subnets[subnet.String()] != site.Name {
				t.Errorf("subnet %v did not resolve to named site %s", subnet, site.Name)
			}
		}
	}
}

type recordingEmitter struct {
	t       *testing.T
	logs    []otlp.LogRecord
	metrics map[string]otlp.Metric
}

func (e *recordingEmitter) Log(transport common.Transport, r otlp.LogRecord) {
	if transport != "teams_admin" {
		e.t.Fatalf("transport = %q, want teams_admin", transport)
	}
	e.logs = append(e.logs, r)
}

func (e *recordingEmitter) Metric(m otlp.Metric) {
	if e.metrics == nil {
		e.metrics = map[string]otlp.Metric{}
	}
	e.metrics[m.Name] = m
}

func (e *recordingEmitter) CollectorInterval(common.Collector) {}
func (e *recordingEmitter) SeriesTotal()                       { e.t.Fatal("unexpected process series total") }

func (e *recordingEmitter) StartupLog(otlp.LogRecord) { e.t.Fatal("unexpected startup log") }
func (e *recordingEmitter) ProcessMetric(otlp.Metric) { e.t.Fatal("unexpected process metric") }
