# Loop: synthkit
tier: guarded
gate: just check
ci-required: ci-success
ci-budget: 40m
release-on-push: yes
deploy-on-push: no
grafana-stack: none
tracker: github
landing: pr

Issues are public: no tenant id, hostname, address or email in any issue, pull request or doc.
The tracker working model is `~/repos/agent-docs/docs/github-tracker.md` (maintainers only).

## Queue
- The queue is open issues labelled `ready` (`gh issue list --state open --label ready`).
- A charter selects among ready issues by kind, area, repo-local labels and priority (`p1` to `p3`).
  Never queue a `needs-owner` or `needs-triage` issue.
- Only the root writes issues and labels, using `gh`. A lane returns the status and
  the AC ticks it wants.
- A queue row names the issue as `#N`. A legacy board id (`SKT-0123`) resolves with `just issue <ID>`;
  `.github/tracker/id-map.json` is the map. `SK-N` ids in `cantfind.md` are not issue ids.

## Credentials
- Secrets live only in the ignored `.env`, never in YAML, a blueprint, a doc or an issue. A new
  variable goes in both `.env` and `.env.example`.
- The self-observability path uses a separate credential triplet and stack, never `GC_TOKEN`.
- A lane never needs a live credential: gate legs run offline, and live-stack recipes belong to the root.

## Traps
- `just selfobs-dashboard`, `just corpus-gcx` and `just provision` mutate a live Grafana stack and are
  `[confirm]`-gated. Stop and ask; never pass `--yes` or `JUST_YES=1`. Run `just` with stdin from
  `/dev/null`.
- Never invent a metric, label or field name: source `signals/<area>.md` or vendor docs, else add a
  PENDING to `cantfind.md`.
- A shipped blueprint carries plausible real-world rates only. Never raise a rate to force emission;
  a lane that must fire inside one tick belongs in `e2e/fixtures/`. Anything under `blueprints/` is
  deployable by an operator.
- Constructs and workloads never import each other, the blueprint package, OTel, selfobs or profiling.
  `internal/archtest` enforces it (`TestCatalogImportIsolation`), and a lane needing a cross-construct
  import stops and returns the question; never widen the allowlist to go green.
- Derive values from a seed unit (generation ID, entity identity), never the wall clock or a global
  RNG: the inventory gate compares two `-once -dump` runs. Counters and histograms are cumulative via
  `internal/state` (push totals); CloudWatch `_sum` series are per-period gauges, never `rate()`d, and
  `internal/cw` owns that. Request-scoped IDs never become labels; an absent dimension is omitted,
  never `""` or `"NA"`. Metrics go out by `sink/promrw` Remote-Write v2; OTLP carries traces only.
- When synthetic output diverges from observed reality, correct the synth, never the captured data.
  Record new observed signals in `signals/<area>.md` with provenance in the same run, and resolve a
  PENDING out of `cantfind.md`. Never import or renumber `SK-N` items.
- Every environment read in `internal/config` uses `get("LIT")` or `getInt("LIT")` with a string-literal
  key (`TestEnvSurfaceAligned` parses for them); put `.env` comments on their own line.
- Renderer changes are verified by inventory diff (`just dump` against `signals/`), not unit test.
- A new blueprint field or config struct needs `just gen`; `just gen-check` fails on drift. A new `.go`
  file needs the AGPL SPDX header (`just spdx-check`).
- `just race` excludes `internal/integration` on purpose (OOMs a 16 GB runner); `just test` covers it.
  Do not "fix" the exclusion.
- Slow tier: `just lab` (about 35 minutes) and `just race` (about 10 minutes) run in hosted CI, once on the
  final candidate. Never relax a timeout or assertion, or drop a `scripts/race-isolated.txt` case, to
  get green.
- Keep scratch off macOS's symlinked `/tmp`: private snapshot path validation fails under it.
- Docker `just secret-scan` from a linked worktree cannot read the worktree's git metadata: "0 commits
  scanned" is not a pass. Mount the metadata and confirm the commit count, or leave it to CI.
- The tree is habitually dirty: stage explicit paths, never `git add -A` or `git add .`.
- Release automation is release-please on push to main; the publish workflow also pushes the edge
  `:main` image on every push.

## Mutexes
- The full gate (go, go-race shards, e2e, ui, helm) runs in hosted CI on the PR; no lane runs it locally.
- Single-owner files, serialised: `internal/runner/`, `go.mod`, `go.sum`, shared core, fixture, shape,
  state and ledger types, each `blueprints/*.yaml`, `signals/<area>.md`, generated
  `BLUEPRINT-SCHEMA.md` and `fielddocs.json`, `cantfind.md`, `.env`, `.env.example`,
  `internal/archtest/arch_test.go`.
- `cantfind.md` appends are serialised so two lanes cannot claim the same `SK-N`;
  `internal/archtest/arch_test.go` allowlist changes are an architecture decision, not a lane action.
- Docker (`just e2e`, `just secret-scan`), the live Grafana stacks (the charter names which; never
  assume) and the reference EKS and Windows capture clusters (treat as absent unless just confirmed)
  are exclusive resources. A live capture is read-only and returns findings; the root applies the
  resulting `signals/` edits. Stack names and tenant IDs never enter a task, doc or commit message.

## Lane brief

- Before pushing, run changed-file formatting and light lint only (`gofmt -s -w <files>`,
  `uv run --locked ruff format <files>`, `uv run --locked ruff check <files>`, plus `just --fmt` if
  `justfile` changed), with no tests, no compiles, no `go vet` or typecheck, no full-repo lint, and
  no local-load or concurrency caps. Keep the heavy/full and Docker gates (`just check`, `go-race`
  shards, SPDX sweep, forbidden-words guard, `just e2e`, `just ui-check`, `just helm-test`,
  `just lab` and `just secret-scan`) in hosted CI (`ci-success`) once per head.
- Arm auto-merge once the head is clear and move on; wait for CI only when the next step needs the
  result (a red proof, an open stacked base, a repair log, a deploy proof). Red proof: push the red
  commit as a scratch draft PR on `<lane branch>-red-never-merge` titled `[never merge]`, open the
  real PR ready with `--no-auto`, arm it once the red run fails for the right reason, then close the
  scratch PR and delete its branch; a local test run is not a red proof. Before each landing read
  `main`'s latest `ci-success` state once, without waiting, and land only a fix while it is red;
  never wait for `main`'s merge run. Re-sync per run.md, plus when a merged PR changed `go.mod`,
  `go.sum`, a single-owner file under Mutexes or a generated file (`BLUEPRINT-SCHEMA.md`,
  `fielddocs.json`). Committed generated files (`just gen`) may be produced locally in a bounded
  batch even though generation compiles and this section otherwise forbids compiles; `gen-check`
  stays in hosted CI. At stop, check `ci-required` once on final `main`.
- One construct kind per lane under `internal/construct/<kind>/` and one workload kind per lane under
  `internal/workload/<kind>/` are disjoint by the isolation rule.
