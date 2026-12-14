// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestRejectUnsafeInvocation(t *testing.T) {
	// Loading settings would fail with a different exit code, before any network request.
	const marker = "must-stay-private"
	t.Setenv("DRY_RUN", marker)
	for name, args := range map[string][]string{
		"no confirmation": {"-judge-model", "test-model"},
		"declined":        {"-confirm=false", "-judge-model", "test-model"},
		"missing model":   {"-confirm"},
		"blank model":     {"-confirm", "-judge-model", "  "},
		"positional":      {"-confirm", "-judge-model", "test-model", marker},
		"bad flag":        {"-confirm=" + marker, "-judge-model", "test-model"},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := run(args, &stdout, &stderr); code != 2 || stdout.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), marker) {
				t.Errorf("expected private usage error, got code %d", code)
			}
		})
	}
}

func TestInvalidSettingsStayPrivate(t *testing.T) {
	const marker = "must-stay-private"
	t.Setenv("DRY_RUN", marker)
	var stdout, stderr bytes.Buffer
	args := []string{"-confirm", "-judge-model", "test-model"}
	if code := run(args, &stdout, &stderr); code != 1 || stdout.Len() != 0 || stderr.Len() == 0 || strings.Contains(stderr.String(), marker) {
		t.Errorf("expected private configuration error, got code %d", code)
	}
}

func TestUnreadableHelpOutput(t *testing.T) {
	r, w := io.Pipe()
	_ = r.Close()
	defer w.Close()
	if code := run([]string{"-help"}, w, io.Discard); code != 1 {
		t.Errorf("broken output returned %d", code)
	}
}
