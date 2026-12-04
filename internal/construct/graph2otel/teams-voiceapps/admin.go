// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	aaCollector   = "teams.auto_attendants"
	cqCollector   = "teams.call_queues"
	aaConfig      = "teams.auto_attendant"
	cqConfig      = "teams.call_queue"
	cqDiagnostic  = "teams.call_queue_diagnostic"
	adminInterval = time.Hour
)

type attendantConfig struct {
	id, name, account string
	queueAccounts     []string
}

type queueConfig struct {
	id, name, account string
	routing           *int
	agents            []queueAgent
	timeout, alert    time.Duration
	overflow          int
}

type queueAgent struct {
	id, upn string
	optedIn bool
}
type queueDiagnostic struct{ level, message string }
type adminSnapshot struct {
	attendants  []attendantConfig
	queues      []queueConfig
	diagnostics []queueDiagnostic
}

func setList(a map[string]any, key string, list []string) {
	if list == nil {
		return
	}
	a[key+"_count"] = int64(len(list))
	if len(list) > 100 {
		a[key+"_truncated"] = "true"
		list = list[:100]
	}
	if len(list) > 0 {
		a[key] = slices.Clone(list)
	}
}

func one(s string) []string {
	if s == "" {
		return []string{}
	}
	return []string{s}
}

