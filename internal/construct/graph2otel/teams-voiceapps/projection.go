// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"context"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// QueuePolicy supplies synthetic queue settings by config GUID, not by phone
// assignment. An absent entry leaves the routing method unknown; nonpositive
// timeout, overflow and alert values leave those settings unset.
type QueuePolicy struct {
	RoutingMethod, OverflowThreshold int
	Timeout, AgentAlertTime          time.Duration
}

// Diagnostic is one observation in the Teams admin response envelope, not an
// attribute of a particular queue. No diagnostic is inferred from a poll.
type Diagnostic struct{ Level, Message string }

type routeKey struct {
	site, number, account, attendant, queue string
	route                                   callfacts.PhoneRoute
}

// NewProjection binds snapshots and the call projector to the same tenant
// inventory used by the source. Bind the returned projector with Prepared.Project.
// Nil inventory supplies no topology; nil diagnostics represents a clean response.
func NewProjection(inventory *voicefacts.Inventory, policies map[string]QueuePolicy, diagnostics []Diagnostic) (common.Family, func(context.Context, *common.Tick, *callfacts.Batch) error) {
	allowed := make(map[routeKey]struct{})
	queues := make(map[string]queueConfig)
	appUPNs := make(map[string]string)
	var snapshot adminSnapshot
	if inventory != nil {
		accounts := make(map[string]string)
		for _, account := range inventory.ResourceAccounts() {
			accounts[account.ID] = account.UPN
		}
		for _, a := range inventory.Attendants() {
			cfg := attendantConfig{id: a.App.ID, name: a.App.Name, account: a.App.AccountID}
			for _, choice := range a.Menu {
				cfg.queueAccounts = append(cfg.queueAccounts, choice.AccountID)
			}
			appUPNs[a.App.ID] = accounts[cfg.account]
			snapshot.attendants = append(snapshot.attendants, cfg)
		}
		for _, q := range inventory.Queues() {
			cfg := queueConfig{id: q.App.ID, name: q.App.Name, account: q.App.AccountID}
			if p, ok := policies[cfg.id]; ok {
				cfg.routing, cfg.overflow, cfg.timeout, cfg.alert = new(p.RoutingMethod), p.OverflowThreshold, p.Timeout, p.AgentAlertTime
			}
			for _, a := range q.Agents {
				cfg.agents = append(cfg.agents, queueAgent{id: a.User.ID, upn: a.User.UPN, optedIn: a.OptedIn})
			}
			appUPNs[q.App.ID] = accounts[cfg.account]
			queues[cfg.id] = cfg
			snapshot.queues = append(snapshot.queues, cfg)
		}
		for _, service := range inventory.ServiceNumbers() {
			for _, choice := range service.Routes {
				allowed[routeKey{site: service.Number.SiteID, number: service.Number.E164, account: service.Account.ID,
					attendant: choice.Attendant.ID, queue: choice.Queue.ID, route: service.Number.Route}] = struct{}{}
			}
		}
	}
	for _, d := range diagnostics {
		snapshot.diagnostics = append(snapshot.diagnostics, queueDiagnostic{d.Level, d.Message})
	}
	var voice voicePoll
	var admin adminPoll
	var model queueModel
	var ordinary queuePlan
	family := common.Family{
		Collectors: []common.Collector{
			{Name: voiceCollector, Transport: common.TransportVAAC, Interval: voiceInterval},
			{Name: aaCollector, Transport: common.TransportTeamsAdmin, Interval: adminInterval},
			{Name: cqCollector, Transport: common.TransportTeamsAdmin, Interval: adminInterval},
		},
		Signals: []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
	}
	return family, func(ctx context.Context, tick *common.Tick, batch *callfacts.Batch) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		log := func(transport common.Transport) func(string, otlp.LogRecord) {
			return func(event string, record otlp.LogRecord) {
				switch event {
				case aaConfig:
					tick.Source(aaCollector)
				case cqConfig, cqDiagnostic:
					tick.Source(cqCollector)
				default:
					tick.Source(voiceCollector)
				}
				record.EventName = event
				tick.Emitter.Log(transport, record)
			}
		}
		admin.poll(tick.Now, tick.AreaMode, snapshot, log(common.TransportTeamsAdmin), func(m otlp.Metric) { tick.FreshSource(cqCollector); tick.Emitter.Metric(m) }, func(p common.CompletedPoll) {
			tick.Source(p.Collector)
			if p.Collector == aaCollector {
				tick.Rows(len(snapshot.attendants))
			} else {
				tick.Rows(len(snapshot.queues))
			}
			tick.RecordCompletedPoll(p)
		})
		var input voiceInput
		if tick.Handoffs != nil {
			input.bind = tick.FreshSource
		}
		var edge queuePlan
		if batch != nil {
			input.source = batch.Source
			input.ordinary = planCalls(&ordinary, batch.Calls, allowed, appUPNs)
			if tick.AreaMode == common.AreaResumed && tick.Now.After(voice.lastObservation) && batch.Edge != nil {
				// An ended app leg is not enough if its parent is unfinished.
				// Filter a copy: the cohort is shared with other projectors.
				ready := slices.DeleteFunc(slices.Clone(batch.Edge.Calls), func(c *callfacts.Call) bool {
					return c == nil || c.Start.IsZero() || !c.End.After(c.Start) || c.End.After(tick.Now)
				})
				input.edge = planCalls(&edge, ready, allowed, appUPNs)
			}
		}
		// The scheduler announces completed source minutes. A menu may cross
		// that frontier; wait for the next minute before assigning its agent.
		input.ordinary = append(input.ordinary, ordinary.drain(tick.Now.UTC().Truncate(time.Minute), queues, &model)...)
		// Honour ordinary commitments before fitting just-completed calls
		// into the same roster. Only this plan bypasses the minute frontier.
		input.edge = append(input.edge, edge.drain(tick.Now, queues, &model)...)
		tick.Source("")
		rows := voice.poll(tick.Now, tick.AreaMode, tick.World.TenantID, input, log(common.TransportVAAC), tick.Emitter.Metric, tick.RecordCompletedPoll)
		if rows > 0 {
			tick.Source(voiceCollector)
			tick.Rows(rows)
		}
		tick.Source("")
		return nil
	}
}

func planCalls(plan *queuePlan, calls []*callfacts.Call, allowed map[routeKey]struct{}, appUPNs map[string]string) []voiceLeg {
	var legs []voiceLeg
	for _, c := range calls {
		if c == nil || c.Phone == nil || !c.Phone.Inbound || !c.Phone.IsServiceNumber || c.Phone.VoiceApp == nil {
			continue
		}
		p, v := c.Phone, c.Phone.VoiceApp
		// Only a connected call to the assigned resource account can reach the app.
		if p.RoutingResult != nil && !p.RoutingResult.Successful || p.ResourceAccount.ID == "" || p.ResourceAccount.Kind != "app" || p.Subscriber != (callfacts.Identity{}) {
			continue
		}
		key := routeKey{site: c.SiteID, number: p.To, account: p.ResourceAccount.ID,
			attendant: v.Attendant.ID, queue: v.Queue.ID, route: p.Route}
		if _, ok := allowed[key]; !ok || v.Start.Before(c.Start) || v.End.After(c.End) {
			continue
		}
		legs = append(legs, plan.add(routedCall{attendant: key.attendant, attendantUPN: appUPNs[key.attendant], queue: key.queue, queueUPN: appUPNs[key.queue],
			conference: v.ConferenceID, dialog: v.DialogID, start: v.Start, end: v.End})...)
	}
	return legs
}
