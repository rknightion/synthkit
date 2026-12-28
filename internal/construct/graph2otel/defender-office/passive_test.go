// SPDX-License-Identifier: AGPL-3.0-only

package defenderoffice_test

import (
	"testing"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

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
