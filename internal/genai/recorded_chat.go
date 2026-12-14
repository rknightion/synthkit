// SPDX-License-Identifier: AGPL-3.0-only

package genai

// Agent Observability reads these attributes on recorded model calls. The
// message keys are content and require explicit full capture.
const (
	AttrAgentVersion       = "gen_ai.agent.version"
	AttrSystemInstructions = "gen_ai.system_instructions"
	AttrRecord             = "agento11y.record"
	AttrInputMessages      = "gen_ai.input.messages"
	AttrOutputMessages     = "gen_ai.output.messages"
	LabelAgentName         = "gen_ai_agent_name"
	LabelAgentVersion      = "gen_ai_agent_version"
)