func configHash(a map[string]any) string {
	h := sha256.New()
	for _, key := range slices.Sorted(maps.Keys(a)) {
		value, _ := json.Marshal(a[key])
		fmt.Fprintf(h, "%s\x00%s\n", key, value)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func twin(body string, a map[string]any) otlp.LogRecord {
	// The pinned Teams Admin mapper sets its flags to strings before hashing.
	a["config_sha256"] = configHash(a)
	a["config_hash_version"] = int64(1)
	// The admin hash sees the arrays. The pinned OTLP log mapper serialises
	// string lists as comma-separated string attributes after hashing.
	for key, value := range a {
		if list, ok := value.([]string); ok {
			a[key] = strings.Join(list, ",")
		}
	}
	return otlp.LogRecord{Body: body, Attrs: a, Severity: otlp.SeverityInfo}
}

func (c attendantConfig) twin() otlp.LogRecord {
	const prefix = "auto_attendant_"
	a := map[string]any{
		prefix + "call_flow_count":            int64(1), // The one modelled flow is the default menu.
		prefix + "schedule_count":             int64(0),
		prefix + "voice_response_enabled":     "false",
		prefix + "mainline_attendant_enabled": "false",
	}
	putText(a, prefix+"id", c.id)
	putText(a, prefix+"name", c.name)
	setList(a, prefix+"application_instances", one(c.account))
	setList(a, prefix+"authorized_users", []string{})
	setList(a, prefix+"hide_authorized_users", []string{})
	setList(a, prefix+"call_handling_types", []string{})
	setList(a, prefix+"greeting_texts", []string{"Thank you for calling."})
	actions, types := make([]string, 0, len(c.queueAccounts)+1), make([]string, 0, len(c.queueAccounts)+1)
	prompts := []string{}
	if len(c.queueAccounts) != 0 {
		prompts = []string{"Use the keypad to select an option."}
	}
	for range c.queueAccounts {
		actions = append(actions, "TransferCallToTarget")
		types = append(types, "ApplicationEndpoint")
	}
	setList(a, prefix+"menu_prompt_texts", prompts)
	setList(a, prefix+"menu_option_actions", append(actions, "DisconnectCall"))
	setList(a, prefix+"menu_option_target_types", append(types, "none"))
	setList(a, prefix+"menu_target_ids", append([]string{}, c.queueAccounts...))
	return twin("auto attendant "+c.name, a)
}

func (c queueConfig) routingMethod() string {
	methods := [...]string{"Attendant", "Serial", "RoundRobin", "LongestIdle"}
	if c.routing != nil && *c.routing >= 0 && *c.routing < len(methods) {
		return methods[*c.routing]
	}
	return "unknown"
}

func (c queueConfig) twin(method string) otlp.LogRecord {
	const prefix = "call_queue_"
	a := map[string]any{
		prefix + "routing_method":  method,
		prefix + "overflow_action": "DisconnectWithBusy", prefix + "overflow_action_raw": int64(0),
		prefix + "timeout_action": "Disconnect", prefix + "timeout_action_raw": int64(0),
		prefix + "no_agent_action": "Queue", prefix + "no_agent_action_raw": int64(0),
		prefix + "no_agent_apply_to": "NewCalls", prefix + "no_agent_apply_to_raw": int64(0),
		prefix + "conference_mode":                        "true",
		prefix + "enable_wrap_time":                       "false",
		prefix + "wrap_time_duration_seconds":             int64(0),
		prefix + "allow_opt_out":                          "true",
		prefix + "agents_capped":                          "false",
		prefix + "agents_in_sync_with_distribution_lists": "false",
		prefix + "presence_aware_routing":                 "false",
		prefix + "is_callback_enabled":                    "false",
		prefix + "use_default_music_on_hold":              "true",
	}
	putText(a, prefix+"id", c.id)
	putText(a, prefix+"name", c.name)
	if c.routing != nil {
		a[prefix+"routing_method_raw"] = int64(*c.routing)
	}
	if c.timeout > 0 {
		// The pinned callqueues mapper keeps whole seconds as integers and
		// fractional seconds as doubles. Do not truncate the routing timeout.
		if c.timeout%time.Second == 0 {
			a[prefix+"timeout_threshold_seconds"] = int64(c.timeout / time.Second)
		} else {
			a[prefix+"timeout_threshold_seconds"] = c.timeout.Seconds()
		}
	}
	if c.alert > 0 {
		a[prefix+"agent_alert_time_seconds"] = int64(c.alert / time.Second)
	}
	if c.overflow > 0 {
		a[prefix+"overflow_threshold"] = int64(c.overflow)
	}
	setList(a, prefix+"application_instances", one(c.account))
	for _, list := range []string{"authorized_users", "obo_resource_account_ids", "distribution_lists", "compliance_recording_for_call_queue_ids",
		"overflow_prompt_texts", "overflow_prompt_file_names", "timeout_prompt_texts", "timeout_prompt_file_names", "no_agent_prompt_texts", "no_agent_prompt_file_names"} {
		setList(a, prefix+list, []string{})
	}
	ids := make([]string, 0, len(c.agents))
	var optedIn int64
	for _, agent := range c.agents {
		if agent.id != "" {
			ids = append(ids, agent.id)
		}
		if agent.optedIn {
			optedIn++
		}
	}
	setList(a, prefix+"agent_ids", ids)
	a[prefix+"agent_opt_in_count"] = optedIn
	return twin("call queue "+c.name, a)
}

type adminPoll struct {
	last, lastObservation time.Time
	queueCount            otlp.Metric
}

func (p *adminPoll) poll(now time.Time, mode common.AreaMode, snapshot adminSnapshot, log func(string, otlp.LogRecord), metric func(otlp.Metric), complete func(common.CompletedPoll)) {
	// Runner owns observation cadence. Reject duplicate and older ticks.
	if !now.After(p.lastObservation) {
		return
	}
	p.lastObservation = now.Round(0)
	active := mode != common.AreaMuted
	grid := now.UTC().Truncate(adminInterval)
	if grid.After(p.last) {
		p.last = grid
		p.projectInventory(snapshot, active, log)
		completeInventory(now, aaCollector, len(snapshot.attendants), complete)
		if active {
			publishDiagnostics(snapshot.diagnostics, log)
		}
		completeInventory(now, cqCollector, len(snapshot.queues), complete)
	} else if mode == common.AreaResumed {
		// Read current configuration without claiming an Admin response or
		// advancing the hourly grid. Only a due poll has diagnostics.
		p.projectInventory(snapshot, true, log)
	}
	if active && len(p.queueCount.Numbers) != 0 {
		m := p.queueCount
		m.Numbers = slices.Clone(m.Numbers)
		for i := range m.Numbers {
			m.Numbers[i].Time = now
		}
		metric(m)
	}
}

func completeInventory(now time.Time, collector string, rows int, complete func(common.CompletedPoll)) {
	result := common.PollEmpty
	if rows > 0 {
		result = common.PollSuccess
	}
	complete(common.CompletedPoll{Collector: collector, Finished: now, Result: result})
}

func (p *adminPoll) projectInventory(snapshot adminSnapshot, active bool, log func(string, otlp.LogRecord)) {
	if active {
		for _, c := range snapshot.attendants {
			log(aaConfig, c.twin())
		}
	}
	counts := make(map[string]int)
	for _, c := range snapshot.queues {
		method := c.routingMethod()
		counts[method]++
		if active {
			log(cqConfig, c.twin(method))
		}
	}
	p.queueCount = otlp.Metric{Name: "teams.call_queue.count", Unit: "{call_queue}", Kind: otlp.MetricGauge,
		Description: "Teams call queues by routing method. A queue whose routing method is missing or not a known integer counts under unknown, so the total equals the number of queues."}
	for _, method := range slices.Sorted(maps.Keys(counts)) {
		p.queueCount.Numbers = append(p.queueCount.Numbers, otlp.NumberPoint{Value: float64(counts[method]), Attrs: map[string]any{"routing_method": method}})
	}
}

func publishDiagnostics(diagnostics []queueDiagnostic, log func(string, otlp.LogRecord)) {
	order := make([]queueDiagnostic, 0, len(diagnostics))
	repeats := make(map[queueDiagnostic]int64)
	for _, d := range diagnostics {
		if repeats[d] == 0 {
			order = append(order, d)
		}
		repeats[d]++
	}
	for _, d := range order {
		severity := otlp.SeverityInfo
		switch {
		case strings.EqualFold(d.level, "warning"):
			severity = otlp.SeverityWarn
		case strings.EqualFold(d.level, "error"):
			severity = otlp.SeverityError
		}
		a := map[string]any{"call_queue_diagnostic_count": repeats[d]}
		putText(a, "call_queue_diagnostic_level", d.level)
		putText(a, "call_queue_diagnostic_message", d.message)
		log(cqDiagnostic, otlp.LogRecord{Body: d.message, Severity: severity, Attrs: a})
	}
}
