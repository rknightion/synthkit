// SPDX-License-Identifier: AGPL-3.0-only

// Package defenderoffice owns the graph2otel defender-office family.
package defenderoffice

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Config gates the defender-office family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

// EpisodeObservation identifies one whole message from the Exchange source.
// Status is the source delivery outcome. No recipient lookup is required.
type EpisodeObservation struct {
	Episode  messagefacts.Episode
	Received time.Time
	Status   string
}

// EpisodeSource supplies already minted facts for a tenant in (from, to].
type EpisodeSource func(tenant string, from, to time.Time) []EpisodeObservation

// Build collects Teams and posture inventory independently of mail.
func (c Config) Build() (common.Family, error) {
	return c.build(nil), nil
}

// BuildWithEpisodes adds the shared Exchange message feed to the Office collectors.
func (c Config) BuildWithEpisodes(source EpisodeSource) (common.Family, error) {
	if c.Enabled && source == nil {
		return common.Family{}, errors.New("defender office: missing episode source")
	}
	return c.build(source), nil
}

func (c Config) build(source EpisodeSource) common.Family {
	if !c.Enabled {
		return common.Family{}
	}
	collectors := []common.Collector{
		{Name: "defender.mdo_policies", Transport: common.TransportExchangeOnline, Interval: time.Hour},
		{Name: "defender.mdo_rules", Transport: common.TransportExchangeOnline, Interval: time.Hour},
		{Name: listEvent, Transport: common.TransportExchangeOnline, Interval: time.Hour},
		{Name: teamsEvent, Transport: common.TransportBlob, Interval: blobInterval},
		{Name: teamsURLEvent, Transport: common.TransportBlob, Interval: blobInterval},
	}
	if source != nil {
		collectors = append(collectors, mailCollectors()...)
	}
	var lastHour, lastWindow time.Time
	var hourly, held []otlp.Metric
	var mail mailbox
	return common.Family{
		Collectors: collectors, Signals: []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit: func(ctx context.Context, t *common.Tick) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			for _, collector := range collectors {
				t.Emitter.CollectorInterval(collector)
			}
			if hour := t.Now.UTC().Truncate(time.Hour); hour.After(lastHour) {
				hourly = nil
				inventory := *t
				inventory.Emitter = gaugeCache{t.Emitter, &hourly}
				emitPolicies(&inventory)
				emitList(&inventory)
				for _, collector := range collectors[:3] {
					complete(t, collector.Name, true)
				}
				lastHour = hour
			}
			// Share the Exchange publication lag. Only consume the most recent
			// complete slice after a clock jump, with no catch-up burst.
			from, to := (common.Clock{Interval: blobInterval, PublicationLag: 15 * time.Minute}).EventWindow(t.Now)
			if !to.After(lastWindow) {
				sample(t, hourly, held)
				return nil
			}
			active := t.Shape == nil || !t.Shape.Paused()
			message, link := emitTeams(t, to, active)
			complete(t, teamsEvent, message)
			complete(t, teamsURLEvent, link)
			if source != nil {
				var rows []EpisodeObservation
				if active {
					rows = source(t.World.TenantID, from, to)
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				held = nil
				poll := *t
				poll.Emitter = gaugeCache{t.Emitter, &held}
				if err := mail.emit(&poll, from, to, rows); err != nil {
					return err
				}
			}
			lastWindow = to
			sample(t, hourly, held)
			return nil
		},
	}
}

func complete(t *common.Tick, name string, observed bool) {
	result := common.PollEmpty
	if observed {
		result = common.PollSuccess
	}
	t.RecordCompletedPoll(common.CompletedPoll{Collector: name, Finished: t.Now, Result: result})
}

// Only the gauges survive a source poll. Re-sampling them must not
// replay the per-entity log twins or report another completion.
type gaugeCache struct {
	common.Emitter
	gauges *[]otlp.Metric
}

func (e gaugeCache) Metric(m otlp.Metric) { *e.gauges = append(*e.gauges, m) }

func sample(t *common.Tick, caches ...[]otlp.Metric) {
	for _, cache := range caches {
		for _, m := range cache {
			m.Numbers = slices.Clone(m.Numbers)
			for i := range m.Numbers {
				m.Numbers[i].Time = t.Now
			}
			switch {
			case strings.HasPrefix(m.Name, "defender.mdo.rules") || m.Name == "defender.mdo.unreferenced_policies":
				t.FreshSource("defender.mdo_rules")
			case strings.HasPrefix(m.Name, "defender.mdo."):
				t.FreshSource("defender.mdo_policies")
			case strings.HasPrefix(m.Name, "defender.allow_block_list."):
				t.FreshSource(listEvent)
			default:
				t.FreshSource(quarantineEvent)
			}
			t.Emitter.Metric(m)
		}
	}
}
