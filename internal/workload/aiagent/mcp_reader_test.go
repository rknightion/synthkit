// SPDX-License-Identifier: AGPL-3.0-only

package aiagent

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMCPReaderSelection(t *testing.T) {
	agent := codingAgent()
	agent.Tools = append(agent.Tools, "mcp__fs__read", "mcp__workspace__read", "mcp__archive__read", "mcp__fs__write")
	readers := map[string]bool{}
	for i := range 40 {
		draw := fmt.Sprintf("task-%d", i)
		var first []string
		for replay := range 2 {
			r := fixedReq(fmt.Sprintf("%s-%d", draw, replay), time.Minute)
			r.AgentShapeSeed = draw
			gens, _, _, _ := buildConversation(ResourceID{}, agent, r)
			var names []string
			calls := map[string]string{}
			for _, g := range gens {
				for _, m := range g.Input {
					for _, p := range m.Parts {
						if result := p.ToolResult; result != nil && calls[result.ToolCallID] != "" {
							if result.Name != calls[result.ToolCallID] {
								t.Fatalf("reader result %q for call %q", result.Name, calls[result.ToolCallID])
							}
							readers[result.Name] = true
						}
					}
				}
				for _, call := range outputToolCalls(g) {
					if strings.HasPrefix(call.Name, "mcp__") {
						calls[call.ID] = call.Name
						names = append(names, call.Name)
					}
				}
			}
			if replay == 0 {
				first = names
			} else if !reflect.DeepEqual(names, first) {
				t.Fatalf("same draw selected %v then %v", first, names)
			}
		}
	}
	if !reflect.DeepEqual(readers, map[string]bool{"mcp__fs__read": true, "mcp__workspace__read": true, "mcp__archive__read": true}) {
		t.Fatalf("matched reader names = %v", readers)
	}
}
