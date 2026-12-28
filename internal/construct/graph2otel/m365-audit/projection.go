// SPDX-License-Identifier: AGPL-3.0-only

package m365audit

import (
	"context"
	"fmt"
	"math/rand/v2"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// NewProjection prepares one tenant's offline audit projection. An empty
// transport selects Audit Query.
func NewProjection(transport common.Transport) (common.Family, error) {
	return Config{Transport: transport}.projection()
}

func (c Config) projection() (common.Family, error) {
	transport := c.Transport
	var collector common.Collector
	var lag, duration time.Duration
	switch transport {
	case "", common.TransportAuditQuery:
		collector = common.Collector{Name: "m365.unified_audit", Transport: common.TransportAuditQuery, Interval: 30 * time.Minute}
		lag = time.Hour
		// Model the job completing on the first status check after the
		// pinned jobpipeline.DefaultPollInitial delay.
		duration = 5 * time.Second
	case common.TransportO365Activity:
		collector = common.Collector{Name: "m365.activity", Transport: common.TransportO365Activity, Interval: 10 * time.Minute}
		lag = 5 * time.Minute
		// Allow a second for a small activity feed window, as for the
		// other M365 fixture reads. This is synthetic source latency.
		duration = time.Second
	default:
		return common.Family{}, fmt.Errorf("m365 audit transport %q must be audit_query or o365_activity", transport)
	}
	clock := common.Clock{Interval: collector.Interval, PublicationLag: lag}
	var lastEnd time.Time
	return common.Family{
		Collectors: []common.Collector{collector},
		Signals:    []core.SignalClass{core.OTLPMetrics, core.OTLPLogs},
		Emit: func(ctx context.Context, tick *common.Tick) error {
			tick.Emitter.CollectorInterval(collector)
			from, to := clock.EventWindow(tick.Now)
			if !to.After(lastEnd) {
				return nil
			}
			tick.Source(collector.Name)
			result, err := c.emitWindow(ctx, tick, collector.Transport, from, to)
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			tick.RecordCompletedPoll(common.CompletedPoll{
				Collector: collector.Name, Finished: tick.Now, Duration: duration,
				Result: result, Watermark: &to,
			})
			lastEnd = to
			return nil
		},
	}, nil
}

func (c Config) emitWindow(ctx context.Context, tick *common.Tick, transport common.Transport, from, to time.Time) (common.PollResult, error) {
	if tick.Shape.Paused() || len(tick.World.Users) == 0 {
		return common.PollEmpty, nil
	}
	variants, err := c.variants(tick.World, from, to)
	if err != nil {
		return "", err
	}
	usersBySite := make(map[string][]common.User, len(tick.World.Sites))
	for _, user := range tick.World.Users {
		usersBySite[user.SiteID] = append(usersBySite[user.SiteID], user)
	}
	rng := rand.New(rand.NewPCG(tick.World.Seed^0x9af88746465a52a1, uint64(to.Unix())))
	result := common.PollEmpty
	window := to.Sub(from)
	for _, site := range tick.World.Sites {
		users := usersBySite[site.ID]
		// Model a conservative subset of Office activity, not the raw firehose:
		// roughly one distinct audited file/mail access per 90 active minutes
		// per person, plus occasional Teams sign-outs in the broader query feed.
		// Bound the batch to the active population at extreme volume settings.
		activity := common.ArrivalFactor(tick.Shape, site, from.Add(window/2))
		expected := float64(len(users)) * min(1, activity*window.Minutes()/90)
		if !(expected > 0) {
			continue
		}
		count := int(expected)
		if rng.Float64() < expected-float64(count) {
			count++
		}
		for range count {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			result = common.PollSuccess
			eventTime := from.Add(time.Duration(rng.Int64N(int64(window/time.Second))+1) * time.Second)
			user := users[rng.IntN(len(users))]
			action := chooseAction(rng, transport)
			tick.Rows(1)
			tick.Emitter.Log(transport, auditRecord(tick.World.TenantID, transport, user, action, eventTime))
		}
	}
	for _, record := range variants {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		tick.Rows(1)
		tick.Emitter.Log(transport, record)
		result = common.PollSuccess
	}
	return result, nil
}

type action struct {
	workload, operation, recordType, recordTypeID, result string
}

// Operations and record types come from the pinned unifiedaudit filter and
// mapper, activity recordtypes.go and Teams audit fixture. Only model ordinary
// user actions: no mailbox, document, meeting, or message contents.
func chooseAction(rng *rand.Rand, transport common.Transport) action {
	switch n := rng.IntN(20); {
	case n < 9:
		return action{"SharePoint", "FileAccessed", "SharePointFileOperation", "6", "Success"}
	case n < 15:
		return action{"OneDrive", "FileAccessed", "SharePointFileOperation", "6", "Success"}
	case n < 19 || transport == common.TransportO365Activity:
		return action{"Exchange", "MailItemsAccessed", "ExchangeItemAggregated", "50", ""}
	default:
		return action{"MicrosoftTeams", "TeamsUserSignedOut", "MicrosoftTeams", "25", "Successful"}
	}
}

func auditRecord(tenant string, transport common.Transport, user common.User, a action, timeOfAction time.Time) otlp.LogRecord {
	attrs := map[string]any{
		"id": ledger.NewEventGUID(), "record_type": a.recordType, "operation": a.operation,
		"workload": a.workload, "service": a.workload,
		"user_id": user.UPN, "user_key": user.ID, "user_type": "Regular",
	}
	if transport == common.TransportO365Activity {
		attrs["organization_id"] = tenant
		attrs["record_type_id"] = a.recordTypeID
		attrs["user_type_id"] = "0"
	}
	if a.result != "" {
		attrs["result_status"] = a.result
	}
	return otlp.LogRecord{
		EventName: "m365.audit", Time: timeOfAction, Severity: otlp.SeverityInfo,
		Attrs: attrs, Body: fmt.Sprintf("%s by %s [%s]", a.operation, user.UPN, a.workload),
	}
}
