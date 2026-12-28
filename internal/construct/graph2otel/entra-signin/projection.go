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
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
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
	directoryAudit
	provisioning
	graphActivity // Preserve the retained A1 activity RNG domain (7).
	networkAccess
	graphNotifications
)

const (
	fiveMinutes = 5 * time.Minute
	maxPollRows = 10_000
)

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
	sourceFor(directoryAudit, "entra.directory_audits", common.TransportGraph, 15),
	{common.Collector{Name: "entra.provisioning", Transport: common.TransportGraph, Interval: 15 * time.Minute}, provisioning, 15 * time.Minute},
	sourceFor(networkAccess, "entra.network_access_traffic", common.TransportGraph, 15),
	sourceFor(graphNotifications, "entra.graph_notifications", common.TransportBlob, 5),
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
	devices  map[string]devicefacts.Device

	browser, worker, managed, platform, directory principal
	directoryRole                                 string
	metrics                                       activityMetrics
}

func (s *streams) init(w *common.World, tenantID string) error {
	devices, err := devicefacts.NewRoster(w, len(w.Users))
	if err != nil {
		return err
	}
	s.devices = make(map[string]devicefacts.Device, len(devices))
	for _, device := range devices {
		s.devices[device.UserID] = device
	}
	s.tenantID, s.domain, s.seed = tenantID, w.Domain, w.Seed
	s.offices = make([]office, len(w.Sites))
	byID := make(map[string]int, len(w.Sites))
	vocabulary := identity.New(w.Seed)
	for i, site := range w.Sites {
		s.offices[i] = office{site: site, ip: vocabulary.DocumentationIPv4(uint64(i)).String()}
		byID[site.ID] = i
	}
	for _, user := range w.Users {
		if i, ok := byID[user.SiteID]; ok && user.ID != "" {
			s.offices[i].users = append(s.offices[i].users, user)
		}
	}
	s.browser = makePrincipal(tenantID, "Example Workspace")
	s.worker = makePrincipal(tenantID, "Example Directory Sync")
	s.managed = makePrincipal(tenantID, "Example Managed Worker")
	s.platform = makePrincipal(tenantID, "Example Platform Service")
	s.directory = makePrincipal(tenantID, "Example Directory")
	s.directoryRole = objectID(tenantID, "directory-role", "reader")
	return nil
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
		if err := s.init(tick.World, tenantID); err != nil {
			return err
		}
	}
	s.lastTick = tick.Now
	// Freshness is local to this tick, even if the preceding resume was
	// cancelled before its standing metrics could be published.
	s.metrics.resetUpdates()
	var full [len(sources)]bool
	for i, src := range sources {
		tick.Emitter.CollectorInterval(src.Collector)
		clock := common.Clock{Interval: src.Interval, PublicationLag: src.lag}
		from, to := clock.EventWindow(tick.Now)
		poll := clock.CollectionTime(to)
		if !poll.After(s.lastPoll[i]) {
			continue
		}
		s.lastPoll[i] = poll
		tick.Source(src.Name)
		rows, newest := s.collect(tick, src, from, to, poll)
		tick.Rows(rows)
		full[i] = rows == maxPollRows
		// Model one second per logical source read, including an empty scan.
		run := common.CompletedPoll{Collector: src.Name, Finished: tick.Now, Duration: time.Second, Result: common.PollSuccess}
		if rows == 0 {
			run.Result = common.PollEmpty
			newest = to
		}
		if src.Transport == common.TransportGraph {
			// Pinned logpipeline.Poll applies DefaultSafetyLag separately
			// from the scheduler lag. Blob cursors are byte offsets.
			cursor := newest.Add(-15 * time.Minute)
			run.Watermark = &cursor
		}
		tick.RecordCompletedPoll(run)
	}
	if tick.AreaMode == common.AreaResumed {
		for i, src := range sources {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !full[i] {
				tick.Source(src.Name)
				s.collectEdge(tick, src)
			}
		}
	}
	// Muted windows still collect into the discard emitter. Active ticks
	// publish standing totals even when no source poll is due.
	if tick.AreaMode != common.AreaMuted {
		s.metrics.emit(tick)
	}
	return nil
}

