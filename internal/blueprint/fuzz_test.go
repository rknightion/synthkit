// SPDX-License-Identifier: AGPL-3.0-only

package blueprint

import (
	"testing"
)

// FuzzBlueprintLoad verifies that strict YAML blueprint parsing, validation, and resolution
// never panic on arbitrary input bytes and uphold runtime limit validation whenever Load
// succeeds.
func FuzzBlueprintLoad(f *testing.F) {
	seeds := [][]byte{
		[]byte(""),
		[]byte("name: minimal\nenvironments:\n  - name: prod\n"),
		[]byte("name: bad\nunknown_field: true\n"),
		[]byte("name: high-dpm\nhigh_dpm:\n  metric_interval: 10s\nenvironments:\n  - name: prod\n"),
		[]byte("name: too-fast\nhigh_dpm:\n  metric_interval: 1s\nenvironments:\n  - name: prod\n"),
		[]byte("name: agent\nenvironments: [{name: test}]\nagent_observability: {closures: []}\n"),
		[]byte("name: incidents\nincidents:\n  - latency_spike@2026-06-22T14:00:00Z/20m#0.8@prod\nenvironments:\n  - name: prod\n"),
		[]byte(":::\n\t\x00\xffinvalid yaml"),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64*1024 {
			return
		}
		reg := testRegistry(t)
		res, err := Load(data, reg)
		if err != nil {
			return
		}
		if res == nil {
			t.Fatal("Load returned nil Resolved with nil error")
		}
		if res.Name == "" {
			t.Fatal("Load succeeded with empty blueprint name")
		}
		if err := ValidateRuntime(res, RuntimeLimits{}); err != nil {
			t.Fatalf("Load succeeded but ValidateRuntime failed: %v", err)
		}
	})
}
