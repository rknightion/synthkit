// SPDX-License-Identifier: AGPL-3.0-only

package defenderoffice_test

import (
	"reflect"
	"testing"
	"time"

	office "github.com/rknightion/synthkit/internal/construct/graph2otel/defender-office"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestOfficeBuildKeepsIntervalStub(t *testing.T) {
	collector := common.Collector{Name: "defender.quarantine", Transport: common.TransportExchangeOnline, Interval: 15 * time.Minute}
	for _, enabled := range []bool{false, true} {
		family, err := (office.Config{Enabled: enabled}).Build()
		if err != nil {
			t.Fatal(err)
		}
		if !enabled {
			if !reflect.DeepEqual(family, common.Family{}) {
				t.Fatal("disabled Office registers a collector or callback")
			}
			continue
		}
		if !reflect.DeepEqual(family.Collectors, []common.Collector{collector}) || !reflect.DeepEqual(family.Signals, []core.SignalClass{core.OTLPMetrics}) || family.Emit == nil || family.AccountPolls != nil || family.AfterPolls != nil {
			t.Fatalf("enabled Office no longer has the foundation interval stub: %+v", family)
		}
		out := &capture{t: t}
		if err := family.Emit(t.Context(), &common.Tick{Emitter: out}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(out.intervals, []common.Collector{collector}) || len(out.logs) != 0 || len(out.metrics) != 0 {
			t.Fatalf("stub emitted something other than the collector interval: %+v", out)
		}
	}
}

type capture struct {
	t          *testing.T
	logs       []otlp.LogRecord
	metrics    []otlp.Metric
	transports map[string]common.Transport
	intervals  []common.Collector
}

func (c *capture) Log(tr common.Transport, r otlp.LogRecord) {
	c.logs = append(c.logs, r)
	if c.transports == nil {
		c.transports = map[string]common.Transport{}
	}
	if prev, ok := c.transports[r.EventName]; ok && prev != tr {
		c.t.Errorf("inconsistent transport for %s", r.EventName)
	}
	c.transports[r.EventName] = tr
}

func (c *capture) CollectorInterval(collector common.Collector) {
	c.intervals = append(c.intervals, collector)
}

func (c *capture) Metric(m otlp.Metric)      { c.metrics = append(c.metrics, m) }
func (c *capture) ProcessMetric(otlp.Metric) { c.t.Error("unexpected process metric") }
func (c *capture) StartupLog(otlp.LogRecord) { c.t.Error("unexpected startup event") }
func (c *capture) SeriesTotal()              { c.t.Error("unexpected series total") }
