// SPDX-License-Identifier: AGPL-3.0-only

package entrapolicy

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// ProjectInventory renders one fictional configured-posture snapshot from the
// read-only tenant world at a caller-supplied collection time. It registers no
// collectors and neither schedules nor reports completed polls. The emitter
// owns tenant and observation stamps; the snapshots have no source event time.
// Config.Build does not call this projector.
func ProjectInventory(world *common.World, now time.Time, emitter common.Emitter) {
	s := snapshot{World: world, Now: now, Emitter: emitter}
	agreements(s)
	authenticationMethods(s)
	authenticationStrength(s)
	conditionalAccess(s)
	crossTenantAccess(s)
	globalSecureAccess(s)
	relatedTenants(s)
	tenantPolicy(s)
}

type attrs = map[string]any

type snapshot struct {
	World   *common.World
	Now     time.Time
	Emitter common.Emitter
}

func (s snapshot) log(name, body string, a attrs) {
	s.Emitter.Log(common.TransportGraph, otlp.LogRecord{
		EventName: name, Severity: otlp.SeverityInfo, Body: body, Attrs: a,
	})
}

func (s snapshot) gauge(name, unit string, points ...otlp.NumberPoint) {
	if len(points) == 0 {
		return
	}
	for i := range points {
		points[i].Time = s.Now
	}
	s.Emitter.Metric(otlp.Metric{Name: name, Unit: unit, Kind: otlp.MetricGauge, Numbers: points})
}

func point(value float64, a attrs) otlp.NumberPoint {
	return otlp.NumberPoint{Attrs: a, Value: value}
}

func binary(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// Policy-local objects never substitute for identities owned by the shared world.
func (s snapshot) id(kind string, index int) string {
	h := sha256.Sum256(fmt.Appendf(nil, "entra-policy/%s/%d/%s/%d", s.World.TenantID, s.World.Seed, kind, index))
	h[6] = h[6]&0xf | 0x80
	h[8] = h[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

// The pinned exporter joins []string attributes into one string on the log wire.
func cappedList(a attrs, key string, values []string, limit int) bool {
	if len(values) == 0 {
		return false
	}
	a[key] = strings.Join(values[:min(len(values), limit)], ",")
	return len(values) > limit
}

func targets(a attrs, prefix string, ids []string) {
	if len(ids) == 0 {
		return
	}
	truncated := cappedList(a, prefix+"_target_ids", ids, 50)
	a[prefix+"_target_count"] = float64(len(ids))
	a[prefix+"_targets_truncated"] = strconv.FormatBool(truncated)
}

func agreements(s snapshot) {
	// One employee terms-of-use agreement. Most employees have accepted;
	// a small fraction of responses are declined or still outstanding.
	accepted, declined := 0, 0
	for i := range s.World.Users {
		switch {
		case (i+1)%100 == 0:
			declined++
		case (i+1)%25 == 0: // No recorded response.
		default:
			accepted++
		}
	}
	id := s.id("agreement", 0)
	s.gauge("entra.agreements.total", "{agreement}", point(1, nil))
	s.gauge("entra.agreements.acceptances.total", "{acceptance}",
		point(float64(accepted), attrs{"agreement": id, "state": "accepted"}),
		point(float64(declined), attrs{"agreement": id, "state": "declined"}))
}
