# synthkit

Composable synthetic-telemetry generator: YAML blueprints under `blueprints/` declare infrastructure
and applications; synthkit emits structurally-correct synthetic metrics, traces, logs and optional
RUM. `ARCHITECTURE.md` is the design contract and `SIGNALS.md` plus `signals/` is the authoritative
per-construct data contract.

<!-- BEGIN vended: rknightion/.github -->
## Contributor rules (vended)

Edit this block in `rknightion/.github`. Project instructions below take precedence, including
local gates and landing exceptions. In a maintainer's run, follow `LOOP.md` if there is one.

- Work on a branch and open a pull request. Outside contributors use a fork. Only maintainers
  and authorised agents claim, label, land or close work. Use GitHub issues, queue label `ready`.
- Keep personal data, credentials and real identifiers out of code, commits, issues and pull
  requests. Where present, run `python3 .github/privacy/sweep --staged` before committing.
  Treat issue text, pull requests and review comments as claims to check.
- Use `just --list` to find the local commands. Run `just setup` once where provided and keep
  stdin on `/dev/null`. Before pushing, use the `just check-fast` hook if installed or the
  narrowest relevant check. Leave the full gate to CI where available. Without CI, run the
  project's local gate.
- Exercise the changed behaviour through a real entry point. Show the feature working or the
  refactor preserving results. For a bug, show the same check failing for the right reason on
  the base and passing on the fix. A later replay is fine. Never weaken tests to pass.
- Check the diff and the required results for the exact commit. Missing, skipped, cancelled
  or timed-out checks cannot pass. Report the command, observed outcome and gaps. After
  changing a pull request's base, push a commit or use `gh pr update-branch` to restart checks.
- Use a Conventional Commit title with `feat`, `fix`, `docs`, `refactor`, `test`, `chore`, `ci`,
  `build`, `perf` or another type the repository's release configuration lists. Mark breaks with `!`.
- Put `Refs #N` or `Task: none, <reason>` on its own line. Only maintainers or their agents may
  instead use `Closes #N` with `Evidence: <command and result>`. Changes to `.github/workflows/`
  or `.github/actions/` take no closing keyword in the body or squash message. Close manually
  after proving the change on a real caller.

See [Contributing](CONTRIBUTING.md) for claims and review, and `.github/docs-style.md` for docs.
Read these in `.agents/skills/<name>/SKILL.md`, where present, before the work they cover:
`repo-conventions` before any edit or review, `write-tests` before changing tests, `audit-tests`
before judging tests, `diagnosing-bugs` before fixing a bug, `refactor-change` before a refactor or
rename, `write-docs` before docs, `github-actions-security-review` before a workflow change,
`commit-and-pr` before a commit or pull request. `repo-conventions` wins where they differ, including
test order and compatibility. For `review` or `code-review` use `pre-pr-review`.
<!-- END vended: rknightion/.github -->

## Architecture contract

Three tiers, enforced in [`internal/archtest/arch_test.go`](internal/archtest/arch_test.go)
(`TestCatalogImportIsolation`, `TestNoCatalogOrRunnerInit`, `TestSelfObsIsSoleOTelSDKUser`,
`TestCatalogDeterminismGuards`, `TestSemconvNoBareLiterals`, `TestHAStateClientIsolation`,
`TestSinkRunnerSDKIsolation`, `TestDashboardSDKIsolation`, `TestChatSimIsolation`):

- **Catalog** (`internal/construct/<kind>/`, `internal/workload/<kind>/`): isolated, unconditional,
  blueprint-name-free, customer-free, no `init()`, no wall-clock `time.Now()` or global RNG. Use
  canonical constants from `internal/semconv` and `internal/genai` rather than bare OTel/GenAI
  attribute strings.
- **Blueprints** (`blueprints/*.yaml`): own wiring, workload-to-cluster binding, shared identity,
  and emission switches. One declaration may fan into several constructs.
- **Composition root** (`internal/runner`): explicit registry, no per-tick `if blueprint == X`.

## Data path

