// SPDX-License-Identifier: AGPL-3.0-only

// Command synthkit-experiment runs one explicit Grot reader card comparison.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/config"
	"github.com/rknightion/synthkit/internal/demosetup"
)

const usage = `Usage: synthkit-experiment -confirm -judge-model <Bedrock catalogue ID> [-env /dev/stdin]
Creates missing evaluators and a persistent Cloud experiment for two fictional reader cards.
Each card runs three deterministic checks and one real LLM judge. Inference can incur charges.
Process settings take precedence over settings supplied with -env.`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("synthkit-experiment", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Flag errors can include raw argument values.
	confirm := flags.Bool("confirm", false, "approve Cloud writes and inference")
	model := flags.String("judge-model", "", "Bedrock catalogue ID")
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

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	result, err := demosetup.RunCardExperiment(ctx, cfg, *model)
	if err != nil {
		if result.RunID != "" {
			_, _ = fmt.Fprintf(stderr, "Run %s may be incomplete. Check Cloud before starting another run.\n", result.RunID)
		}
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	if _, err := fmt.Fprintf(stdout, "Run %s completed. %d of %d cases passed.\n", result.RunID, result.Passed, result.Total); err != nil {
		_, _ = fmt.Fprintf(stderr, "Run %s completed. Check the report in Cloud before starting another run.\n", result.RunID)
		return 1
	}
	return 0
}
