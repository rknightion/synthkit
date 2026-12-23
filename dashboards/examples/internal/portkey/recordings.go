// SPDX-License-Identifier: AGPL-3.0-only

package portkey

import (
	"sort"
	"strings"

	"github.com/rknightion/synthkit/dashboard"
)

// Recordings defines the retry and fallback rules for a blueprint's Portkey export logs.
// The caller supplies the UIDs because Grafana identities belong to the blueprint.
func Recordings(envs []dashboard.EnvRef, retryUID, fallbackUID string) []dashboard.RecordingRule {
	stream := streamSelector(envs)
	return []dashboard.RecordingRule{
		{
			UID:         retryUID,
			Record:      "llm_retries_total",
			Datasource:  "loki",
			Expr:        `sum by (env, provider) (count_over_time(` + stream + ` | json | retry_count > 0 [5m]))`,
			IntervalSec: 300,
		},
		{
			UID:         fallbackUID,
			Record:      "llm_fallbacks_total",
			Datasource:  "loki",
			Expr:        `sum by (env, provider) (count_over_time(` + stream + " | json | fallback=`true` [5m]))",
			IntervalSec: 300,
		},
	}
}

// Portkey export streams carry env, not a blueprint label. Without an environment
// regex the selector matches all Portkey export streams, as for an empty manifest.
func streamSelector(envs []dashboard.EnvRef) string {
	names := make([]string, len(envs))
	for i, env := range envs {
		names[i] = env.Name
	}
	sort.Strings(names)
	selector := `{source="portkey"`
	if envRegex := strings.Join(names, "|"); envRegex != "" {
		selector += `,env=~"` + envRegex + `"`
	}
	return selector + "}"
}