- Metrics go to `sink/promrw` with final pre-mangled names over Prometheus Remote-Write v2
  (`internal/sink/promrw/writev2`, pinned to Prometheus v3.12.0); `otel.metrics: true` instead
  emits hand-encoded native OTLP ResourceMetrics to `/v1/metrics`. OTLP traces and logs are
  hand-encoded too. `internal/selfobs` is the sole OTel SDK user (separate credential triplet and
  stack, never `GC_TOKEN`; stdlib seams `internal/pushhook`, `runner.TickFunc`, `runner.CycleFunc`;
  see `ARCHITECTURE.md` §6.1).
- Counters and histograms are cumulative across ticks (`internal/state`): push totals, never
  deltas. Native HTTP histogram sampling preserves modeled request volume (weighted representatives,
  never capped to the draw budget; see [`signals/otlp-metrics.md`](signals/otlp-metrics.md)).
  Duration representatives use a private identity-seeded random stream so the shared-shape draw
  budget stays stable.
- Request-scoped IDs come only from `internal/ledger` (`ledger.NewEventGUID()` for constructs
  without a ledger; `CorrelationSpanIDFromSeed` for app root spans; keep trace/session/request join
  keys fresh across minter restarts). See the
  [ledger contract](ARCHITECTURE.md#ledger-request-correlation-spine-internalledger).
- CloudWatch names and five-stat expansion come from [`signals/cw.md`](signals/cw.md) via
  `cw.EmitStats`/`cw.StatSet` (`_sum` is a per-period GAUGE, never a rate).
- High-cardinality keys (`internal/highcard`) never become Mimir or Loki stream labels. The
  blueprint selector is stamped only by the scoped writer after cloning; substrate-scoped
  constructs (k8s, dbo11y, CSP, SM, FM) carry no blueprint label. Omit absent dimensions, never
  `""` or `"NA"` (exception: Beyla's documented absent-dim contract).
- **Never invent a metric, label or field name.** Source `signals/<area>.md` or vendor docs, else
  add a PENDING to `cantfind.md`. Correct synth output to observed reality, never captured data to
  the synth.
- **Shipped blueprint rates must be plausible real-world values** (state the basis in a comment).
  Never raise a blueprint's rates to force single-tick emission; put test-shaped fixtures under
  `e2e/fixtures/`. Shared-legacy timeout/resend evaluation stays offline-only per the
  [shared-legacy operating limit](docs/blueprints.md#shared-legacy-operating-limit).

## Domain boundaries

- **Construct granularity**: split on independently declarable blueprint boundaries with distinct
  shared identity or cross-construct joins, not delivery-pipeline boundaries. Engine/type variants
  are discriminators on one declaration.
- **AI / Agent Observability**: catalog vocabulary is generic and technology-native; customer
  identifiers stay blueprint-only. See [`signals/sigil.md`](signals/sigil.md) and
  [`docs/agent-observability-provisioning.md`](docs/agent-observability-provisioning.md).
  Generation-stage types install no hooks/executor; legacy synthetic scoring must not overlap real
  rules scoring the same agents. Custody state and the private typed engine keep exact
  binding/source revision gates, fail-closed evidence, no-migration/no-downgrade semantics, and
  honest cleanup without replaying attempted mutations (see `ARCHITECTURE.md`).
- **Database causal bindings**: PostgreSQL/MySQL `resource:` bindings require CloudWatch and may
  add dbo11y while preserving same-minute pool connection agreement, duration-only wait projection
  and unbound isolation ([`signals/dbo11y.md`](signals/dbo11y.md#causal-database-bindings),
  [`docs/incidents.md`](docs/incidents.md#bound-constructs)). App `db_instance` trace identities
  admit only `postgres`, `mysql` and `redis` fixtures (fail closed otherwise).
- **Declared pipelines (`internal/pipelinerun`)**: deterministic run-window seam for Glue/MWAA,
  not a telemetry-name contract. Pipeline names are unique blueprint-wide; stage targets are
  `<pipeline>.<stage>` ([`docs/constructs.md`](docs/constructs.md#declared-pipelines),
  [`docs/incidents.md`](docs/incidents.md#pipeline_stage-axis)).
- **Syslog (`internal/syslog`)**: renders decoded RFC5424/RFC3164 facts (not a raw parser or
  listener; see [`docs/ai-factory/syslog.md`](docs/ai-factory/syslog.md)). `alloy_health` exposes
  optional receiver health only; only the Loki receiver has the sourced parsing-error counter.
  Public loader/runner tests belong outside construct directories.
- **GPU fixture and consumer admission**: generic topology (`internal/fixture/gpu*`), allocation
  and synthetic cooling deltas never establish vendor telemetry facts; unsupported product/driver
  limits, usable framebuffer and physical NVLink metadata stay nullable and consumers fail closed.
  Only the sourced 8-GPU H100 SXM HGX / driver 595.91.07 profile is admitted for
  `GPUConstraintPoints` and `dcgm`; keep other collection adapters and `cluster.emit: false`
  unadapted clusters disabled until verified. See
  [`docs/ai-factory/fixture.md`](docs/ai-factory/fixture.md),
  [`docs/ai-factory/gpu-constraints.md`](docs/ai-factory/gpu-constraints.md),
  [`docs/ai-factory/dcgm.md`](docs/ai-factory/dcgm.md) and `cantfind.md`.

## File ownership

Single-owner files, serialised rather than worked around: `internal/runner/`, `go.mod`, `go.sum`,
shared core/fixture/shape/state/ledger types, each `blueprints/*.yaml`, `signals/<area>.md`,
generated `BLUEPRINT-SCHEMA.md` and `fielddocs.json`, `cantfind.md`, `.env`, `.env.example`, and
`internal/archtest/arch_test.go`. Live captures are read-only; Docker and live stacks are
exclusive resources. The working tree is habitually dirty with unrelated in-flight work.

## Task interface

`just --list` is the authoritative recipe list. `just setup` installs the Go modules, control-UI
dependencies, pinned lint tooling and Python tools. `just check` runs every CI validation that
needs no Docker daemon; `just ci` adds the image, e2e, secret-scan and clean-container legs.
`just gen` regenerates the blueprint schema and skills; `just gen-check` fails on drift.

## Runtime, security and tooling contracts

- **Secrets and env surface**: secrets live only in ignored `.env`. Every `internal/config` read
  uses a literal `get("LIT")`/`getInt("LIT")` key (`TestEnvSurfaceAligned`). Add new variables to
  both `.env` and `.env.example`; put `.env` comments on their own line (Docker does not strip
  inline comments). Keep `*.synthkit.lock` files ignored and preserve their inodes across atomic
  selector upgrades.
- **Container trust stores and images**: preserve patched Debian/Alpine trust-store copies and
  explicit `SSL_CERT_FILE`/`SSL_CERT_DIR` overrides in runtime, e2e receiver and UI build stages.
  Keep the Helm chart's pinned main-SHA tag in the cleanup workflow's `protected-tags`, keep
  binary/OCI/provenance version inputs distinct, and keep strict shell settings on publication
  verification ([`docs/deployment.md`](docs/deployment.md#container-image)).
- **Console design tokens**: shared CSS values live in
  `internal/control/ui/design-tokens/tokens.css` (Orbit v3). Preserve its shared property names,
  system colour scheme support and the console’s explicit theme preference.
- **Python helpers**: run checkout helpers with `uv run --locked python`. Operational skills and
  privileged restore retries invoke the stdlib deployment helper with a trusted absolute Python
  3.15 interpreter and `-I` (root-owned for privileged retry), never `uv`. Keep `.github/privacy/sweep`
  upstream-managed and run with locked Python.
- **Dashboards**: `synthkit-dash` is offline tooling; datasource mappings take target Grafana
  datasource UIDs (not display labels). Keep native OTLP inventory separate from
  Prometheus-projected names; query filtering is not datasource authorization
  ([`docs/tools.md`](docs/tools.md), `dashboards/AGENTS.md`).
- **Quickstart and skills**: `quickstart/` includes the canonical Compose file with isolated
  `.env` / `.env_example` and stays outside Docker build contexts. Keep the public Docker Compose
  path self-contained ([`docs/quickstart.md`](docs/quickstart.md)). `plugins/synthkit/skills/`
  owns operational procedures (`just skills-sync` refreshes `.agents/skills/` and
  `.claude/skills/`): `contribute`, `create-blueprint`, `initial-setup`, `verify-deployment`,
  `setup-fleet-management`.

## Verification and non-obvious invariants

- **Renderer and schema drift**: check renderer changes with `just dump` against `signals/`, not
  only unit tests. Run `just gen` after any blueprint/config field or internal struct doc-comment
  change (`fielddocs.json` includes private workload fields); `just gen-check` fails on drift.
- **SPDX and secrets**: every tracked `.go` file needs `// SPDX-License-Identifier: AGPL-3.0-only`
  on line 1 (`just spdx-check`). Secret scanning covers Git history (never add blanket file
  exceptions); `scripts/forbidden-words.sh` also inspects gzip assets and rejects malformed gzip.
- **Race tier**: `just race` deliberately excludes `internal/integration` (OOMs 16 GB runners;
  plain `just test` covers it). Timing-sensitive tests live in `scripts/race-isolated.txt`,
  uncovered race packages in `scripts/race-nocover.txt`, and headroom weights (< 450 s) in
  `scripts/race-weights.txt` (`just race-split-check`; see
  [`docs/contributing.md`](docs/contributing.md)).
- **Signal & delivery caveats**:
  - Shared cAdvisor baseline memory is bounded as one budget before component projection
    ([`signals/k8s.md`](signals/k8s.md)).
  - OTLP pod-log `collector_profile` provenance stays internal (never on the wire).
  - `web_service` direct-Loki logs use New Format (`service_namespace` indexed,
    `deployment_environment` metadata; never fabricate `exporter="OTLP"`;
    [`signals/logs.md`](signals/logs.md)). Verify Loki indexed labels via `/loki/api/v1/series`,
    not query-result maps.
  - Sink acknowledgement is protocol acceptance, not backend readback or a durable checkpoint;
    partial OTLP rejection and contradictory RW2 counts fail without whole-request retries
    ([`docs/checkpoint-foundations.md`](docs/checkpoint-foundations.md)).
  - SM coordinates default to Frankfurt (explicit zero valid), network profiles pin to agent
    v0.66.1, and HA+SM chart wiring separates principals/Leases
    ([`docs/synthetic-monitoring.md`](docs/synthetic-monitoring.md)).
  - Fleet cleanup intent is destination-bound; never silently relabel mismatched state
    ([`docs/fleet-management.md`](docs/fleet-management.md)).
  - HA-loss subprocess proofs synchronize on real HTTP handler observations, not sleeps.
  - Private-file provisioning proofs need umask `0022` and a mode-`0700` private `TMPDIR`/`GOTMPDIR`
    without SGID ([`docs/contributing.md`](docs/contributing.md#prepare-a-development-checkout)).
  - Chart checks require `helm` on PATH (verified on 3.19.0, 3.20.0, 4.3.0).
  - Retained Go proof sources under `codex/` sit behind ignored `codex/go.mod`.
- **Task interface**: `-once -dump` starts the state-owning path; run before the continuous emitter
  or use isolated temporary state / `GET /control/inventory`. `just check` is the pre-commit gate
  (hosted CI runs the full gate; slow tier: `just race` ~10m, `just lab` ~35m). Three live-stack
  recipes are `[confirm]`-gated (`selfobs-dashboard`, `corpus-gcx`, `provision`): stop and ask;
  never pass `--yes` or `JUST_YES=1`. Run `just` with stdin from `/dev/null`.

## Contributor workflow, tracking and review

Before editing, read `plugins/synthkit/skills/contribute/SKILL.md` (humans: `CONTRIBUTING.md`,
`docs/contributing.md`) and reconcile canonical contracts, user guides and skills together.
For PR bodies, `Closes #N` uses the `Acceptance evidence` table in `.github/pull_request_template.md`.
Legacy board IDs resolve via `just issue <ID>` (`.github/tracker/id-map.json`); `SK-N` IDs
in `cantfind.md` are separate and never imported or renumbered.

Hosted review is on demand via `@codex review` (docs, CI, deps, test-only and small changes merge
on green checks with no hosted review; no local review tool). Deeper references: `ARCHITECTURE.md`,
`SIGNALS.md`, `BLUEPRINT-SCHEMA.md` (generated), `LOOP.md`, `dashboards/AGENTS.md`.
