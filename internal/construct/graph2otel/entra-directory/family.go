// SPDX-License-Identifier: AGPL-3.0-only

// Package entradirectory owns the graph2otel entra-directory family.
package entradirectory

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Config gates the entra-directory family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// Build returns the per-tenant entra-directory family.
func (c Config) Build() (common.Family, error) {
	return c.BuildWithApplications(nil)
}

// BuildWithApplications projects the supplied census without inferring
// credential activity. A nil inventory selects the standalone model.
func (c Config) BuildWithApplications(apps *directoryfacts.ApplicationInventory) (common.Family, error) {
	return c.build(apps, apps == nil)
}

// BuildWithActivityReport includes a synthetic credential sign-in report
// for the tenant's ordinary application pairs, even when the report is empty.
func (c Config) BuildWithActivityReport(apps *directoryfacts.ApplicationInventory) (common.Family, error) {
	if c.Enabled && apps == nil {
		return common.Family{}, fmt.Errorf("entra-directory activity report requires application inventory")
	}
	return c.build(apps, true)
}

func (c Config) build(apps *directoryfacts.ApplicationInventory, credentialReport bool) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	collectors := make([]common.Collector, len(polls))
	for i, p := range polls {
		collectors[i] = common.Collector{Name: p.name, Transport: common.TransportGraph, Interval: p.interval}
	}
	var d *directory
	var boundTenant string
	var last [len(polls)]time.Time
	var gauges [len(polls)]common.GaugeSnapshot
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit: func(ctx context.Context, tick *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if tick.World == nil {
				return fmt.Errorf("entra-directory requires a tenant world")
			}
			tenant := common.CanonicalTenantID(tick.World.TenantID)
			if tenant == "" {
				return fmt.Errorf("entra-directory requires a valid tenant ID")
			}
			if boundTenant != "" && tenant != boundTenant {
				return fmt.Errorf("entra-directory projection is already bound to a different tenant")
			}
			if apps != nil && apps.TenantID != tenant {
				return fmt.Errorf("entra-directory application inventory belongs to a different tenant")
			}
			if d == nil {
				d = newDirectory(tick.World, tick.Now.UTC(), apps, credentialReport)
				boundTenant = tenant
			}
			for i, p := range polls {
				tick.Emitter.CollectorInterval(collectors[i])
				if tick.Now.Before(d.first) {
					continue
				}
				elapsed := tick.Now.Sub(d.first)
				boundary := d.first.Add(elapsed.Truncate(p.interval))
				if boundary.After(last[i]) {
					tick.Source(p.name)
					switch p.name {
					case "entra.users":
						tick.Rows(len(d.world.Users))
					case "entra.groups":
						for _, g := range d.groupsBy {
							tick.Rows(g.count)
						}
					case "entra.devices":
						for _, v := range d.devicesBy {
							tick.Rows(v.count)
						}
					case "entra.licensing", "entra.organization":
						tick.Rows(1)
					case "entra.directory_counts":
						tick.Rows(5)
					}
					poll := gauges[i].Poll(tick)
					p.emit(snapshot{directory: d, now: poll.Now.UTC(), out: poll.Emitter, tick: poll})
					tick.CompleteSource(ctx, p.name, nil)
					last[i] = boundary
				} else {
					gauges[i].Observe(tick)
				}
			}
			return nil
		},
	}, nil
}

// The pinned scheduler starts with a current snapshot. The minute-based
// synthkit clock then refreshes at each collector's interval without replaying
// missed snapshots. The single table drives both polling and registration.
var polls = [...]struct {
	name     string
	interval time.Duration
	emit     func(snapshot)
}{
	{"entra.deleted_items", 30 * time.Minute, snapshot.deletedItems},
	{"entra.devices", 15 * time.Minute, snapshot.devices},
	{"entra.directory_counts", 5 * time.Minute, snapshot.directoryCounts},
	{"entra.domains", 15 * time.Minute, snapshot.domains},
	{"entra.groups", 5 * time.Minute, snapshot.groups},
	{"entra.licensing", 15 * time.Minute, snapshot.licensing},
	{"entra.mfa_registration", time.Hour, snapshot.mfa},
	{"entra.organization", 15 * time.Minute, snapshot.organization},
	{"entra.privileged_groups", 5 * time.Minute, snapshot.privilegedGroups},
	{"entra.signin_activity", time.Hour, snapshot.signinActivity},
	{"entra.syncerrors", 6 * time.Hour, snapshot.syncErrors},
	{"entra.users", 15 * time.Minute, snapshot.users},
}

