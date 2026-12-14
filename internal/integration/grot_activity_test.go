// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"os"
	"testing"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/workload/aiagent"
)

func TestGrotCodingProjects(t *testing.T) {
	raw, err := os.ReadFile("../../blueprints/grot-coding.yaml")
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := blueprint.Load(raw, runner.Catalog())
	if err != nil {
		t.Fatal(err)
	}
	first := map[string]aiagent.AgentDecl{}
	switched := map[string]bool{}
	for _, fleet := range resolved.Workloads {
		cfg := fleet.Config.(*aiagent.Config)
		for _, agent := range cfg.Agents {
			user := agent.Tags["user"]
			if other, ok := first[user]; ok {
				if other.Tags["team"] != agent.Tags["team"] {
					t.Errorf("%s belongs to two teams", user)
				}
				if other.Name != agent.Name && other.Tags["repo"] != agent.Tags["repo"] && other.Tags["git.branch"] != agent.Tags["git.branch"] {
					switched[user] = true
				}
			} else {
				first[user] = agent
			}
		}
	}
	if len(switched) < 3 {
		t.Fatalf("only %d developers using multiple clients on different repositories", len(switched))
	}
}
