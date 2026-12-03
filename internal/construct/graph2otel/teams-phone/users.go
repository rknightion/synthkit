// SPDX-License-Identifier: AGPL-3.0-only

package teamsphone

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const usersCollector = "teams.user_configuration"

type userRow struct {
	id, upn, accountType, created, modified string
	voice                                   *bool
	features                                []string
	policies                                []effectivePolicy
	telephoneNumbers                        []telephoneAssignment
}

type effectivePolicy struct {
	PolicyType       string            `json:"policyType,omitempty"`
	PolicyAssignment *policyAssignment `json:"policyAssignment,omitempty"`
}

type policyAssignment struct {
	AssignmentType string `json:"assignmentType,omitempty"`
	DisplayName    string `json:"displayName,omitempty"`
	PolicyID       string `json:"policyId,omitempty"`
}

type telephoneAssignment struct {
	Category  string `json:"assignmentCategory,omitempty"`
	Telephone string `json:"telephoneNumber,omitempty"`
}

func projectUsers(now time.Time, id string, rows []userRow) snapshot {
	logs := make([]twin, 0, len(rows)+1)
	counts := make(map[[2]string]int)
	const callingPolicy, routingPolicy = "TeamsCallingPolicy", "OnlineVoiceRoutingPolicy"
	policies := map[string]int{"unknown": 0, callingPolicy: 0, routingPolicy: 0}
	for _, row := range rows {
		attrs := present(map[string]string{
			"id": row.id, "user_principal_name": row.upn, "account_type": row.accountType,
			"created_date_time": row.created, "modified_date_time": row.modified,
		})
		voice := "unknown"
		if row.voice != nil {
			voice = strconv.FormatBool(*row.voice)
			attrs["enterprise_voice_enabled"] = voice
		}
		setList(attrs, "feature_types", row.features)
		setJSON(attrs, "effective_policy_assignments", row.policies)
		setJSON(attrs, "telephone_numbers", row.telephoneNumbers)
		attrs["snapshot_id"] = id
		logs = append(logs, twin{"m365.teams.user_configuration", "Teams Phone user configuration", attrs})
		accountType := bucket(row.accountType, "user", "resourceAccount", "guest", "sfbOnPremUser", "unknown", "unknownFutureValue", "ineligibleUser")
		counts[[2]string{accountType, voice}]++
		for _, policy := range row.policies {
			if policy.PolicyAssignment != nil && *policy.PolicyAssignment != (policyAssignment{}) {
				policies[bucket(policy.PolicyType, callingPolicy, routingPolicy)]++
			}
		}
	}
	points := make([]otlp.NumberPoint, 0, len(counts))
	for _, k := range slices.SortedFunc(maps.Keys(counts), func(a, b [2]string) int {
		return slices.Compare(a[:], b[:])
	}) {
		points = append(points, point(now, counts[k], map[string]any{"account_type": k[0], "enterprise_voice_enabled": k[1]}))
	}
	policyPoints := make([]otlp.NumberPoint, 0, len(policies))
	for _, k := range slices.Sorted(maps.Keys(policies)) {
		policyPoints = append(policyPoints, point(now, policies[k], map[string]any{"policy_type": k}))
	}
	return snapshot{
		logs: append(logs, completion(usersCollector, id, len(rows))),
		metrics: []otlp.Metric{
			gauge("m365.teams.user_configuration.users", "{user}", "Teams users by account type and enterprise voice state.", points),
			gauge("m365.teams.user_configuration.effective_policy_assignments", "{policy}", "Reported Teams user effective policy assignments by policy type.", policyPoints),
		},
	}
}

func setJSON[T effectivePolicy | telephoneAssignment](attrs map[string]any, name string, rows []T) {
	if len(rows) != 0 {
		// These types have only strings and pointers to strings-only structs.
		encoded, _ := json.Marshal(rows)
		attrs[name] = string(encoded)
	}
}