type directory struct {
	world                    *common.World
	first                    time.Time
	hybrid                   bool
	members                  int
	synced                   int
	userCounts               [2][2]int
	userStale                [2]int
	groupsBy                 []groupCohort
	devicesBy                []deviceCohort
	apps                     []appActivity
	applications, principals int
	credentialReport         bool
	resourceID               string
}

func newDirectory(w *common.World, now time.Time, inventory *directoryfacts.ApplicationInventory, credentialReport bool) *directory {
	// A small shop tends to be cloud-only; a larger established estate can
	// retain on-premises AD. This is a synthetic posture, not Graph discovery.
	d := &directory{world: w, first: now, credentialReport: credentialReport, hybrid: len(w.Users) >= 250}
	for i := range w.Users {
		typ, enabled, synced := d.userState(i)
		d.userCounts[typ][index(enabled)]++
		if typ == 0 && enabled {
			d.members++
		}
		if synced {
			d.synced++
		}
		// Inactive and leaver accounts are retained briefly for offboarding;
		// the deeper inactive cohort is a strict subset of the 30-day cohort.
		if !enabled || i%43 == 42 {
			d.userStale[0]++
			if i%3 == 2 {
				d.userStale[1]++
			}
		}
	}
	d.setGroupAndDeviceCohorts()
	d.setAppActivity(inventory)
	if inventory == nil {
		// Preserve the standalone model's one principal per synthetic app.
		d.resourceID = d.id("activity-report-resource", 0)
		d.applications, d.principals = len(d.apps), len(d.apps)
	} else {
		// The census includes the agent blueprint pair and the resource's
		// local principal. Agent identities do not imply further app pairs.
		d.resourceID = string(inventory.Resource.AppID)
		d.applications = len(inventory.Applications) + 1
		d.principals = d.applications + 1
	}
	return d
}

var userTypes = [...]string{"member", "guest"}

func (d *directory) userState(i int) (typ int, enabled, synced bool) {
	// Partner users are a small minority; disabled accounts are retained
	// during offboarding. Only internal accounts come from on-premises AD.
	typ = index(i%19 == 18)
	return typ, i%31 != 30, d.hybrid && typ == 0 && i%5 != 4
}

func index(v bool) int {
	if v {
		return 1
	}
	return 0
}

func (d *directory) id(kind string, i int) string {
	// Use stable synthetic object IDs in a separate namespace from active
	// users, never event/request IDs or upstream tenant identifiers.
	h := fixture.HexID(d.world.TenantID, 32, "entra-directory", kind, strconv.Itoa(i))
	return fmt.Sprintf("%s-%s-8%s-a%s-%s", h[:8], h[8:12], h[13:16], h[17:20], h[20:])
}

type attrs = map[string]any

type snapshot struct {
	*directory
	now  time.Time
	out  common.Emitter
	tick *common.Tick
}

func point(value int, labels attrs) otlp.NumberPoint {
	return otlp.NumberPoint{Value: float64(value), Attrs: labels}
}

func (s snapshot) one(name, unit, description string, value int) {
	s.gauge(name, unit, description, point(value, nil))
}

func (s snapshot) gauge(name, unit, description string, points ...otlp.NumberPoint) {
	if len(points) == 0 {
		return
	}
	for i := range points {
		points[i].Time = s.now
	}
	s.out.Metric(otlp.Metric{Name: name, Unit: unit, Description: description, Kind: otlp.MetricGauge, Numbers: points})
}

func (s snapshot) log(name, body string, warn bool, labels attrs) {
	severity := otlp.SeverityInfo
	if warn {
		severity = otlp.SeverityWarn
	}
	// All seven events are inventory twins. The source mapper leaves the
	// record timestamp unset even when a time is present in its attributes.
	if s.tick != nil {
		s.tick.Rows(1)
	}
	s.out.Log(common.TransportGraph, otlp.LogRecord{EventName: name, Body: body, Severity: severity, Attrs: labels})
}

func labelled(key string, counts map[string]int) []otlp.NumberPoint {
	points := make([]otlp.NumberPoint, 0, len(counts))
	for _, label := range slices.Sorted(maps.Keys(counts)) {
		points = append(points, point(counts[label], attrs{key: label}))
	}
	return points
}