func (s *streams) collect(tick *common.Tick, src source, from, to, poll time.Time) (int, time.Time) {
	kind := src.kind
	// A private stream/window RNG leaves the shared shape RNG and other
	// collectors' event selection unchanged. Request IDs remain fresh.
	rng := rand.New(rand.NewPCG(s.seed^uint64(kind+1), uint64(poll.Unix())))
	volume := tick.Shape.VolumeMultiplier()
	if volume <= 0 || math.IsNaN(volume) {
		return 0, time.Time{}
	}
	var newest time.Time
	// Keep the synthetic log batch bounded at extreme volume. This is a
	// ceiling on modelled arrivals, not a claim of dropped upstream records.
	remaining := maxPollRows
	// Model a weekly Monday 10:00 UTC maintenance window for renewing the
	// tenant's two application assignments, independent of user population.
	if kind == directoryAudit && len(s.devices) > 0 && from.UTC().Weekday() == time.Monday && from.UTC().Hour() == 10 && from.UTC().Minute() == 0 && rng.Float64() < volume {
		newest = from.Add(4 * time.Minute)
		tick.Emitter.Log(src.Transport, s.roleAssignment(from.Add(time.Minute)))
		tick.Emitter.Log(src.Transport, s.appAssignment(newest))
		remaining -= 2
	}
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
			if at.After(newest) {
				newest = at
			}
			s.drawAt(tick, rng, src, office, business, rate, at)
		}
		if remaining == 0 {
			break
		}
	}
	return maxPollRows - remaining, newest
}

func (s *streams) collectEdge(tick *common.Tick, src source) {
	volume := tick.Shape.VolumeMultiplier()
	if volume <= 0 || math.IsNaN(volume) {
		return
	}
	// Domain-separate each admitted resume. Do not reopen or advance lastPoll.
	const edgeDomain = 0x656e747261656467 // "entraedg"
	rng := rand.New(rand.NewPCG(s.seed^uint64(src.kind+1)^edgeDomain, uint64(tick.Now.UnixNano())))
	// The demo resume samples a new event in (T-1m, T-1s], not from a
	// lagged poll window. Its source time also determines office demand.
	at := tick.Now.Add(-time.Minute + 1 + time.Duration(rng.Int64N(int64(59*time.Second))))
	// Sample one office in proportion to the existing rates. Office/user
	// membership is indexed at init; there is no user or historical row scan.
	selected := -1
	var total, business, rate float64
	for i, office := range s.offices {
		b := float64(len(office.users)) * common.ArrivalFactor(tick.Shape, office.site, at)
		r := hourlyRate(src.kind, i, b, volume)
		if r <= 0 {
			continue
		}
		total += r
		if rng.Float64()*total < r {
			selected, business, rate = i, b, r
		}
	}
	if selected >= 0 {
		// This extra offer is outside the scheduled poll's lagged window.
		// Keep its log and derived metrics without advancing source rows.
		s.drawAt(tick, rng, src, s.offices[selected], business, rate, at)
	}
}

func (s *streams) drawAt(tick *common.Tick, rng *rand.Rand, src source, office office, business, rate float64, at time.Time) {
	person := common.User{}
	if len(office.users) != 0 && (src.kind != graphActivity || rng.Float64()*rate < graphUserRate*business) {
		person = office.users[rng.IntN(len(office.users))]
	}
	s.record(tick, rng, src, office, person, at)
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
	case directoryAudit:
		return .05 * business // device compliance changes about twice per working week
	case provisioning:
		return .025 * business // one downstream profile update per working week
	case networkAccess:
		// Only a small set of destinations is forwarded: about two connections per working day.
		return .25 * business
	case graphNotifications:
		return .1 * business // directory subscriptions covering changes about once per working day
	case graphActivity:
		// The pinned mapper reports ~150k requests/week on a small tenant. A
		// background integration estate supplies most traffic; user calls scale.
		return 880*background + graphUserRate*business
	}
	return 0
}
