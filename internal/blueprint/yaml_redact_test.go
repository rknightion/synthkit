// SPDX-License-Identifier: AGPL-3.0-only

package blueprint

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
)

type testVoiceIntegrationConfig struct {
	Voice *voicefacts.Declaration `yaml:"voice,omitempty"`
}

func voiceTestRegistry(t *testing.T) *core.Registry {
	t.Helper()
	reg := testRegistry(t)
	reg.RegisterConstruct(core.ConstructReg{
		Kind:      "graph2otel",
		Doc:       "test voice integration",
		Scope:     core.ScopeSubstrate,
		Group:     core.GroupIntegration,
		NewConfig: func() any { return &testVoiceIntegrationConfig{} },
		Build:     func(any, *fixture.Set) (core.Construct, error) { return nil, nil },
	})
	return reg
}

func TestLoadRedactsRejectedYAMLDecodeValues(t *testing.T) {
	const (
		nullMarker      = "fictional-null-marker"
		shortTypeMarker = "zorbfox"
		topNullMarker   = "fictional-top-null-marker"
		unusedMarker    = "fictional-unused-merge-marker"
		activeMarker    = "fictional-active-merge-marker"
	)
	const header = "name: voice-redaction\nenvironments: [{name: office}]\nintegrations:\n  graph2otel:\n"

	reg := voiceTestRegistry(t)

	t.Run("malformed explicit null tag redacts value", func(t *testing.T) {
		doc := header + "    voice:\n      numbers:\n        - {site: North, slot: 2, route: calling_plan, subscriber: !!null " + nullMarker + "}\n"
		_, err := Load([]byte(doc), reg)
		if err == nil {
			t.Fatal("malformed explicit null-tagged voice input unexpectedly loaded")
		}
		if strings.Contains(err.Error(), nullMarker) {
			t.Fatal("blueprint Load echoed rejected YAML value")
		}
		if !strings.Contains(err.Error(), `integration "graph2otel" config`) || !strings.Contains(err.Error(), "cannot construct") || !strings.Contains(err.Error(), "!!null") {
			t.Fatal("blueprint Load error lost source location or decode reason")
		}
	})

	t.Run("scalar type mismatch redacts value and keeps line", func(t *testing.T) {
		doc := header + "    voice:\n      queues:\n        - key: q\n          name: Queue\n          site: North\n          agents: [{site: North, user: 1, opted_in: " + shortTypeMarker + "}]\n"
		_, err := Load([]byte(doc), reg)
		if err == nil {
			t.Fatal("invalid boolean voice input unexpectedly loaded")
		}
		if strings.Contains(err.Error(), shortTypeMarker) {
			t.Fatal("blueprint Load echoed rejected YAML value")
		}
		if !strings.Contains(err.Error(), "line ") || !strings.Contains(err.Error(), "cannot construct") {
			t.Fatal("blueprint Load error lost line location or unmarshal reason")
		}
	})

	t.Run("top-level Load and LoadNamespaced redact malformed null", func(t *testing.T) {
		doc := "name: !!null " + topNullMarker + "\nenvironments: [{name: office}]\n"
		for _, loadFn := range []func([]byte) (*Resolved, error){
			func(b []byte) (*Resolved, error) { return Load(b, reg) },
			func(b []byte) (*Resolved, error) { return LoadNamespaced(b, "ns", reg) },
		} {
			_, err := loadFn([]byte(doc))
			if err == nil {
				t.Fatal("malformed top-level explicit null unexpectedly loaded")
			}
			if strings.Contains(err.Error(), topNullMarker) {
				t.Fatal("blueprint Load echoed rejected YAML value")
			}
			if !strings.Contains(err.Error(), "blueprint:") || !strings.Contains(err.Error(), "cannot construct") {
				t.Fatal("blueprint Load error lost source prefix or decode reason")
			}
		}
	})

	t.Run("valid optional nulls explicit values and unused merge override load", func(t *testing.T) {
		doc := header + `    voice:
      numbers:
        - {site: North, slot: 1, route: calling_plan, subscriber: !!null ~, app: null}
        - <<:
            subscriber: !!null ` + unusedMarker + `
          site: North
          slot: 2
          route: calling_plan
          subscriber: 1
`
		resolved, err := Load([]byte(doc), reg)
		if err != nil {
			if strings.Contains(err.Error(), unusedMarker) {
				t.Fatal("blueprint Load echoed unused merge marker")
			}
			t.Fatal("valid optional nulls and overridden merge default failed to load")
		}
		if len(resolved.Constructs) != 1 {
			t.Fatalf("construct count = %d, want 1", len(resolved.Constructs))
		}
		cfg, ok := resolved.Constructs[0].Config.(*testVoiceIntegrationConfig)
		if !ok || cfg.Voice == nil || len(cfg.Voice.Numbers) != 2 {
			t.Fatal("decoded voice declaration missing expected numbers")
		}
		if cfg.Voice.Numbers[0].Subscriber != nil || cfg.Voice.Numbers[0].App != nil {
			t.Fatal("optional null fields did not decode as nil")
		}
		if cfg.Voice.Numbers[1].Subscriber == nil || *cfg.Voice.Numbers[1].Subscriber != 1 {
			t.Fatal("explicit override of merge default did not decode as 1")
		}
	})

	t.Run("active malformed merge default fails without echoing value", func(t *testing.T) {
		doc := header + `    voice:
      numbers:
        - <<:
            subscriber: !!null ` + activeMarker + `
          site: North
          slot: 2
          route: calling_plan
`
		_, err := Load([]byte(doc), reg)
		if err == nil {
			t.Fatal("active malformed merge default unexpectedly loaded")
		}
		if strings.Contains(err.Error(), activeMarker) {
			t.Fatal("blueprint Load echoed rejected YAML value")
		}
		if !strings.Contains(err.Error(), "cannot construct") || !strings.Contains(err.Error(), "!!null") {
			t.Fatal("blueprint Load error lost decode reason")
		}
	})

	t.Run("values containing message delimiters and map keys are redacted", func(t *testing.T) {
		for _, doc := range []string{
			"name: !!null \"one` into two " + topNullMarker + "\"\nenvironments: [{name: office}]\n",
			header + "    voice:\n      queues: \"" + topNullMarker + "\"\n",
			"? [" + topNullMarker + "]\n: 1\n",
		} {
			_, err := Load([]byte(doc), reg)
			if err == nil {
				t.Fatal("invalid document unexpectedly loaded")
			}
			if strings.Contains(err.Error(), topNullMarker[:7]) {
				t.Fatalf("blueprint Load echoed rejected YAML value in case %q", doc[:2])
			}
		}
		var target any
		err := yaml.Unmarshal([]byte("? ["+topNullMarker+"]\n: 1\n"), &target)
		if got := RedactYAMLDecodeError(err); err == nil || strings.Contains(got.Error(), topNullMarker) || !strings.Contains(got.Error(), "invalid map key") {
			t.Fatal("unhashable map key was not redacted")
		}
	})

	t.Run("every value in a flattened multi-error message is redacted", func(t *testing.T) {
		// WorkloadDecl wraps the decode error, so both entries reach the redactor as one message.
		// The first mismatch carries no value.
		_, err := Load([]byte("name: n\nenvironments: [{name: office}]\nworkloads:\n  - calls: [{db: [a]}, s3cr3t]\n"), reg)
		if err == nil {
			t.Fatal("invalid document unexpectedly loaded")
		}
		if strings.Contains(err.Error(), "s3cr3t") || !strings.Contains(err.Error(), "cannot construct") {
			t.Fatal("blueprint Load did not redact every rejected YAML value")
		}
	})

	t.Run("map keys imitating a construction message are redacted", func(t *testing.T) {
		var target any
		err := yaml.Unmarshal([]byte("? [\"s3cr3t cannot construct !!str `a` into \"]\n: 1\n"), &target)
		if got := RedactYAMLDecodeError(err); err == nil || strings.Contains(got.Error(), "s3cr3t") || !strings.Contains(got.Error(), "invalid map key") {
			t.Fatal("crafted unhashable map key was not redacted")
		}
	})

	t.Run("required values invalid shape and strict unknown fields still fail", func(t *testing.T) {
		if _, err := Load([]byte("name: !!null ~\nenvironments: [{name: office}]\n"), reg); err == nil || !strings.Contains(err.Error(), "`name` is required") {
			t.Fatal("null required name did not fail validation")
		}
		if _, err := Load([]byte(header+"    voice: []\n"), reg); err == nil || !strings.Contains(err.Error(), "cannot construct") {
			t.Fatal("invalid voice shape did not fail with a construction error")
		}
		if _, err := Load([]byte(header+"    voice: {unknown_voice_field: []}\n"), reg); err == nil || !strings.Contains(err.Error(), "unknown_voice_field") {
			t.Fatal("strict KnownFields check did not reject unknown voice field")
		}
	})
}
