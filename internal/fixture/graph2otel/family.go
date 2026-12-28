// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"context"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Collector is an enabled logical upstream collector, not a family slug.
// Families sharing a collector agree on its metadata.
type Collector struct {
	Name      string
	Transport Transport
	Interval  time.Duration
}

// Area identifies a runtime-selectable, built projection family.
type Area string

// AreaSelection selects output modes for one tick. Muted takes precedence.
type AreaSelection struct {
	Muted, Resumed []Area
}

// AreaMode applies only while a selected family's Emit is running.
type AreaMode uint8

const (
	AreaNormal AreaMode = iota
	AreaMuted
	AreaResumed
)

// Family is one declaration's renderer, including the signals and collector
// metadata it contributes. A disabled family has no callbacks or metadata.
// AccountPolls folds completed source facts into state, even when a producer
// returns an error. It must not emit telemetry. AfterPolls renders only when
// preparation, production and accounting all succeeded. Recurring logs are
// produced by Emit; the post-poll startup offer is not a recurring log source.
type Family struct {
	// RuntimeObservable opts an enabled business projection into running Emit
	// even while its output is muted.
	RuntimeObservable bool
	// Area is assigned by the composition root to an opted-in family.
	Area              Area
	Collectors        []Collector
	Signals           []core.SignalClass
	Emit              func(context.Context, *Tick) error
	Observer          *ExportObserver
	AccountPolls      func(*Tick) error
	AfterPolls        func(context.Context, *Tick) error
	NativeLogSchedule core.NativeLogSchedule
}

// Tick supplies the current collection time and the shared tenant inventory.
// World and Collectors are read-only; Emit calls for this tick are serial.
type Tick struct {
	World   *World
	Now     time.Time
	Shape   *shape.Engine
	Emitter Emitter
	// AreaMode lets a projection keep source state warm without counting muted observations.
	AreaMode   AreaMode
	Collectors []Collector
	Polls      *PollBatch
	Handoffs   map[string]*Handoff
	Process    ExporterProcess
	// CollectorPaused queries the exporter's immutable selection for this tick.
	CollectorPaused func(name string) bool
	// FreshArea reports this tick's selected resume edges, even during Prepare.
	// Muted, empty and unsupported areas are false. A nil lookup means no edge.
	FreshArea func(Area) bool
}

// CollectorActive reports whether a declared collector has an active contributor.
// Standalone ticks with no selection treat the entire declared roster as active.
func (t *Tick) CollectorActive(name string) bool {
	return t.CollectorPaused == nil || !t.CollectorPaused(name)
}

// Emitter is the family-facing native OTLP port. The construct owns resource
// identity, tenant/transport stamping and delivery.
type Emitter interface {
	Log(Transport, otlp.LogRecord)
	StartupLog(otlp.LogRecord)
	Metric(otlp.Metric)
	ProcessMetric(otlp.Metric)
	CollectorInterval(Collector)
	SeriesTotal()
}

// ScheduledLog stages a genuine witness. Standalone inventory emitters can
// record it as an ordinary log without implementing readiness metadata.
func ScheduledLog(e Emitter, key string, transport Transport, record otlp.LogRecord) {
	if w, ok := e.(interface {
		ScheduledLog(string, Transport, otlp.LogRecord)
	}); ok {
		w.ScheduledLog(key, transport, record)
		return
	}
	e.Log(transport, record)
}

// IntervalStub exports the registered collector's observed configuration only.
// It makes no claims about successful polls or coverage of business signals.
func IntervalStub(enabled bool, collector Collector) Family {
	if !enabled {
		return Family{}
	}
	return Family{
		Collectors: []Collector{collector},
		Signals:    []core.SignalClass{core.OTLPMetrics},
		Emit: func(_ context.Context, tick *Tick) error {
			tick.Emitter.CollectorInterval(collector)
			return nil
		},
	}
}

// Transport distinguishes the pinned producer's collection transports.
// These strings come from graph2otel internal/telemetry/transport.go at 752c2ae.
type Transport string

const (
	TransportGraph          Transport = "graph"
	TransportBlob           Transport = "blob"
	TransportO365Activity   Transport = "o365_activity"
	TransportAuditQuery     Transport = "audit_query"
	TransportReportExport   Transport = "report_export"
	TransportMDCA           Transport = "mdca"
	TransportExchangeOnline Transport = "exchange_online"
	TransportVAAC           Transport = "vaac"
	TransportTeamsAdmin     Transport = "teams_admin"
)

// Valid reports whether the transport belongs to the pinned log vocabulary.
func (t Transport) Valid() bool {
	switch t {
	case TransportGraph, TransportBlob, TransportO365Activity, TransportAuditQuery, TransportReportExport, TransportMDCA, TransportExchangeOnline, TransportVAAC, TransportTeamsAdmin:
		return true
	default:
		return false
	}
}
