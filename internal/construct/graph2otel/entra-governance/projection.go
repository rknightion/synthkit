// SPDX-License-Identifier: AGPL-3.0-only

package entragovernance

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// StandingPrincipalFact selects one observed standing membership in the supplied
// tenant census. It does not grant a role or imply membership from ownership.
type StandingPrincipalFact struct {
	RoleName    string
	PrincipalID directoryfacts.ServicePrincipalObjectID
}

// NewProjection returns a fresh, user-only synthetic model bound by its first
// accepted tenant tick.
func NewProjection() common.Family {
	return newProjection(nil)
}

// NewProjectionWithStandingPrincipal adds one explicitly supplied standing fact
// for an ordinary service principal. The selected identity is copied; agent,
// resource and registration identities are not standing principal inputs.
func NewProjectionWithStandingPrincipal(inventory directoryfacts.ApplicationInventory, fact StandingPrincipalFact) (common.Family, error) {
	if inventory.TenantID == "" || common.CanonicalTenantID(inventory.TenantID) != inventory.TenantID {
		return common.Family{}, fmt.Errorf("standing principal requires a canonical inventory tenant ID")
	}
	role := slices.Index(roleNames[:len(roleNames)-1], fact.RoleName)
	if role < 0 {
		return common.Family{}, fmt.Errorf("standing principal requires an activated governance role")
	}
	if fact.PrincipalID != "" {
		for _, pair := range inventory.Applications {
			if pair.Principal.ObjectID == fact.PrincipalID {
				return newProjection(&standingPrincipal{tenant: inventory.TenantID, role: role, identity: pair.Principal}), nil
			}
		}
	}
	return common.Family{}, fmt.Errorf("standing principal object not found in the ordinary application inventory")
}

type standingPrincipal struct {
	tenant   string
	role     int
	identity directoryfacts.ServicePrincipal
}

func newProjection(standing *standingPrincipal) common.Family {
	type poller struct {
		collector common.Collector
		run       func(snapshot)
		next      time.Time
		gauges    common.GaugeSnapshot
	}
	var polls []poller
	var collectors []common.Collector
	var boundTenant string
	if standing != nil {
		boundTenant = standing.tenant
	}
	add := func(name string, interval time.Duration, run func(snapshot)) {
		collector := common.Collector{Name: "entra." + name, Transport: common.TransportGraph, Interval: interval}
		collectors = append(collectors, collector)
		polls = append(polls, poller{collector: collector, run: run})
	}
	add("roles", 10*time.Minute, snapshot.roles)
	add("recommendations", 30*time.Minute, snapshot.recommendations)
	add("service_activity", 30*time.Minute, snapshot.serviceActivity)
	add("access_reviews", time.Hour, snapshot.accessReviews)
	add("directory_recovery", time.Hour, snapshot.directoryRecovery)
	add("role_definitions", time.Hour, snapshot.roleDefinitions)
	add("secure_score", time.Hour, snapshot.secureScore)
	add("pim_alerts", 6*time.Hour, snapshot.pimAlerts)
	add("pim_role_policies", 6*time.Hour, snapshot.pimRolePolicies)
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit: func(ctx context.Context, tick *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if tick == nil || tick.World == nil {
				return fmt.Errorf("governance projection requires a tenant world")
			}
			tenant := common.CanonicalTenantID(tick.World.TenantID)
			if tenant == "" {
				return fmt.Errorf("governance projection requires a valid tenant ID")
			}
			if boundTenant != "" && tenant != boundTenant {
				return fmt.Errorf("governance projection is bound to a different tenant")
			}
			boundTenant = tenant
			for i := range polls {
				p := &polls[i]
				tick.Emitter.CollectorInterval(p.collector)
				if tick.Now.Before(p.next) {
					p.gauges.Observe(tick)
					continue
				}
				// Take one current snapshot after a missed poll; do not replay past state.
				if p.next.IsZero() {
					p.next = tick.Now
				}
				interval := p.collector.Interval
				p.next = tick.Now.Add(interval - tick.Now.Sub(p.next)%interval)
				tick.Source(p.collector.Name)
				p.run(snapshot{Tick: p.gauges.Poll(tick), standing: standing})
				tick.CompleteSource(ctx, p.collector.Name, nil)
			}
			return nil
		},
	}
}

type snapshot struct {
	*common.Tick
	standing *standingPrincipal
}
type attrs = map[string]any

func (s snapshot) log(name, body string, severity otlp.Severity, a attrs) {
	// The pinned logKV joins string slices and SetBool emits string booleans.
	// These are state observations; source dates belong in the attributes.
	for k, v := range a {
		switch v := v.(type) {
		case string:
			if v == "" {
				delete(a, k)
			}
		case []string:
			if len(v) == 0 {
				delete(a, k)
			} else {
				a[k] = strings.Join(v, ",")
			}
		}
	}
	s.Rows(1)
	s.Emitter.Log(common.TransportGraph, otlp.LogRecord{EventName: "entra." + name, Body: body, Severity: severity, Attrs: a})
}

func (s snapshot) gauge(name, unit, description string, points ...otlp.NumberPoint) {
	if len(points) == 0 {
		return
	}
	for i := range points {
		points[i].Time = s.Now
	}
	s.Emitter.Metric(otlp.Metric{Name: "entra." + name, Unit: unit, Description: description, Kind: otlp.MetricGauge, Temporality: otlp.TemporalityCumulative, Numbers: points})
}

func point(value float64, a attrs) otlp.NumberPoint { return otlp.NumberPoint{Value: value, Attrs: a} }

type buckets map[[3]string]float64

func (b buckets) add(value float64, labels ...string) {
	var k [3]string
	copy(k[:], labels)
	b[k] += value
}

func (b buckets) points(keys ...string) []otlp.NumberPoint {
	ordered := slices.Collect(maps.Keys(b))
	slices.SortFunc(ordered, func(a, b [3]string) int { return slices.Compare(a[:], b[:]) })
	out := make([]otlp.NumberPoint, 0, len(ordered))
	for _, tuple := range ordered {
		a := make(attrs, len(keys))
		for i, k := range keys {
			a[k] = tuple[i]
		}
		out = append(out, point(b[tuple], a))
	}
	return out
}

func (s snapshot) id(kind string, key any) string {
	h := sha256.Sum256(fmt.Appendf(nil, "entra-governance/%s/%d/%s/%v", s.World.TenantID, s.World.Seed, kind, key))
	h[6] = h[6]&0x0f | 0x80
	h[8] = h[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func timestamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }
