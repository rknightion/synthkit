set shell := ["bash", "-euo", "pipefail", "-c"]

# Tooling pins. Overridable from the environment and Renovate-managed from this file.
# renovate: datasource=github-releases depName=google/go-licenses
go_licenses_version := env('GO_LICENSES_VERSION', 'v2.0.1')
# renovate: datasource=github-releases depName=anchore/syft
syft_version := env('SYFT_VERSION', 'v1.58.0')
# renovate: datasource=github-releases depName=betterleaks/betterleaks
betterleaks_version := env('BETTERLEAKS_VERSION', 'v2.0.3')
# renovate: datasource=github-releases depName=golangci/golangci-lint
golangci_lint_version := env('GOLANGCI_LINT_VERSION', 'v2.16.0')
tools_dir := justfile_directory() / ".tools"
gcx_context := env('GCX_CONTEXT', 'default')
# SKT-0043: keep the agent-observability blueprint out of unattended fidelity
# runs until its rejected-payload defect is fixed. An intentional agent audit can
# still opt in by setting SIGNAL_FIDELITY_BLUEPRINTS explicitly.
safe_signal_fidelity_blueprints := 'acme-ai-eval,acme-ai-platform,acme-ai-platform-eval,aws-cloud-services,aws-cloudwatch-infra,aws-otlp-native,csp-azure,datadog-receiver-host,datadog-receiver-kubernetes,dbo11y-mysql,fleet-management,high-dpm-churn,hostfleet,hosts-bare,hosts-linux-docker,hosts-macos,hosts-windows,k8s-control-plane,k8s-cost-power,k8s-full-stack,k8s-logs-events,k8s-minimal,k8s-otel-native,k8s-windows-mixed,netobs-enterprise,netobs-global,netobs-spoke,otlp-native,profiling-demo,synthetic-checks'
signal_fidelity_blueprints := env('SIGNAL_FIDELITY_BLUEPRINTS', safe_signal_fidelity_blueprints)
dump_blueprints := env('DUMP_BLUEPRINTS', '*')

# show the task surface
default:
    @just --list

# install Go modules, control-UI dependencies, pinned Go lint tooling and Python contributor tools
setup: _ui-install
    just -f {{ quote(justfile()) }} _tool-golangci-lint >/dev/null
    go mod download
    uv sync --locked

[private]
[working-directory('internal/control/ui')]
_ui-install:
    npm ci

[private]
[working-directory('internal/control/ui')]
_ui-test:
    npm test

[private]
[working-directory('internal/control/ui')]
_ui-build:
    npm run build

[private]
_ui-embed: _ui-install _ui-build

[private]
[working-directory('dashboards/internal')]
_selfobs-build:
    uv run --locked python build_selfobs_dashboard.py

