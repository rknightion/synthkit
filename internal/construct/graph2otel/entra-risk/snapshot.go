// SPDX-License-Identifier: AGPL-3.0-only

package entrarisk

import (
	"fmt"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	day        = 24 * time.Hour
	riskLevel  = "medium"
	riskDetail = "none"
	atRisk     = "atRisk"
	dismissed  = "dismissed"
)

// One finding per thousand subjects per day is an uncalibrated modelling assumption.
// The seed spreads the source cadence without consuming another family's random stream.
type schedule struct {
	period int64
	phase  int64
}

func scheduleFor(seed uint64, subjects int) schedule {
	period := int64(1000*day/time.Second) / int64(subjects)
	return schedule{period: period, phase: int64(seed % uint64(period))}
}

func subjectSlot(index int64, subjects int) int {
	n := int64(subjects)
	return int((index%n + n) % n)
}

func (s schedule) at(index int64) time.Time {
	return time.Unix(s.phase+s.period*index, 0).UTC()
}

func (s schedule) latest(at time.Time) int64 {
	seconds := at.Unix() - s.phase
	index := seconds / s.period
	if seconds%s.period < 0 {
		index--
	}
	return index
}

func userAt(w *common.World, index int64) common.User {
	return w.Users[subjectSlot(index, len(w.Users))]
}

func emitSnapshot(t *common.Tick, schedule schedule, boundary time.Time) {
	counts := map[string]int{}
	last := schedule.latest(boundary)
	for count := 0; count < len(t.World.Users); count++ {
		index := last - int64(count)
		finding := schedule.at(index)
		age := boundary.Sub(finding)
		if age >= 7*day {
			break
		}
		user := userAt(t.World, index)
		state, updated := atRisk, finding
		if age >= day {
			state, updated = dismissed, finding.Add(day)
		}
		counts[state]++
		t.Rows(1)
		t.Emitter.Log(common.TransportGraph, otlp.LogRecord{
			EventName: "entra.risky_user", Severity: otlp.SeverityInfo,
			Body: fmt.Sprintf("risky user %s: risk_level=%s risk_state=%s", user.UPN, riskLevel, state),
			Attrs: map[string]any{
				"id": user.ID, "user_principal_name": user.UPN, "user_display_name": user.DisplayName,
				"risk_level": riskLevel, "risk_state": state, "risk_detail": riskDetail,
				"risk_last_updated": updated.Format(time.RFC3339), "is_deleted": false, "is_processing": false,
			},
		})
	}
	var points []otlp.NumberPoint
	for _, state := range []string{atRisk, dismissed} {
		if n := counts[state]; n > 0 {
			points = append(points, otlp.NumberPoint{Attrs: map[string]any{"risk_level": riskLevel, "risk_state": state}, Time: t.Now, Value: float64(n)})
		}
	}
	if len(points) > 0 {
		t.Emitter.Metric(otlp.Metric{
			Name: "entra.risky_users.total", Unit: "{user}", Kind: otlp.MetricGauge,
			Description: "Current count of risky Entra users, by risk level and risk state.", Numbers: points,
		})
	}
}
