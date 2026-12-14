// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sigil"
	"github.com/rknightion/synthkit/internal/workload/aiagent"
)

// Drive one conversation per declared pilot so low activity and time of day
// cannot hide a missing dimension. Keep the shipped capture settings intact.
func TestGrotCodingDimensions(t *testing.T) {
	raw, err := os.ReadFile("../../blueprints/grot-coding.yaml")
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := blueprint.Load(raw, runner.Catalog())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 17, 11, 0, 0, 0, time.UTC)
	native, traces, metrics := &proofSink{}, &coretest.TraceCapture{}, &proofMetrics{}
	world := &core.World{Shape: shape.New("", nil), Sigil: native, Traces: traces, OTLPMetrics: metrics}
	pilots := map[string]aiagent.AgentDecl{}
	for _, fleet := range resolved.Workloads {
		cfg := fleet.Config.(*aiagent.Config)
		w, err := aiagent.Registration().Build(cfg, core.Binding{Name: fleet.Name, Env: fleet.Env, Cluster: fleet.Cluster})
		if err != nil {
			t.Fatal(err)
		}
		var requests []*ledger.Request
		for _, a := range cfg.Agents {
			pilots[a.Name] = a
			r := &ledger.Request{Workload: fleet.Name, Route: a.Name, Provider: a.Provider, Model: a.Models[0], Start: now, Duration: time.Minute}
			r.SessionID = "pilot-" + a.Name
			if a.Name == "claude-code" {
				// Pin a session with a non-final Agent tool request.
				r.AgentShapeSeed = "session-3"
			}
			requests = append(requests, r)
		}
		if err := w.ProjectBatch(t.Context(), now, world, requests); err != nil {
			t.Fatal(err)
		}
		if err := w.Tick(t.Context(), now.Add(time.Minute), world); err != nil {
			t.Fatal(err)
		}
	}
	grok, found := pilots["grok-build"]
	if !found || grok.Archetype != "coding_cursor" || grok.SDK != "sdk-go" || grok.CaptureMode != "metadata_only" {
		t.Fatal("Grok Build must use the Cursor hook with metadata-only capture")
	}
	dashboard, err := os.ReadFile("../../dashboards/showcase/coding/grot-coding.json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(dashboard), `agy|grok-build|cursor|`) {
		t.Error("the spend dashboard must select Grok Build and retain Cursor")
	}
	if pilots["opencode"].Archetype != "coding_opencode" {
		t.Error("the pilot must use the base OpenCode agent name")
	}

	const explorer = "claude-code/explore"
	pilotTags := func(name string) map[string]string {
		if name == explorer {
			return pilots["claude-code"].Tags
		}
		return pilots[name].Tags
	}
	generations, roots, durations, tokens := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, e := range native.exports {
		for _, g := range e.Generations {
			if g.AgentName == "grok-build" {
				if g.Tags["entrypoint"] != "grok-build" || g.Metadata["agento11y.sdk.content_capture_mode"] != "metadata_only" || g.SystemPrompt != "" {
					t.Fatal("Grok Build generation is not metadata only")
				}
				for _, messages := range [][]sigil.Message{g.Input, g.Output} {
					for _, m := range messages {
						for _, p := range m.Parts {
							if p.Text != "" || p.Thinking != "" || (p.ToolCall != nil && len(p.ToolCall.InputJSON) != 0) || (p.ToolResult != nil && (p.ToolResult.Content != "" || len(p.ToolResult.ContentJSON) != 0)) {
								t.Fatal("Grok Build generation exposed captured content")
							}
						}
					}
				}
			}
			tags := pilotTags(g.AgentName)
			if g.AgentName == explorer {
				if g.Tags["subagent"] != "true" || len(g.ParentGenerationIDs) != 1 || g.Metadata["agento11y.sdk.content_capture_mode"] != "metadata_only" {
					t.Fatal("expected a metadata-only Claude Code child with one parent")
				}
				for key, value := range tags {
					if g.Tags[key] != value {
						t.Fatalf("child lost pilot tag %s", key)
					}
				}
			}
			if g.Metadata["agento11y.user.id"] != tags["user"] || g.Tags["git.branch"] == "" || g.Tags["branch"] != "" {
				t.Errorf("%s lacks the canonical generation user or branch", g.AgentName)
				break
			}
			generations[g.AgentName] = true
		}
	}
	// OTLP attributes are dotted on the wire. The metrics backend projects
	// agento11y.tag.git.branch to agento11y_tag_git_branch.
	checkTags := func(attrs map[string]any) string {
		t.Helper()
		name, _ := attrs["gen_ai.agent.name"].(string)
		for _, key := range []string{"user", "repo", "git.branch", "team"} {
			want := pilotTags(name)[key]
			if want == "" || attrs["agento11y.tag."+key] != want {
				t.Fatalf("%s missing or incorrect OTLP tag %s", name, key)
			}
		}
		if _, present := attrs["agento11y.tag.branch"]; present {
			t.Fatalf("%s still carries a second branch tag", name)
		}
		return name
	}
	for _, r := range traces.Resources {
		for _, span := range r.Spans {
			name := checkTags(span.Attrs)
			if name == "grok-build" {
				if r.Scope.Name != "agento11y.cursor" {
					t.Fatalf("Grok Build span scope = %q", r.Scope.Name)
				}
				if span.Attrs["gen_ai.tool.call.arguments"] != nil || span.Attrs["gen_ai.tool.call.result"] != nil {
					t.Fatal("Grok Build span exposed tool content")
				}
			}
			if span.Attrs["gen_ai.operation.name"] == "generateText" {
				if span.Attrs["user.id"] != pilotTags(name)["user"] {
					t.Fatalf("%s session has the wrong span user", name)
				}
				roots[name] = true
			}
		}
	}
	for _, r := range metrics.r {
		for _, metric := range r.Metrics {
			for _, point := range metric.Histograms {
				switch metric.Name {
				case "gen_ai.client.operation.duration":
					durations[checkTags(point.Attrs)] = true
				case "gen_ai.client.token.usage":
					tokens[checkTags(point.Attrs)] = true
				}
			}
		}
	}
	if !generations[explorer] || !roots[explorer] || !durations[explorer] || tokens[explorer] {
		t.Fatal("expected an attributed Claude Code summary with duration and no token usage")
	}
	for name, pilot := range pilots {
		if !generations[name] || !roots[name] || !durations[name] || (!tokens[name] && pilot.Archetype != "coding_kiro_cli") {
			t.Errorf("missing pilot output for %s", name)
		}
	}
}
