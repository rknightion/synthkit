// SPDX-License-Identifier: AGPL-3.0-only

package aiagent

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/sigil"
)

// Only this synthetic catalogue entry may become a skill dimension. In particular,
// ordinary Pi reads and tools named "skill" on other hosts stay unclassified.
const reviewSkill = "code-review"

func skillTool(a AgentDecl) (tool, args string) {
	switch a.Archetype {
	case sigil.ArchetypeCodingClaudeCode:
		return "Skill", `{"skill":"` + reviewSkill + `"}`
	case sigil.ArchetypeCodingOpenCode:
		if strings.HasPrefix(a.Version, "1.") {
			return "skill", `{"name":"` + reviewSkill + `"}`
		}
		return "skill", `{"id":"` + reviewSkill + `"}`
	case sigil.ArchetypeCodingPi:
		return "read", `{"path":"/repo/.pi/skills/` + reviewSkill + `/SKILL.md"}`
	}
	return "", ""
}

func validateSkillLoads(a AgentDecl) error {
	tool, _ := skillTool(a)
	if tool == "" {
		return fmt.Errorf("ai_agent: skill_loads requires coding_claude_code, coding_opencode or coding_pi")
	}
	if !slices.Contains(a.Tools, tool) {
		return fmt.Errorf("ai_agent: skill_loads on %s requires tool %q", a.Archetype, tool)
	}
	return nil
}

// Add one load to the first tool-using turn. Preserve existing calls and bind
// the result to the same input as their results, including the final-turn case.
func addSkillLoad(a AgentDecl, sessionID string, turns []sigil.AssembledTurn, arts []turnArtifacts) {
	tool, args := skillTool(a)
	for i, turn := range turns {
		if turn.ToolCalls == 0 {
			continue
		}
		id := "toolu_" + ledger.SpanIDFromSeed(sessionID, "skill-load")[:12]
		arts[i].skillCallID = id
		out := &turn.Output[len(turn.Output)-1]
		out.Parts = append(out.Parts, sigil.Part{
			ProviderType: "tool_call",
			ToolCall:     &sigil.ToolCall{ID: id, Name: tool, InputJSON: []byte(args)},
		})
		turns[i].ToolCalls++
		input := turns[min(i+1, len(turns)-1)].Input
		result := &input[0]
		if i == len(turns)-1 {
			result = &input[len(input)-1]
		}
		result.Parts = append(result.Parts, sigil.Part{
			ProviderType: "tool_result",
			ToolResult:   &sigil.ToolResult{ToolCallID: id, Name: tool, Content: "Check changed behaviour and run the affected tests."},
		})
		return
	}
}

func (art turnArtifacts) skillName(call *sigil.ToolCall) string {
	if art.skillCallID != "" && art.skillCallID == call.ID {
		return reviewSkill
	}
	return ""
}
