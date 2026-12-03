// SPDX-License-Identifier: AGPL-3.0-only

package entrasignin

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
)

// NewProjection prepares an offline sign-in and Graph activity projection bound
// to the first admitted tenant. It is not registered by Config.Build and makes
// no calls to the source services.
func NewProjection() common.Family {
	s := &streams{}
	collectors := make([]common.Collector, 0, len(sources))
	for _, src := range sources {
		collectors = append(collectors, src.Collector)
	}
	return common.Family{
		RuntimeObservable: true,
		Collectors:        collectors,
		Signals:           []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit:              s.emit,
	}
}

type stream int

const (
	interactive stream = iota
	nonInteractive
	servicePrincipal
	managedIdentity
	platformPrincipal

	graphActivity stream = 7 // Preserve the retained A1 activity RNG domain.
)

const fiveMinutes = 5 * time.Minute

type source struct {
	common.Collector
	kind stream
	lag  time.Duration
}

// Cadences follow the pinned collectors. Lags are modelling assumptions, not
// API freshness guarantees.
var sources = [...]source{
	sourceFor(interactive, "entra.signins.interactive", common.TransportGraph, 15),
	sourceFor(nonInteractive, "entra.signins.non_interactive.blob", common.TransportBlob, 10),
	sourceFor(servicePrincipal, "entra.signins.service_principal.blob", common.TransportBlob, 10),
	sourceFor(managedIdentity, "entra.signins.managed_identity.blob", common.TransportBlob, 10),
	sourceFor(platformPrincipal, "entra.signins.microsoft_service_principal", common.TransportBlob, 10),
	sourceFor(graphActivity, "entra.graph_activity", common.TransportBlob, 5),
}

func sourceFor(kind stream, name string, transport common.Transport, lagMinutes time.Duration) source {
	return source{common.Collector{Name: name, Transport: transport, Interval: fiveMinutes}, kind, lagMinutes * time.Minute}
}

type office struct {
	site  common.Site
	users []common.User
	ip    string
}

type principal struct {
	appID, objectID, name string
}

type streams struct {
	tenantID string
	domain   string
	seed     uint64
	lastPoll [len(sources)]time.Time
	lastTick time.Time
	offices  []office

	browser, worker, managed, platform, directory principal
	directoryRole                                 string
	metrics                                       activityMetrics
}

func (s *streams) init(w *common.World, tenantID string) {
	s.tenantID, s.domain, s.seed = tenantID, w.Domain, w.Seed
	s.offices = make([]office, len(w.Sites))
	byID := make(map[string]int, len(w.Sites))
	vocabulary := identity.New(w.Seed)
	for i, site := range w.Sites {
		s.offices[i] = office{site: site, ip: vocabulary.DocumentationIPv4(uint64(i)).String()}
		byID[site.ID] = i
	}
	for _, user := range w.Users {
		i := byID[user.SiteID]
		s.offices[i].users = append(s.offices[i].users, user)
	}
	s.browser = makePrincipal(tenantID, "Example Workspace")
	s.worker = makePrincipal(tenantID, "Example Directory Sync")
	s.managed = makePrincipal(tenantID, "Example Managed Worker")
	s.platform = makePrincipal(tenantID, "Example Platform Service")
	s.directory = makePrincipal(tenantID, "Example Directory")
	s.directoryRole = objectID(tenantID, "directory-role", "reader")
}

func makePrincipal(tenantID, name string) principal {
	return principal{appID: objectID(tenantID, "application", name), objectID: objectID(tenantID, "service-principal", name), name: name}
}

// This namespace is for persistent fictional inventory not yet in World.
// Only the ledger mints event and request correlation IDs.
func objectID(tenantID, kind, key string) string {
	h := fixture.HexID(tenantID, 32, "entra-signin", kind, key)
	return h[:8] + "-" + h[8:12] + "-8" + h[13:16] + "-a" + h[17:20] + "-" + h[20:]
}

func (s *streams) emit(ctx context.Context, tick *common.Tick) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if tick.World == nil {
		return errors.New("entra-signin projection requires a tenant world")
	}
	tenantID := common.CanonicalTenantID(tick.World.TenantID)
	if tenantID == "" {
		return errors.New("entra-signin projection requires a valid tenant ID")
	}
	if s.tenantID != "" && tenantID != s.tenantID {
		return errors.New("entra-signin projection is already bound to a different tenant")
	}
	if !tick.Now.After(s.lastTick) {
		return nil
	}
	if s.tenantID == "" {
		s.init(tick.World, tenantID)
	}
	s.lastTick = tick.Now
	for i, src := range sources {
		tick.Emitter.CollectorInterval(src.Collector)
		clock := common.Clock{Interval: src.Interval, PublicationLag: src.lag}
		from, to := clock.EventWindow(tick.Now)
		poll := clock.CollectionTime(to)
		if !poll.After(s.lastPoll[i]) {
			continue
		}
		s.lastPoll[i] = poll
		s.collect(tick, src, from, to, poll)
	}
	s.metrics.emit(tick)
	return nil
}

func (s *streams) collect(tick *common.Tick, src source, from, to, poll time.Time) {
	kind := src.kind
	// A private stream/window RNG leaves the shared shape RNG and other
	// collectors' event selection unchanged. Request IDs remain fresh.
	rng := rand.New(rand.NewPCG(s.seed^uint64(kind+1), uint64(poll.Unix())))
	volume := tick.Shape.VolumeMultiplier()
	if volume <= 0 || math.IsNaN(volume) {
		return
	}
	// Keep the synthetic log batch bounded at extreme volume. This is a
	// ceiling on modelled arrivals, not a claim of dropped upstream records.
	remaining := 10_000
	hours := src.Interval.Hours()
	for i, office := range s.offices {
		business := float64(len(office.users)) * common.ArrivalFactor(tick.Shape, office.site, from.Add(src.Interval/2))
		rate := hourlyRate(kind, i, business, volume)
		n := int(min(float64(remaining), math.Floor(rate*hours+rng.Float64())))
		remaining -= n
		for range n {
			at := from.Add(1 + time.Duration(rng.Int64N(int64(to.Sub(from)))))
			if kind >= nonInteractive && kind <= platformPrincipal && rng.IntN(40) == 0 {
				// A slower blob cohort can cross the 20m metric recency cut-off.
				at = at.Add(-8 * time.Minute)
			}
			person := common.User{}
			if len(office.users) != 0 && (kind != graphActivity || rng.Float64()*rate < graphUserRate*business) {
				person = office.users[rng.IntN(len(office.users))]
			}
			s.record(tick, rng, src.Transport, kind, office, person, at)
		}
		if remaining == 0 {
			break
		}
	}
}

const graphUserRate = .35 // occasional delegated directory reads per active user-hour

// Rate assumptions are per estate or active user, not per collector tick.
// Human sign-ins model two foreground sessions per working day and background
// refreshes every 30 to 60 active minutes.
func hourlyRate(kind stream, site int, business, volume float64) float64 {
	var background float64
	if site == 0 {
		background = volume
	}
	switch kind {
	case interactive:
		return .25 * business
	case nonInteractive:
		return 1.5 * business
	case servicePrincipal:
		return 24 * background // a few background jobs, each with several acquisitions an hour
	case managedIdentity, platformPrincipal:
		return 12 * background // periodic workload/platform acquisitions, not per employee
	case graphActivity:
		// The pinned mapper reports ~150k requests/week on a small tenant. A
		// background integration estate supplies most traffic; user calls scale.
		return 880*background + graphUserRate*business
	}
	return 0
}
