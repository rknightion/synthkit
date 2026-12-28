// SPDX-License-Identifier: AGPL-3.0-only

package defenderalerts

import (
	"context"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/identity"
)

const (
	alertInfo        = "defender.alert_info"
	alertEvidence    = "defender.alert_evidence"
	behavior         = "defender.behavior"
	behaviorEntity   = "defender.behavior_entity"
	identityInfo     = "defender.identity_info"
	identityLogon    = "defender.identity_logon"
	cloudAppEvent    = "defender.cloud_app_event"
	urlClickEvent    = "defender.url_click_event"
	pollInterval     = 15 * time.Minute // graph2otel internal/blobpipeline.DefaultInterval at 752c2ae.
	publicationLag   = 2 * time.Minute  // Illustrative source batching delay, not a guaranteed upstream latency.
	workdayIntervals = float64(8 * time.Hour / pollInterval)
)

// BuildProjection binds the collectors to an explicit tenant before the first tick.
func (c Config) BuildProjection(tenantID string) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	tenantID = common.CanonicalTenantID(tenantID)
	if tenantID == "" {
		return common.Family{}, fmt.Errorf("defender alerts projection requires a tenant ID")
	}
	return c.build(tenantID)
}

// The catalogue builds one family per world and supplies the world at Emit.
func (c Config) build(tenantID string) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	collectors := make([]common.Collector, 0, 8)
	for _, name := range []string{alertInfo, alertEvidence, behavior, behaviorEntity, identityInfo, identityLogon, cloudAppEvent, urlClickEvent} {
		collectors = append(collectors, common.Collector{Name: name, Transport: common.TransportBlob, Interval: pollInterval})
	}
	var m model
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit: func(ctx context.Context, tick *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if tenantID == "" && tick.World != nil {
				tenantID = common.CanonicalTenantID(tick.World.TenantID)
			}
			if tick.World == nil || tenantID == "" || common.CanonicalTenantID(tick.World.TenantID) != tenantID {
				return fmt.Errorf("defender alerts: tick does not match the bound tenant world")
			}
			for _, c := range collectors {
				tick.Emitter.CollectorInterval(c)
			}
			return m.poll(ctx, tick, collectors)
		},
	}, nil
}

type siteUsers struct {
	site    common.Site
	indices []int
}

type model struct {
	lastWindowEnd  time.Time
	firstWindowEnd time.Time
	sites          []siteUsers
}

func (m *model) poll(ctx context.Context, tick *common.Tick, collectors []common.Collector) error {
	clock := common.Clock{Interval: pollInterval, PublicationLag: publicationLag}
	from, to := clock.EventWindow(tick.Now)
	if !to.After(m.lastWindowEnd) {
		return nil
	}
	world := tick.World
	if m.lastWindowEnd.IsZero() {
		m.firstWindowEnd = to
		m.sites = make([]siteUsers, len(world.Sites))
		byID := make(map[string]int, len(world.Sites))
		for i, site := range world.Sites {
			m.sites[i].site, byID[site.ID] = site, i
		}
		for i, user := range world.Users {
			if s, ok := byID[user.SiteID]; ok {
				m.sites[s].indices = append(m.sites[s].indices, i)
			}
		}
	}
	populated := make(map[string]bool)
	var err error
	populated[identityInfo], err = m.identities(ctx, tick, to)
	if err != nil {
		return err
	}
	mid := from.Add(pollInterval / 2)
	address := identity.New(world.Seed)
	for _, s := range m.sites {
		if len(s.indices) == 0 {
			continue
		}
		rate := float64(len(s.indices)) * common.ArrivalFactor(tick.Shape, s.site, mid) / workdayIntervals
		for _, stream := range []struct {
			name   string
			perDay float64
		}{
			// Operator assumptions for an office estate: a few daily identity/app actions,
			// around one Email click every other workday, and rare findings
			// (one alert per 2,000 and one behaviour per 5,000 user workdays).
			{identityLogon, 2}, {cloudAppEvent, 4}, {urlClickEvent, 0.5}, {alertInfo, 1.0 / 2000}, {behavior, 1.0 / 5000},
		} {
			// Independent stream draws do not advance the shared shape RNG.
			r := pollRandom(world.Seed, to, s.site.ID, stream.name)
			expected := rate * stream.perDay
			n := int(expected)
			if r.Float64() < expected-float64(n) {
				n++
			}
			if n > 0 {
				populated[stream.name] = true
			}
			for range n {
				if err := ctx.Err(); err != nil {
					return err
				}
				i := s.indices[r.IntN(len(s.indices))]
				at := to.Add(-time.Duration(r.Int64N(int64(pollInterval))))
				user, ip := world.Users[i], address.DocumentationIPv4(uint64(i)).String()
				switch stream.name {
				case identityLogon:
					writeLogon(tick, user, s.site, at, ip)
				case cloudAppEvent:
					writeCloudApp(tick, user, s.site, at, ip)
				case urlClickEvent:
					writeMailClick(tick, user, at, ip)
				case alertInfo:
					writeAlert(tick, user, s.site, at, ip, r.IntN(20))
				case behavior:
					writeBehavior(tick, user, at)
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Each finding always writes its two child rows in the same window.
	populated[alertEvidence] = populated[alertInfo]
	populated[behaviorEntity] = populated[behavior]
	for _, collector := range collectors {
		result := common.PollEmpty
		if populated[collector.Name] {
			result = common.PollSuccess
		}
		tick.RecordCompletedPoll(common.CompletedPoll{Collector: collector.Name, Finished: tick.Now, Result: result})
	}
	m.lastWindowEnd = to
	return nil
}

// Model a full resync every 14 days by analogy with Sentinel UEBA IdentityInfo.
// Start with a census. Between censuses the fictional investigation queue
// rotates one flag per thousand users daily, halfway through each model day.
// Only changed accounts are re-ingested. A missed poll is never replayed.
func (m *model) identities(ctx context.Context, tick *common.Tick, to time.Time) (bool, error) {
	const day = 24 * time.Hour
	const stride = 1000
	elapsed := to.Sub(m.firstWindowEnd)
	full := elapsed%(14*day) == 0
	shifted := elapsed + day/2
	if !full && shifted%day != 0 {
		return false, nil
	}
	offset := (int(tick.World.Seed%stride) + int(shifted/day)) % stride
	previous := (offset + stride - 1) % stride
	created := m.firstWindowEnd.AddDate(-1, 0, 0).UTC().Truncate(time.Second)
	wrote := false
	for i, user := range tick.World.Users {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		flagged := i%stride == offset
		if full || flagged || i%stride == previous {
			writeIdentity(tick, user, to, created, flagged)
			wrote = true
		}
	}
	return wrote, nil
}
