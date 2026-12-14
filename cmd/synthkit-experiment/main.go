// SPDX-License-Identifier: AGPL-3.0-only

// Command synthkit-experiment runs explicit Grot reader card comparisons.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/rknightion/synthkit/internal/config"
	"github.com/rknightion/synthkit/internal/demosetup"
)

const usage = `Usage: synthkit-experiment -confirm -judge-model <Bedrock catalogue ID> [-env /dev/stdin] [-schedule]
Creates missing evaluators and a persistent Cloud experiment for two fictional reader cards.
Each card runs three deterministic checks and one real LLM judge. Inference can incur charges.
By default, run once. With -schedule, stay in the foreground and try once now and at
each UTC midnight. Skip days already claimed on this destination. Keep the daily
experiment in Cloud to preserve the limit across restarts and concurrent processes.
Process settings take precedence over settings supplied with -env.`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("synthkit-experiment", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Flag errors can include raw argument values.
	confirm := flags.Bool("confirm", false, "approve Cloud writes and inference")
	model := flags.String("judge-model", "", "Bedrock catalogue ID")
	schedule := flags.Bool("schedule", false, "run at most one scheduled pair per UTC day")
	env := flags.String("env", "", "optional file with demo settings")
	err := flags.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		if _, err := fmt.Fprintln(stdout, usage); err != nil {
			return 1
		}
		return 0
	}
	if err != nil || flags.NArg() != 0 || !*confirm || strings.TrimSpace(*model) == "" {
		_, _ = fmt.Fprintln(stderr, usage)
		return 2
	}

	// Load permits missing files. A mistyped path must not silently select
	// a stack inherited from the process environment.
	if *env != "" {
		if _, err := os.Stat(*env); err != nil {
			_, _ = fmt.Fprintln(stderr, "Cannot open the requested settings file.")
			return 1
		}
	}
	cfg, err := config.Load(*env)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "Cannot load the demo settings.")
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	compare := demosetup.RunCardExperiment
	if *schedule {
		compare = demosetup.RunDailyCardExperiment
	}
	return runComparisons(ctx, *schedule, stdout, stderr, func(attempt context.Context) (demosetup.CardResult, error) {
		return compare(attempt, cfg, *model)
	})
}

func runComparisons(ctx context.Context, schedule bool, stdout, stderr io.Writer, compare func(context.Context) (demosetup.CardResult, error)) int {
	const budget = 2 * time.Minute
	for ctx.Err() == nil {
		now := time.Now().UTC()
		next := now.Truncate(24 * time.Hour).Add(24 * time.Hour)
		// Leave the whole attempt budget before midnight. A late start waits
		// for the new day instead of claiming a slot it may not finish.
		if !schedule || now.Add(budget).Before(next) {
			attempt, cancel := context.WithDeadline(ctx, now.Add(budget))
			result, err := compare(attempt)
			cancel()
			if err != nil {
				if result.RunID != "" {
					_, _ = fmt.Fprintf(stderr, "Run %s may be incomplete. Check Cloud before starting another run.\n", result.RunID)
				}
				_, _ = fmt.Fprintln(stderr, err)
				return 1
			}
			if result.AlreadyClaimed {
				_, err = fmt.Fprintf(stdout, "Run %s already exists. No trials or judge requests submitted.\n", result.RunID)
			} else {
				_, err = fmt.Fprintf(stdout, "Run %s completed. %d of %d cases passed.\n", result.RunID, result.Passed, result.Total)
			}
			if err != nil {
				_, _ = fmt.Fprintf(stderr, "Cannot print the result for %s. Check Cloud before starting another run.\n", result.RunID)
				return 1
			}
		}
		if !schedule {
			return 0
		}
		if _, err := fmt.Fprintf(stdout, "Next scheduled comparison at %s.\n", next.Format(time.RFC3339)); err != nil {
			return 1
		}
		select {
		case <-ctx.Done():
			return 0
		case <-time.After(time.Until(next)):
		}
	}
	return 0
}
