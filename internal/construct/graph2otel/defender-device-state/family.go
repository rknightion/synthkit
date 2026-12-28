// SPDX-License-Identifier: AGPL-3.0-only

// Package defenderdevicestate owns the graph2otel defender-device-state family.
package defenderdevicestate

import (
	"context"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
)

// Config gates the defender-device-state family.
type Config struct {
	// Enabled turns on this family. Omitted or false emits nothing for this family.
	Enabled bool `yaml:"enabled,omitempty"`
}

const (
	deviceNetwork     = "defender.device_network"
	deviceNetworkInfo = "defender.device_network_info"
	deviceLogon       = "defender.device_logon"
	deviceEvent       = "defender.device_event"
	deviceInfo        = "defender.device_info"

	// Pinned graph2otel internal/blobpipeline/blobpipeline.go.
	pollInterval = 15 * time.Minute
	// Synthetic source delay: the sensor observation precedes blob ingestion
	// by minutes. This is not a change to the collector's poll interval.
	publicationLag = 2 * time.Minute
)

// Build exposes the standalone interval when no tenant roster is available.
// The runner uses BuildWithRoster for all five collectors.
func (c Config) Build() (common.Family, error) {
	return common.IntervalStub(c.Enabled, common.Collector{
		Name: "defender.device_network", Transport: common.TransportBlob, Interval: 15 * time.Minute,
	}), nil
}

// BuildWithRoster prepares passive observations for an explicit endpoint cohort
// from tenantID's World. An empty roster selects no endpoints. Build remains
// the catalogue's interval-only stub.
func (c Config) BuildWithRoster(tenantID string, roster []devicefacts.Device) (common.Family, error) {
	if !c.Enabled {
		return common.Family{}, nil
	}
	if tenantID == "" || common.CanonicalTenantID(tenantID) != tenantID {
		return common.Family{}, fmt.Errorf("defender device-state roster requires a canonical tenant ID")
	}
	byUser := make(map[string]devicefacts.Device, len(roster))
	machines := make(map[devicefacts.DefenderMachineID]bool, len(roster))
	for _, row := range roster {
		if row.UserID == "" || row.SiteID == "" || row.Name == "" || row.DefenderID == "" {
			return common.Family{}, fmt.Errorf("defender device-state roster lacks a user, site or machine identity")
		}
		if _, exists := byUser[row.UserID]; exists || machines[row.DefenderID] {
			return common.Family{}, fmt.Errorf("defender device-state roster repeats a user or machine")
		}
		byUser[row.UserID], machines[row.DefenderID] = row, true
	}
	collectors := make([]common.Collector, 0, 5)
	for _, name := range []string{deviceEvent, deviceInfo, deviceLogon, deviceNetwork, deviceNetworkInfo} {
		collectors = append(collectors, common.Collector{Name: name, Transport: common.TransportBlob, Interval: pollInterval})
	}
	p := polls{collectors: collectors, tenantID: tenantID, roster: byUser}
	return common.Family{
		Collectors: collectors,
		Signals:    []core.SignalClass{core.OTLPLogs, core.OTLPMetrics},
		Emit:       p.emit,
	}, nil
}

type polls struct {
	collectors []common.Collector
	devices    []device
	last       time.Time
	tenantID   string
	roster     map[string]devicefacts.Device
}

func (p *polls) emit(ctx context.Context, tick *common.Tick) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if tick.World == nil || tick.World.TenantID != p.tenantID {
		return fmt.Errorf("defender device-state roster does not belong to this tenant")
	}
	if p.devices == nil {
		devices, err := devicesFor(tick.World, p.roster)
		if err != nil {
			return err
		}
		p.devices = devices
	}
	for _, collector := range p.collectors {
		tick.Emitter.CollectorInterval(collector)
	}
	clock := common.Clock{Interval: pollInterval, PublicationLag: publicationLag}
	_, source := clock.EventWindow(tick.Now)
	if !source.After(p.last) {
		return nil
	}
	// At cold start or after a missed tick, render the newest poll window
	// only. No durable blob checkpoint or historical replay is modelled.
	for _, c := range p.collectors {
		tick.Source(c.Name)
	}
	slot := source.Unix() / int64(pollInterval/time.Second)
	for _, d := range p.devices {
		if err := ctx.Err(); err != nil {
			return err
		}
		i := d.ordinal
		tick.Source(deviceInfo)
		tick.Rows(1)
		tick.Emitter.Log(common.TransportBlob, d.info(source))
		tick.Source(deviceNetworkInfo)
		tick.Rows(1)
		tick.Emitter.Log(common.TransportBlob, d.networkInfo(source))

		eventTime := source.Add(-time.Duration(i%45+1) * time.Second)
		local := eventTime.In(d.zone)
		if local.Weekday() == time.Saturday || local.Weekday() == time.Sunday {
			continue
		}
		hour, quarter := local.Hour(), local.Minute()/15
		// These are retained representative observations, not full traffic:
		// one service connection an hour at work, one local logon on arrival,
		// and one benign inventory-script observation per working week.
		if hour >= 8 && hour < 18 && quarter == i%4 && d.localIP != "" {
			tick.Source(deviceNetwork)
			tick.Rows(1)
			tick.Emitter.Log(common.TransportBlob, d.network(eventTime, reportID(slot, 1)))
		}
		if hour == 8+i%8/4 && quarter == i%4 {
			tick.Source(deviceLogon)
			tick.Rows(1)
			tick.Emitter.Log(common.TransportBlob, d.logon(eventTime, reportID(slot, 2)))
		}
		if hour == 11 && quarter == i%4 && local.Weekday() == time.Monday+time.Weekday(i%5) {
			tick.Source(deviceEvent)
			tick.Rows(1)
			tick.Emitter.Log(common.TransportBlob, d.event(eventTime, reportID(slot, 3)))
		}
	}
	for _, c := range p.collectors {
		tick.CompleteSource(ctx, c.Name, nil)
	}
	p.last = source
	return nil
}

// The source tables use a small resetting numeric ReportId; affected device
// and timestamp are part of its identity. Different tables in one poll get
// different sequence numbers, not fabricated GUIDs in a numeric field.
func reportID(slot int64, table int) float64 {
	return float64((slot%10000+10000)%10000*3 + int64(table))
}
