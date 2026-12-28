// SPDX-License-Identifier: AGPL-3.0-only

package teamsnetwork

import (
	"context"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	// The three pinned Teams admin collectors take hourly snapshots on a shared cadence.
	pollInterval      = time.Hour
	topologyCollector = "teams.network_topology"
	gatewayCollector  = "teams.pstn_gateways"
	policyCollector   = "teams.sip_device_policy"
	globalPolicySlot  = "teams_network_global_policy"

	// Fixture assumption for one small admin list request and decode. This is
	// modelled elapsed time, not measured latency or an event timestamp.
	adminListDuration = time.Second
)

func buildNetwork() common.Family {
	var nextPoll time.Time
	collectors := []common.Collector{
		{Name: topologyCollector, Transport: common.TransportTeamsAdmin, Interval: pollInterval},
		{Name: gatewayCollector, Transport: common.TransportTeamsAdmin, Interval: pollInterval},
		{Name: policyCollector, Transport: common.TransportTeamsAdmin, Interval: pollInterval},
	}
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		NativeLogSchedule: core.NativeLogSchedule{
			Key: globalPolicySlot, Period: pollInterval, NotBefore: func() time.Time { return nextPoll },
		},
		Emit: func(_ context.Context, tick *common.Tick) error {
			for _, collector := range collectors {
				tick.Emitter.CollectorInterval(collector)
			}
			if nextPoll.IsZero() || !tick.Now.Before(nextPoll) {
				pollSnapshots(tick)
				nextPoll = tick.Now.Add(pollInterval)
			}
			// The source exports the last snapshot through observable gauges on
			// every metrics export, including between collector polls. The world is
			// immutable, so these counts remain valid without caching mutable data.
			count := 0
			for _, site := range tick.World.Sites {
				count += len(site.Subnets)
			}
			tick.FreshSource(topologyCollector)
			tick.Emitter.Metric(coverageMetric(tick.Now, count))
			if n := len(tick.World.Trunks); n > 0 {
				tick.FreshSource(gatewayCollector)
				tick.Emitter.Metric(gatewayMetric(tick.Now, n))
			}
			return nil
		},
	}
}

func pollSnapshots(tick *common.Tick) {
	world := tick.World
	complete := func(collector string, lists int, populated bool) {
		result := common.PollEmpty
		if populated {
			result = common.PollSuccess
		}
		// Each synchronous snapshot finishes on the current simulation tick.
		// There is no source window or cursor, even for a valid empty list.
		tick.RecordCompletedPoll(common.CompletedPoll{
			Collector: collector, Finished: tick.Now, Duration: time.Duration(lists) * adminListDuration, Result: result,
		})
	}
	log := func(eventName, body string, attrs map[string]any) {
		// Snapshot mappers do not set a source timestamp. The emitter supplies
		// the observation time, so all twins in this poll share one timestamp.
		tick.Emitter.Log(common.TransportTeamsAdmin, otlp.LogRecord{EventName: eventName, Body: body, Severity: otlp.SeverityInfo, Attrs: attrs})
	}
	type siteBinding struct {
		site    common.Site
		managed bool
	}
	tick.Source(topologyCollector)
	sites := make(map[string]siteBinding, len(world.Sites))
	regionSize := make(map[string]int)
	for _, site := range world.Sites {
		regionSize[site.Country]++
	}
	regions := make(map[string]bool)
	for _, site := range world.Sites {
		central := !regions[site.Country]
		// A multi-office region models policy-managed routing at its hub. The
		// branch and standalone sites leave those optional settings unset.
		managed := central && regionSize[site.Country] > 1
		sites[site.ID] = siteBinding{site, managed}
		// The model groups sites by country and designates the first declared
		// site in each country as the region's central site.
		if central {
			tick.Rows(1)
			log("teams.network_region", "network region "+site.Country, regionAttrs(site.Country, site.Name))
			regions[site.Country] = true
		}
		tick.Rows(1 + len(site.Subnets))
		log("teams.network_site", "network site "+site.Name, siteAttrs(site.Name, site.Country, managed))
		for _, subnet := range site.Subnets {
			log("teams.network_subnet", "network subnet "+subnet.String(), subnetAttrs(subnet, site.Name, site.Name))
		}
	}
	complete(topologyCollector, 3, len(world.Sites) != 0) // region, site and subnet lists

	tick.Source(gatewayCollector)
	tick.Rows(len(world.Trunks))
	proxyByCountry := make(map[string]string)
	for _, trunk := range world.Trunks {
		binding := sites[trunk.SiteID]
		country := binding.site.Country
		opts := gatewayOptions{locationBasedRouting: binding.managed, proxyFQDN: proxyByCountry[country]}
		// A secondary route reuses the first gateway in its region as proxy.
		// The pinned mapper test demonstrates the European relay override;
		// don't extrapolate relay IDs to other regional profiles.
		if opts.proxyFQDN == "" {
			proxyByCountry[country] = trunk.FQDN
		} else if country == "GB" || country == "DE" {
			opts.relay = "EUR1"
		}
		log("teams.pstn_gateway", "PSTN gateway "+trunk.FQDN, gatewayAttrs(trunk.FQDN, binding.site.Name, opts))
	}
	complete(gatewayCollector, 1, len(world.Trunks) != 0)

	tick.Source(policyCollector)
	tick.Rows(2)
	log("teams.sip_devices_configuration", "SIP devices configuration Global", sipDevicesAttrs())
	common.ScheduledLog(tick.Emitter, globalPolicySlot, common.TransportTeamsAdmin, otlp.LogRecord{
		EventName: "teams.ip_phone_policy", Body: "IP phone policy Global", Severity: otlp.SeverityInfo, Attrs: ipPhoneAttrs(false),
	})
	if len(world.Sites) > 1 {
		tick.Rows(1)
		log("teams.ip_phone_policy", "IP phone policy Tag:LobbyPhones", ipPhoneAttrs(true))
	}
	complete(policyCollector, 2, true) // SIP configuration and IP phone policies always have Global rows
}
