// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"fmt"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
)

const (
	defaultEmployeeStartsPerSeatBusyHour = .045
	// Bound the neutral peak work of a one-hour catch-up for explicit inputs.
	// This is a scheduler guard, not a sizing or deployment recommendation.
	maxModeledStartsPerBusyHour = 6000
)

func populationFromWorld(w *common.World, inventory *voicefacts.Inventory, profile *WorkloadProfile) (population, error) {
	workload := WorkloadProfile{EmployeeStartsPerSeatBusyHour: defaultEmployeeStartsPerSeatBusyHour}
	if profile != nil {
		workload = *profile
		peak := workload.EmployeeStartsPerSeatBusyHour*float64(len(w.Users)) + workload.OfferedInboundPerBusyHour
		if !validRange(workload.EmployeeStartsPerSeatBusyHour, maxModeledStartsPerBusyHour) ||
			!validRange(workload.OfferedInboundPerBusyHour, maxModeledStartsPerBusyHour) ||
			!validRange(peak, maxModeledStartsPerBusyHour) {
			return population{}, fmt.Errorf("Teams workload rates must be non-negative and finite with a combined peak of at most %d starts per hour", maxModeledStartsPerBusyHour)
		}
		if !validRange(workload.ServiceInboundShare, 1) || !validRange(workload.EmployeeOutboundShare, 1) {
			return population{}, fmt.Errorf("Teams workload shares must be in [0,1]")
		}
	}
	p := population{seed: w.Seed, domain: w.Domain, sites: make([]sitePopulation, len(w.Sites)),
		explicitWorkload: profile != nil, employeeOutboundShare: workload.EmployeeOutboundShare}
	byID := make(map[string]*sitePopulation, len(w.Sites))
	for i, site := range w.Sites {
		dst := &p.sites[i]
		byID[site.ID] = dst
		dst.Site = callfacts.Site{ID: site.ID, Name: site.Name, Country: site.Country, Location: site.Location,
			Latitude: site.Latitude, Longitude: site.Longitude, Subnets: site.Subnets}
	}
	var usersByID map[string]common.User
	if inventory != nil {
		usersByID = make(map[string]common.User, len(w.Users))
	}
	for _, user := range w.Users {
		if site := byID[user.SiteID]; site != nil {
			site.users = append(site.users, userIdentity(user))
			if usersByID != nil {
				usersByID[user.ID] = user
			}
		}
	}
	for _, tr := range w.Trunks {
		if site := byID[tr.SiteID]; site != nil {
			site.trunks = append(site.trunks, trunk{tr.ID, tr.FQDN})
		}
	}
	var subscribers []voicefacts.Subscriber
	var services []voicefacts.ServiceNumber
	if inventory != nil {
		subscribers, services = inventory.Subscribers(), inventory.ServiceNumbers()
	}
	for _, pair := range subscribers {
		site := byID[pair.Number.SiteID]
		if !acceptsNumber(site, pair.Number) || usersByID[pair.User.ID] != pair.User {
			return population{}, fmt.Errorf("Teams subscriber assignment does not match the bound tenant world")
		}
		site.subscribers = append(site.subscribers, pair)
		if workload.EmployeeOutboundShare > 0 {
			if site.outboundNumbers == nil {
				site.outboundNumbers = make(map[string]voicefacts.Number)
			}
			site.outboundNumbers[pair.User.ID] = pair.Number
		}
	}
	for _, ingress := range services {
		site := byID[ingress.Number.SiteID]
		if !acceptsNumber(site, ingress.Number) {
			return population{}, fmt.Errorf("Teams service ingress does not match the bound tenant world")
		}
		site.services = append(site.services, ingress)
	}
	serviceDemand := workload.OfferedInboundPerBusyHour * workload.ServiceInboundShare
	subscriberDemand := workload.OfferedInboundPerBusyHour * (1 - workload.ServiceInboundShare)
	if serviceDemand > 0 && len(services) == 0 || subscriberDemand > 0 && len(subscribers) == 0 {
		return population{}, fmt.Errorf("Teams offered inbound demand requires an assigned number in each enabled ingress class")
	}
	for i := range p.sites {
		site := &p.sites[i]
		site.employeePerMinute = (workload.EmployeeStartsPerSeatBusyHour / 60) * float64(len(site.users))
		if len(site.subscribers) > 0 {
			site.subscriberPerMinute = (subscriberDemand / 60) * float64(len(site.subscribers)) / float64(len(subscribers))
		}
		if len(site.services) > 0 {
			site.servicePerMinute = (serviceDemand / 60) * float64(len(site.services)) / float64(len(services))
		}
	}
	return p, nil
}

func acceptsNumber(site *sitePopulation, number voicefacts.Number) bool {
	return site != nil && (number.Route != callfacts.DirectRouting || len(site.trunks) > 0)
}

func userIdentity(u common.User) callfacts.Identity {
	return callfacts.Identity{ID: u.ID, DisplayName: u.DisplayName, UPN: u.UPN, Kind: "user"}
}

func validRange(v, upper float64) bool {
	return v >= 0 && v <= upper
}