[private]
_tool-golangci-lint:
    #!/usr/bin/env bash
    set -euo pipefail
    version={{ quote(golangci_lint_version) }}
    module="github.com/golangci/golangci-lint/v2"
    package="$module/cmd/golangci-lint"
    [[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || {
      printf 'Invalid golangci-lint release pin: %s\n' "$version" >&2
      exit 1
    }
    go_version="$(go env GOVERSION)"
    matches_pin() {
      local bin="$1"
      [[ -x "$bin" ]] || return 1
      go version -m "$bin" 2>/dev/null | awk -v package="$package" -v module="$module" -v version="$version" -v go_version="$go_version" '
        NR == 1 { header = $0; sub(/^.*: /, "", header); split(header, built, " "); g = (built[1] == go_version) }
        $1 == "path" && $2 == package { p = 1 }
        $1 == "mod" && $2 == module && $3 == version { m = 1 }
        END { exit !(g && p && m) }
      '
    }
    if path_bin="$(command -v golangci-lint 2>/dev/null)" && matches_pin "$path_bin"; then
      printf '%s\n' "$path_bin"
      exit 0
    fi
    dir={{ quote(tools_dir) }}
    if matches_pin "$dir/golangci-lint"; then
      printf '%s\n' "$dir/golangci-lint"
      exit 0
    fi
    mkdir -p "$dir"
    rm -f "$dir/golangci-lint"
    GOBIN="$dir" GOTOOLCHAIN="$go_version" go install "$package@$version" >&2
    matches_pin "$dir/golangci-lint" || {
      printf 'Installed golangci-lint does not match %s@%s (%s)\n' "$module" "$version" "$go_version" >&2
      exit 1
    }
    printf '%s\n' "$dir/golangci-lint"

# format Go and Python sources and this justfile in place
[group('check')]
fmt:
    # gitignored scratch (codex/) is not ours to format; list only tracked and
    # untracked-but-not-ignored Go files so a campaign's scratch never enters the gate
    git ls-files --cached --others --exclude-standard -z -- '*.go' | xargs -0 gofmt -s -w
    just --fmt
    uv run --locked ruff format

# verify Go, Python and justfile formatting without rewriting files
[group('check')]
[no-exit-message]
fmt-check:
    @out=$(git ls-files --cached --others --exclude-standard -z -- '*.go' | xargs -0 gofmt -l -s); if [ -n "$out" ]; then echo "gofmt -s would rewrite:"; echo "$out"; exit 1; fi
    just --fmt --check
    uv run --locked ruff format --check

# static analysis (golangci-lint PR ratchet, Go vet, and Ruff, without fixes)
[group('check')]
[no-exit-message]
lint:
    #!/usr/bin/env bash
    set -euo pipefail
    lint_bin="$(just -f {{ quote(justfile()) }} _tool-golangci-lint)"
    "$lint_bin" --version
    rev_flag=""
    if [ -n "${GOLANGCI_LINT_NEW_FROM_REV:-}" ]; then
      if ! git rev-parse --verify "${GOLANGCI_LINT_NEW_FROM_REV}^{commit}" >/dev/null 2>&1; then
        echo "lint: GOLANGCI_LINT_NEW_FROM_REV=${GOLANGCI_LINT_NEW_FROM_REV} is not a valid commit; ensure full git history is fetched" >&2
        exit 1
      fi
      rev_flag="--new-from-rev=${GOLANGCI_LINT_NEW_FROM_REV}"
    elif [ -n "${GITHUB_BASE_REF:-}" ]; then
      base_ref="origin/${GITHUB_BASE_REF}"
      if ! git rev-parse --verify "${base_ref}^{commit}" >/dev/null 2>&1; then
        echo "lint: base ref ${base_ref} not found; ensure full git history is fetched (fetch-depth: 0)" >&2
        exit 1
      fi
      rev_flag="--new-from-merge-base=${base_ref}"
    elif git rev-parse --verify "origin/main^{commit}" >/dev/null 2>&1; then
      head_sha="$(git rev-parse HEAD)"
      base_sha="$(git rev-parse "origin/main^{commit}")"
      if [ "$head_sha" != "$base_sha" ] || [ -n "$(git status --porcelain --untracked-files=all)" ]; then
        rev_flag="--new-from-merge-base=origin/main"
      elif git rev-parse --verify "HEAD^1^{commit}" >/dev/null 2>&1; then
        rev_flag="--new-from-rev=HEAD^1"
      fi
    elif git rev-parse --verify "main^{commit}" >/dev/null 2>&1; then
      head_sha="$(git rev-parse HEAD)"
      base_sha="$(git rev-parse "main^{commit}")"
      if [ "$head_sha" != "$base_sha" ] || [ -n "$(git status --porcelain --untracked-files=all)" ]; then
        rev_flag="--new-from-merge-base=main"
      elif git rev-parse --verify "HEAD^1^{commit}" >/dev/null 2>&1; then
        rev_flag="--new-from-rev=HEAD^1"
      fi
    elif git rev-parse --verify "HEAD^1^{commit}" >/dev/null 2>&1; then
      rev_flag="--new-from-rev=HEAD^1"
    fi
    if [ -z "$rev_flag" ]; then
      echo "lint: no base revision (origin/main, main, or HEAD^1) found for ratchet; fetch full history or set GOLANGCI_LINT_NEW_FROM_REV" >&2
      exit 1
    fi
    "$lint_bin" run --allow-parallel-runners "$rev_flag" ./...
    go vet ./...
    uv run --locked ruff check

# check types in the Python helpers
[group('check')]
[no-exit-message]
typecheck:
    uv run --locked ty check

# full Go test suite plus the shell and Python helper suites
[group('check')]
[no-exit-message]
test filter="": test-helpers test-deploy test-docs test-covermerge test-ci-scope test-skill-metadata
    go test ./... {{ if filter != "" { "-run " + quote(filter) } else { "" } }}

# Go test suite with an atomic coverage profile -> coverage.out (superset of `test`)
[group('check')]
[no-exit-message]
cover: test-helpers test-deploy test-docs test-covermerge test-ci-scope test-skill-metadata
    go test -covermode=atomic -coverprofile=coverage.out ./...

# build selected packages while independent catalog lanes are being edited
[group('build')]
build-packages *packages:
    go build {{ packages }}

# validate selected package tests without running unrelated in-flight lanes
[group('check')]
test-packages *packages:
    go test {{ packages }}

# vet selected packages without reading unrelated in-flight catalog lanes
[group('check')]
vet-packages *packages:
    go vet {{ packages }}

# Tests listed in scripts/race-isolated.txt are skipped by the parallel race sweep and run
# once afterwards, one package per invocation (SKT-0162). internal/integration stays excluded.

# race detector over the module, timing-sensitive tests isolated; internal/integration is excluded (OOMs a 16 GB runner)
[group('check')]
[no-exit-message]
race:
    CGO_ENABLED=1 uv run --locked python scripts/race_split.py run --exclude '/internal/integration$'

# race tier plus a merged atomic coverage profile, one balanced slice of it per call (CI runs the slices on separate runners and merges them with `just cover-merge`); the scripts/race-nocover.txt packages run under -race without coverage, and cover-nonrace covers them
[group('check')]
[no-exit-message]
race-cover shard="1" shards="1":
    CGO_ENABLED=1 uv run --locked python scripts/race_split.py run --exclude '/internal/integration$' --shard {{ shard }} --shards {{ shards }} --coverprofile coverage-race-{{ shard }}.out

# coverage for the one package `race` leaves out (OOMs a 16 GB runner under -race) plus the shell and Python helper suites; paired with `cover-nonrace` and `race-cover`, this is everything `cover` ran
[group('check')]
[no-exit-message]
cover-integration: test-helpers test-deploy test-docs test-covermerge test-ci-scope test-skill-metadata
    go test -covermode=atomic -coverprofile=coverage-integration.out ./internal/integration

# coverage without -race for tests behind //go:build !race (which -race cannot compile) and packages in scripts/race-nocover.txt (which race-cover runs under -race uncovered)
[group('check')]
[no-exit-message]
cover-nonrace:
    uv run --locked python scripts/race_split.py norace --coverprofile coverage-norace.out
    uv run --locked python scripts/race_split.py plaincover --coverprofile coverage-plain.out

# merge the coverage-*.out profiles (integration, norace, plain, one per race shard) into coverage.out
[group('check')]
[no-exit-message]
cover-merge:
    uv run --locked python scripts/covermerge.py -o coverage.out coverage-*.out

# prove the race split runs every test exactly once, and that CI reaches it through `just race`
[group('check')]
[no-exit-message]
race-split-check: test-covermerge
    uv run --locked python scripts/race_split.py check

# coverage-profile merge fixtures
[group('check')]
[no-exit-message]
test-covermerge:
    uv run --locked python -m unittest scripts/test_covermerge.py

# CI path-scope classifier and ci-success gate tests
[group('check')]
[no-exit-message]
test-ci-scope:
    uv run --locked python -m unittest scripts/test_ci_scope.py

# deployment and operational dashboard helper tests
[group('check')]
[no-exit-message]
test-helpers: dashboard-gen-check
    bash plugins/synthkit/skills/initial-setup/scripts/test_helpers.sh all
    uv run --locked python -m unittest discover -s dashboards/internal -p 'test_export_selfobs_dashboard.py'

# Render tracked Python dashboards in scratch; never rewrite the checkout or push.
[group('check')]
[no-exit-message]
dashboard-gen-check:
    #!/usr/bin/env bash
    set -euo pipefail
    scratch=$(mktemp -d "${TMPDIR:-/tmp}/synthkit-dashboards.XXXXXX")
    trap 'rm -rf -- "$scratch"' EXIT
    compare() {
      local generator=$1 output=$2
      cp "$generator" "$scratch/"
      env -u CARD_DEBUG -u DBGJSON uv run --locked python "$scratch/${generator##*/}"
      if ! cmp -s "$output" "$scratch/${output##*/}"; then
        echo "Dashboard output differs: $output. Edit $generator, then regenerate the JSON; do not edit the output by hand." >&2
        return 1
      fi
    }
    compare dashboards/internal/build_selfobs_dashboard.py dashboards/internal/synthkit-selfobs.json
    for generator in dashboards/showcase/netobs/*.gen.py dashboards/showcase/coding/*.gen.py; do
      compare "$generator" "${generator%.gen.py}.json"
    done

# deployment-helper safety and identity tests
[group('check')]
[no-exit-message]
test-deploy:
    uv run --locked python -m unittest scripts/test_synthkit_deploy.py

# docs-validator fixture tests
[group('check')]
[no-exit-message]
test-docs:
    uv run --locked python -m unittest scripts/test_docs_validation.py

# operational-skill routing metadata checks
[group('check')]
[no-exit-message]
test-skill-metadata:
    bash plugins/synthkit/skills/test_metadata.sh

# every tracked .go carries the AGPL-3.0-only SPDX header on line 1 (vendored *.pb.go excluded)
[group('check')]
[no-exit-message]
[script('bash')]
spdx-check:
    set -euo pipefail
    header='SPDX-License-Identifier: AGPL-3.0-only'
    missing=()
    while IFS= read -r f; do
      head -1 "$f" | grep -q "$header" || missing+=("$f")
    done < <(git ls-files '*.go' | grep -v '\.pb\.go$')
    if [ "${#missing[@]}" -gt 0 ]; then
      echo "FAIL: .go files missing '$header' on line 1:"
      printf '  %s\n' "${missing[@]}"
      echo "Add the header on line 1 — see LICENSING.md."
      exit 1
    fi
    echo "spdx-check: all $(git ls-files '*.go' | grep -v '\.pb\.go$' | wc -l | tr -d ' ') .go files carry the AGPL-3.0-only header (vendored *.pb.go excluded)."

# content guard for credential shapes and deployment identifiers
[group('check')]
[no-exit-message]
forbidden-words:
    bash scripts/forbidden-words.sh

# the non-build hygiene legs CI runs as one job
[group('check')]
hygiene: spdx-check forbidden-words

# full-history secret scan via betterleaks (uses local betterleaks if installed, else Docker; needs a full-depth clone)
[group('check')]
[no-exit-message]
[script('bash')]
secret-scan:
    set -euo pipefail
    if [[ -n "${BETTERLEAKS_BIN:-}" ]]; then
      "$BETTERLEAKS_BIN" git . --config .betterleaks.toml --include=merges,commit-messages --redact --no-banner
    elif command -v betterleaks >/dev/null 2>&1; then
      betterleaks git . --config .betterleaks.toml --include=merges,commit-messages --redact --no-banner
    else
      docker run --rm -v "{{ justfile_directory() }}:/repo" -w /repo ghcr.io/betterleaks/betterleaks:{{ betterleaks_version }} git . --config .betterleaks.toml --include=merges,commit-messages --redact --no-banner
    fi

# validates .betterleaks.toml and proves its global filter narrows only exact false positives
# without hiding real credentials or dedicated provider rules
[group('check')]
[no-exit-message]
[script('bash')]
secret-scan-config:
    set -euo pipefail
    if [[ -n "${BETTERLEAKS_BIN:-}" ]]; then
      bash scripts/betterleaks-config-check.sh "$BETTERLEAKS_BIN"
    elif command -v betterleaks >/dev/null 2>&1; then
      bash scripts/betterleaks-config-check.sh "$(command -v betterleaks)"
    else
      bash scripts/betterleaks-config-check.sh ghcr.io/betterleaks/betterleaks:{{ betterleaks_version }}
    fi

# env-surface drift guard: every Go-read var is documented in .env.example and Compose
[group('check')]
[no-exit-message]
env-check:
    go test ./internal/config/ -run TestEnvSurfaceAligned -v

# validate the repository-owned docs.toml contract
[group('check')]
[no-exit-message]
docs-check:
    uv run --locked python scripts/validate-docs.py

# BLUEPRINT-SCHEMA.md and fielddocs.json match the live Go types
[group('check')]
[no-exit-message]
schema-check:
    go test ./internal/blueprintschema/ -run TestSchemaCurrent

# the .claude/skills + .agents/skills symlink farm matches plugins/synthkit/skills/
[group('check')]
[no-exit-message]
skills-check:
    scripts/sync-skills.sh --check

# fail if any committed generated artifact drifts from its source
[group('check')]
gen-check: schema-check skills-check

# control-UI: vitest, TypeScript typecheck, and vite build
[group('check')]
[no-exit-message]
ui-check: _ui-install _ui-test _ui-build

# validate Compose render and exact image selection using .env.example as fake input
[group('check')]
[no-exit-message]
[script('bash')]
compose-check:
    set -euo pipefail
    expected=$(uv run --locked python scripts/synthkit-deploy.py resolve-image \
      --env-file .env.example \
      --default-ref ghcr.io/rknightion/synthkit:1.3.1 |
      uv run --locked python -c 'import json, sys; print(json.load(sys.stdin)["reference"])')
    uv run --locked python scripts/synthkit-deploy.py check-compose \
      --compose-file docker-compose.yml \
      --env-file .env.example \
      --expected-reference "$expected"

# CI-only: requires a Docker daemon to exercise testcontainers against the production image
[group('check')]
[no-exit-message]
[script('bash')]
e2e:
    set -euo pipefail
    DH="${DOCKER_HOST:-$(docker context inspect --format '{{{{.Endpoints.docker.Host}}' "$(docker context show)" 2>/dev/null)}"
    DOCKER_HOST="$DH" go test -tags e2e -v -timeout 15m ./e2e/...

# deploy the Helm chart into disposable k3d and prove receiver schema plus counter reset
[group('check')]
[no-exit-message]
[script('bash')]
chart-e2e:
    set -euo pipefail
    DH="${DOCKER_HOST:-$(docker context inspect --format '{{{{.Endpoints.docker.Host}}' "$(docker context show)" 2>/dev/null)}"
    DOCKER_HOST="$DH" SYNTHKIT_CHART_E2E=true SYNTHKIT_E2E_INCLUDE_AGENT=false go test -tags e2e -run '^TestChartE2E$' -v -timeout 15m ./e2e/

# exercise an exact published digest through committed Compose (release verification)
[group('check')]
[no-exit-message]
[script('bash')]
published-e2e:
    set -euo pipefail
    : "${SYNTHKIT_PUBLISHED_IMAGE_REF:?SYNTHKIT_PUBLISHED_IMAGE_REF is required}"
    : "${SYNTHKIT_EXPECTED_VERSION:?SYNTHKIT_EXPECTED_VERSION is required}"
    : "${SYNTHKIT_EXPECTED_REVISION:?SYNTHKIT_EXPECTED_REVISION is required}"
    DH="${DOCKER_HOST:-$(docker context inspect --format '{{{{.Endpoints.docker.Host}}' "$(docker context show)" 2>/dev/null)}"
    DOCKER_HOST="$DH" go test -tags e2e -run '^TestPublishedCompose$' -v -timeout 15m ./e2e/

# execute the public-clone deployment path in a clean Go 1.27 container (needs Docker)
[group('check')]
[no-exit-message]
[script('bash')]
clean-container:
    set -euo pipefail
    image=synthkit-clean-container:local
    docker build -t "$image" -f e2e/acceptance/clean-container/Dockerfile e2e/acceptance/clean-container
    socket="$(docker context inspect --format '{{{{.Endpoints.docker.Host}}' "$(docker context show)")"
    socket="${socket#unix://}"
    [ -S "$socket" ] || { echo "clean-container: Docker context is not a local Unix socket" >&2; exit 1; }
    shared_tmp="$(mktemp -d)"
    trap 'rm -rf -- "$shared_tmp"' EXIT
    docker run --rm \
      -e TMPDIR="$shared_tmp" \
      -v "$shared_tmp:$shared_tmp" \
      -v "$socket:/var/run/docker.sock" \
      -v "{{ justfile_directory() }}:{{ justfile_directory() }}:ro" \
      "$image" "{{ justfile_directory() }}/e2e/acceptance/clean-container/run.sh"

# prove schema-derived scenario effects from emitted data
[group('check')]
e2e-scenarios control_url="http://127.0.0.1:8088" sibling_env="":
    #!/usr/bin/env bash
    set -euo pipefail
    : "${GC_PROM_RW:?GC_PROM_RW is required}"
    : "${GC_PROM_USER:?GC_PROM_USER is required}"
    : "${GC_LOKI:?GC_LOKI is required}"
    : "${GC_LOKI_USER:?GC_LOKI_USER is required}"
    : "${GC_TOKEN:?GC_TOKEN is required}"
    prom_query="${GC_PROM_RW%/push}"
    loki_query="${GC_LOKI%/api/v1/push}"
    go run ./e2e/acceptance/scenarios -control-url {{ quote(control_url) }} -prom-url "$prom_query" -loki-url "$loki_query" -sibling-env {{ quote(sibling_env) }}

# prove one selected runtime blueprint identity is ready and its inventory is queryable
[group('check')]
e2e-identity runtime_name control_url="http://127.0.0.1:8088" expected_count="1":
    #!/usr/bin/env bash
    set -euo pipefail
    : "${GC_PROM_RW:?GC_PROM_RW is required}"
    : "${GC_PROM_USER:?GC_PROM_USER is required}"
    : "${GC_TOKEN:?GC_TOKEN is required}"
    prom_query="${GC_PROM_RW%/push}"
    go run ./e2e/acceptance/identity -control-url {{ quote(control_url) }} -prom-url "$prom_query" -expected-blueprint {{ quote(runtime_name) }} -expected-count {{ quote(expected_count) }}

# exercise the local troubleshooting symptom matrix; external rows emit explicit dispositions
[group('check')]
troubleshooting-check:
    bash e2e/acceptance/troubleshooting/check.sh

# synth-vs-reality gate: unexempted contradictions fail; gaps and visible exemptions report
[group('check')]
[no-exit-message]
[script('bash')]
signal-fidelity:
    set -euo pipefail
    tmp=$(mktemp)
    trap 'rm -f "$tmp"' EXIT
    SELFOBS_ENABLED=false DRY_RUN=true BLUEPRINT_NAMES={{ quote(signal_fidelity_blueprints) }} go run ./cmd/synthkit -env /dev/null -once -inventory-json >"$tmp"
    go run ./cmd/signal-fidelity -synth "$tmp" -corpus reality-corpus

# lint the chart and assert the credential and exposure render permutations (needs helm)
[group('check')]
[no-exit-message]
helm-test:
    helm lint charts/synthkit
    bash charts/synthkit/tests/render_test.sh

# static-only validation of the k3d capture-lab scaffolding (never touches Docker)
[group('check')]
[no-exit-message]
lab-check:
    bash e2e/lab/validate.sh

# fail if the latest upstream Prometheus release changed the RW2 proto versus the pinned copy
[group('check')]
[no-exit-message]
[script('bash')]
proto-drift-check:
    set -euo pipefail
    pinned=$(grep -m1 'UpstreamOriginalSHA256:' internal/sink/promrw/writev2/PROVENANCE.md | awk '{print $NF}')
    pinned_tag=$(grep -m1 'Tag:' internal/sink/promrw/writev2/PROVENANCE.md | awk '{print $NF}')
    resp=$(curl -fsSL "https://api.github.com/repos/prometheus/prometheus/releases/latest") || { echo "proto-drift-check: NETWORK ERROR reaching GitHub (not a drift failure)"; exit 1; }
    latest=$(printf '%s' "$resp" | sed -E -n 's/.*"tag_name": *"([^"]+)".*/\1/p' | head -n1)
    [ -n "$latest" ] || { echo "proto-drift-check: could not parse latest release tag from GitHub API"; exit 1; }
    tmp=$(mktemp)
    trap 'rm -f "$tmp"' EXIT
    curl -fsSL "https://raw.githubusercontent.com/prometheus/prometheus/$latest/prompb/io/prometheus/write/v2/types.proto" -o "$tmp" || { echo "proto-drift-check: NETWORK ERROR fetching proto at $latest (not a drift failure)"; exit 1; }
    got=$(shasum -a 256 "$tmp" | awk '{print $1}')
    if [ "$got" = "$pinned" ]; then
      echo "proto-drift-check: OK — RW2 proto unchanged from pinned $pinned_tag through latest $latest"
    else
      echo "proto-drift-check: DRIFT — latest release $latest RW2 proto sha $got != pinned $pinned_tag sha $pinned"
      echo "  Review https://github.com/prometheus/prometheus/blob/$latest/prompb/io/prometheus/write/v2/types.proto and re-vendor if the change is relevant."
      exit 1
    fi

# scan 44,000 offline graph2otel identity rows with both privacy guards
[group('check')]
[script('bash')]
graph2otel-identity-privacy-check:
    set +x
    set -euo pipefail
    umask 077
    tmp=$(mktemp -d)
    trap 'rm -rf -- "$tmp"' EXIT
    trap 'exit 1' HUP INT TERM
    sample="$tmp/identities.tsv"
    rows=44000
    go run ./scripts/graph2otel-identity-sample >"$sample"
    if [[ $(wc -l <"$sample") -ne "$rows" ]]; then
        echo 'graph2otel identity privacy: incomplete sample' >&2
        exit 1
    fi
    # The forbidden-words guard skips binary input; never report that as clearance.
    if ! LC_ALL=C tr -d '\000' <"$sample" | cmp -s "$sample" -; then
        echo 'graph2otel identity privacy: sample is not text' >&2
        exit 1
    fi

    # Use a blank-line pattern by default so the guard does not load an ignored local terms file.
    pattern=${FORBIDDEN_WORDS_PATTERN:-^$}
    # The guard treats a grep error like no match. Reject invalid input before calling it.
    status=0
    grep -E -e "$pattern" /dev/null >/dev/null 2>&1 || status=$?
    if [[ "$status" -ne 1 ]]; then
        echo 'graph2otel identity privacy: forbidden-words pattern could not be validated' >&2
        exit 1
    fi
    # Neither guard's output may reach the terminal, even on failure.
    # The sweep counts the empty segment after the final newline as a line.
    failed=0
    if sweep=$(uv run --locked python .github/privacy/sweep --files "$sample" 2>&1) &&
        [[ "$sweep" == "privacy sweep: clean, $((rows + 1)) line(s) from 1 file(s) against "* ]]; then
        echo "privacy sweep cleared $rows identity rows"
    else
        echo 'graph2otel identity privacy: privacy sweep did not clear the sample' >&2
        failed=1
    fi
    if words=$(FORBIDDEN_WORDS_PATTERN="$pattern" bash scripts/forbidden-words.sh "$sample" 2>/dev/null) &&
        [[ "$words" == 'forbidden-words: clean (1 public-surface files scanned)' ]]; then
        echo "forbidden words cleared $rows identity rows"
    else
        echo 'graph2otel identity privacy: forbidden words did not clear the sample' >&2
        failed=1
    fi
    exit "$failed"

# pre-commit gate: every CI validation that runs without a Docker daemon or service container
[group('check')]
check: _ui-embed fmt-check lint typecheck gen-check env-check docs-check test race race-split-check hygiene ui-check compose-check helm-test lab-check signal-fidelity troubleshooting-check

# local Docker validation superset; hosted CI also owns schema validation via shared workflows
[group('check')]
ci: check image e2e secret-scan secret-scan-config clean-container

# compile every package
[group('build')]
build:
    go build ./...

# build the control-UI assets into internal/control/ui/dist
[group('build')]
ui: _ui-install _ui-build

# CI-only: requires a Docker daemon to build the container image from local source
[group('build')]
image tag="synthkit:ci":
    docker build -t {{ tag }} .

# remove build outputs that `just setup` and `just build` reproduce
[group('build')]
clean:
    rm -rf dist internal/control/ui/dist internal/control/ui/node_modules coverage.out coverage-*.out

# run synthkit against the current .env (long-running; ctrl-c to stop)
[group('dev')]
run:
    go run ./cmd/synthkit

# print the full catalog series/label inventory for offline diff against signals/
[group('dev')]
dump:
    SELFOBS_ENABLED=false DRY_RUN=true BLUEPRINT_NAMES={{ quote(dump_blueprints) }} go run ./cmd/synthkit -env /dev/null -once -dump

# start the local Compose stack from the selected published image and wait for readiness
[group('dev')]
up:
    docker compose up -d --wait

# start the local Compose stack, building the image from local source
[group('dev')]
up-build:
    docker compose -f docker-compose.yml -f docker-compose.build.yml up -d --build

# stop and remove the local Compose stack (named volumes are kept)
[group('dev')]
down:
    docker compose down

# capture real k8s-monitoring collector egress in disposable k3d clusters (long-running; needs Docker, k3d, helm, and kubectl)
[group('dev')]
[no-exit-message]
lab *permutations:
    bash e2e/lab/run.sh {{ permutations }}

# build and smoke-test the capture image for one target architecture (needs Docker)
[group('build')]
skcapture-image platform='linux/arm64':
    docker build --platform {{ quote(platform) }} -f Dockerfile.skcapture -t skcapture:dev .
    docker run --rm --platform {{ quote(platform) }} skcapture:dev --version
    docker run --rm --platform {{ quote(platform) }} --entrypoint kubectl skcapture:dev version --client

# run the disposable skcapture Job/RBAC/forge/fidelity proof in k3d (needs Docker, k3d, and kubectl)
[group('dev')]
[no-exit-message]
skcapture-k3d:
    bash e2e/lab/skcapture/run.sh

# regenerate every committed generated artifact; idempotent (running twice yields no diff)
[group('gen')]
gen: blueprint-schema skills-sync

# generate or verify synthkit dashboards
[group('gen')]
dashgen *args:
    go run ./cmd/synthkit-dash {{ args }}

# export deployment-scoped process dashboards offline
[group('gen')]
[positional-arguments]
selfobs-export *args:
    uv run --locked python dashboards/internal/export_selfobs_dashboard.py "$@"

# regenerate BLUEPRINT-SCHEMA.md and internal/blueprintschema/fielddocs.json from the live Go types
[group('gen')]
blueprint-schema:
    go run ./cmd/blueprint-schema

# regenerate the .claude/skills and .agents/skills symlink farm from plugins/synthkit/skills/
[group('gen')]
skills-sync:
    scripts/sync-skills.sh

# regenerate the vendored Prometheus RW2 protobuf Go types (needs protoc + protoc-gen-go)
[group('gen')]
proto:
    protoc --go_out=. --go_opt=module=github.com/rknightion/synthkit --proto_path=internal/sink/promrw/writev2 internal/sink/promrw/writev2/types.proto

# regenerate the vendored Pyroscope pprof and push protobuf Go types (needs protoc + protoc-gen-go)
[group('gen')]
pyroscope-proto:
    protoc --go_out=. --go_opt=module=github.com/rknightion/synthkit --proto_path=internal/pyroscope/pprofpb internal/pyroscope/pprofpb/profile.proto
    protoc --go_out=. --go_opt=module=github.com/rknightion/synthkit --proto_path=internal/sink/pyroscope/pushv1 internal/sink/pyroscope/pushv1/push.proto

# regenerate vendored agento11y.v1 generation and sigil.v1 evaluation messages (no gRPC)
[group('gen')]
sigil-proto:
    protoc --go_out=. --go_opt=module=github.com/rknightion/synthkit --proto_path=internal/sink/sigil/v1 internal/sink/sigil/v1/generation_ingest.proto internal/sink/sigil/v1/evaluation_ingest.proto

# build the self-observability dashboard and push it to the named gcx context
[confirm('push the self-obs dashboard to a live Grafana stack?')]
[group('infra')]
selfobs-dashboard context=gcx_context: _selfobs-build
    gcx --context {{ quote(context) }} resources push -p dashboards/internal/synthkit-selfobs.json
    @echo "deployed: ${GC_SELF_GRAFANA_URL:-<set GC_SELF_GRAFANA_URL>}/d/synthkit-selfobs"

# read EKS and core CloudWatch metric shapes into reality-corpus/ from an explicit gcx context
[confirm('this merges live read-back evidence into the tracked reality-corpus/ — continue?')]
[group('infra')]
[no-exit-message]
corpus-gcx context since="24h":
    go run ./cmd/reality-corpus-gcx -context {{ quote(context) }} -since {{ quote(since) }} -corpus reality-corpus

# provision a destination Grafana stack with the Infinity datasource and customer dashboards
[confirm('this writes a datasource and dashboards into a live Grafana stack — continue?')]
[group('infra')]
provision context base_url:
    provisioning/provision.sh --context {{ quote(context) }} --base-url {{ quote(base_url) }}

# generate THIRD_PARTY_NOTICES.md from dependency licenses (release-time; not gated)
[group('release')]
notices:
    # The module path carries the major version from v2 on; a bare
    # github.com/google/go-licenses@v2.x resolves to "go.mod has post-v2 module
    # path" and fails. A future v3 bump needs this /v2 updated to /v3.
    go run github.com/google/go-licenses/v2@{{ go_licenses_version }} csv ./... > THIRD_PARTY_NOTICES.md

# generate SPDX and CycloneDX SBOMs into dist/sbom/ (release-time; not gated)
[group('release')]
sbom:
    mkdir -p dist/sbom
    go run github.com/anchore/syft/cmd/syft@{{ syft_version }} scan dir:. -o spdx-json=dist/sbom/synthkit.spdx.json -o cyclonedx-json=dist/sbom/synthkit.cdx.json

# inspect, prompt, or validate an offline capture through the forge CLI
[group('dev')]
forge *args:
    go run ./cmd/skforge {{ args }}

# Resolve an explicit-selection dump against documented metric names (unresolved is evidence).
[group("check")]
signals-conformance dump_file:
    go run ./internal/conformance -signals signals -dump {{ quote(dump_file) }}

# GitHub issues and the rknightion Project; maintainers only (needs the tracker tools and credentials)
[group('tracker')]
[positional-arguments]
tracker *args:
    #!/usr/bin/env bash
    set -euo pipefail
    export TRACKER_REPO=rknightion/synthkit TRACKER_PROJECT_OWNER=rknightion TRACKER_PROJECT=7
    export TRACKER_ISSUE_IDENTITY=app TRACKER_PROJECT_IDENTITY=user
    exec tracker-with-token "$@"

# print the issue a legacy board id (SKT-0001) became
[group('tracker')]
issue id:
    TRACKER_REPO=rknightion/synthkit tracker legacy {{ quote(id) }}
