// SPDX-License-Identifier: AGPL-3.0-only

// Package common defines the shared tenant facts and emission ABI for graph2otel families.
package common

import (
	"net/netip"
	"time"
)

// World is the immutable synthetic tenant inventory shared across enabled families.
type World struct {
	Seed        uint64
	TenantID    string
	DisplayName string
	Domain      string
	Users       []User
	Sites       []Site
	Trunks      []Trunk
	PhoneRanges []PhoneRange
}

// User is a stable person identity linked to one tenant site.
type User struct {
	ID          string
	DisplayName string
	UPN         string
	SiteID      string
}

// Site is a synthetic office, its time zone and its non-public network prefixes.
type Site struct {
	ID        string
	Name      string
	Country   string
	TimeZone  string
	Location  *time.Location
	Latitude  float64
	Longitude float64
	Subnets   []netip.Prefix
}

// Trunk is a synthetic calling route attached to a tenant site.
type Trunk struct {
	ID     string
	Name   string
	SiteID string
	FQDN   string
}

// PhoneRange is a site's allocation from the fictional telephone number pool.
type PhoneRange struct {
	SiteID  string
	Numbers []string
}
