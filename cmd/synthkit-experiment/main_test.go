// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rknightion/synthkit/internal/demosetup"
)

func TestRejectUnsafeInvocation(t *testing.T) {
	// Loading settings would fail with a different exit code, before any network request.
	const marker = "must-stay-private"
	t.Setenv("DRY_RUN", marker)
	for name, args := range map[string][]string{
		"schedule no confirmation": {"-schedule", "-judge-model", "test-model"},
		"schedule no model":        {"-schedule", "-confirm"},
		"schedule declined":        {"-schedule", "-confirm=false", "-judge-model", "test-model"},
		"no confirmation":          {"-judge-model", "test-model"},
		"declined":                 {"-confirm=false", "-judge-model", "test-model"},
		"missing model":            {"-confirm"},
		"blank model":              {"-confirm", "-judge-model", "  "},
		"positional":               {"-confirm", "-judge-model", "test-model", marker},
		"bad flag":                 {"-confirm=" + marker, "-judge-model", "test-model"},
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

func TestScheduleIsExplicit(t *testing.T) {
	t.Setenv("DRY_RUN", "invalid")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-schedule", "-confirm", "-judge-model", "test-model"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "Cannot load") {
		t.Fatalf("expected a confirmed schedule to validate settings, got code %d", code)
	}
	if code := run([]string{"-help"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "-schedule") || !strings.Contains(stdout.String(), "UTC") {
		t.Error("usage must explain the optional UTC schedule")
	}
}

func TestScheduledComparisons(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Start mid-day. The next window starts at midnight, not 24 hours later.
		<-time.After(5 * time.Hour)
		now := time.Now().UTC()
		next := now.Truncate(24 * time.Hour).Add(24 * time.Hour)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var stdout, stderr bytes.Buffer
		var starts []time.Time
		code := runComparisons(ctx, true, &stdout, &stderr, func(attempt context.Context) (demosetup.CardResult, error) {
			starts = append(starts, time.Now().UTC())
			if deadline, ok := attempt.Deadline(); !ok || time.Until(deadline) != 2*time.Minute {
				t.Fatal("missing per-attempt deadline")
			}
			if len(starts) == 1 {
				return demosetup.CardResult{RunID: "previous", AlreadyClaimed: true}, nil
			}
			cancel()
			return demosetup.CardResult{RunID: "next", Passed: 1, Total: 2}, nil
		})
		if code != 0 || stderr.Len() != 0 || len(starts) != 2 || !starts[0].Equal(now) || !starts[1].Equal(next) {
			t.Fatalf("unexpected schedule %v, code %d", starts, code)
		}
		if !strings.Contains(stdout.String(), "previous already exists") || !strings.Contains(stdout.String(), "No trials or judge requests") ||
			!strings.Contains(stdout.String(), "next completed. 1 of 2") || strings.Contains(stdout.String(), "previous completed") {
			t.Fatalf("unexpected comparison results: %s", stdout.String())
		}
	})
}

func TestLateScheduleWaitsAndStopsOnUncertainty(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		next := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
		<-time.After(time.Until(next) - time.Minute)
		var stderr bytes.Buffer
		starts := 0
		code := runComparisons(t.Context(), true, io.Discard, &stderr, func(context.Context) (demosetup.CardResult, error) {
			starts++
			if starts > 1 || !time.Now().Equal(next) {
				t.Fatal("unexpected or repeated attempt")
			}
			return demosetup.CardResult{RunID: "pending"}, errors.New("unconfirmed response")
		})
		if code != 1 || starts != 1 || !strings.Contains(stderr.String(), "pending may be incomplete") {
			t.Fatalf("expected an explicit stop after uncertainty, got %d: %s", code, stderr.String())
		}
	})
}

func TestCanceledScheduleAndManualComparison(t *testing.T) {
	for _, scheduled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		count := 0
		code := runComparisons(ctx, scheduled, io.Discard, io.Discard, func(context.Context) (demosetup.CardResult, error) {
			count++
			if scheduled {
				cancel()
			}
			return demosetup.CardResult{RunID: "done", Total: 2}, nil
		})
		cancel()
		if count != 1 || code != 0 {
			t.Fatalf("schedule=%v got count=%d code=%d", scheduled, count, code)
		}
	}
}
