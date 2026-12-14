// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"testing"

	"github.com/rknightion/synthkit/internal/config"
)

func TestConfiguredDemoSetupRequiresAuthenticatedLiveSingleStack(t *testing.T) {
	cfg := config.Config{
		HAMode: "off", ControlToken: "control-key",
		OTLPEndpoint: "https://otlp.example/otlp", OTLPUser: "123", Token: "ingest-key",
		SigilEndpoint: "https://sigil.example", SigilTenantID: "123", SigilToken: "sigil-key",
	}
	if configuredDemoSetup(&cfg) != nil {
		t.Fatal("enabled without explicit demo setup configuration")
	}
	cfg.DemoGrafanaURL = "https://demo.example"
	cfg.DemoGrafanaToken = "admin-key"
	if configuredDemoSetup(&cfg) == nil {
		t.Fatal("valid demo setup was disabled")
	}
	for name, change := range map[string]func(*config.Config){
		"no admin key":     func(c *config.Config) { c.DemoGrafanaToken = "" },
		"no admin URL":     func(c *config.Config) { c.DemoGrafanaURL = "" },
		"no control key":   func(c *config.Config) { c.ControlToken = "" },
		"dry run":          func(c *config.Config) { c.DryRun = true },
		"lease":            func(c *config.Config) { c.HAMode = "lease" },
		"cross-stack":      func(c *config.Config) { c.OTLPUser = "456" },
		"missing delivery": func(c *config.Config) { c.SigilToken = "" },
	} {
		c := cfg
		change(&c)
		if configuredDemoSetup(&c) != nil {
			t.Errorf("%s enabled demo setup", name)
		}
	}
}
