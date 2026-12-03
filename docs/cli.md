---
title: CLI & Commands
description: Reference for every synthkit command, flag, verification mode, and just recipe.
---

# CLI & Commands

synthkit ships several binaries under `cmd/`. All configuration is environment-driven (read from `.env` or the process environment) unless flags override specific values. Build everything with `go build ./...`.

## synthkit — the generator

The main binary. Scans the directory named by `BLUEPRINTS` (default `./blueprints`) and loads only
the runtime identities selected by `BLUEPRINT_NAMES`. Empty/unset starts setup mode; `*` explicitly
loads the complete catalog.

```bash
./synthkit [flags]
```

| Flag | Default | Description |
|---|---|---|
| `-once` | false | Run one full cycle and exit. |
| `-fleet-unregister` | false | Explicit teardown: unregister exactly the collectors the selected resolved roster would register, including Kubernetes mirrors and persisted scaling. `UnregisterCollector` only marks each collector inactive; Fleet Management deletes inactive collectors after 30 days. No telemetry or registration is started. Exit zero only on successful teardown; requires `DRY_RUN=false` and cannot combine with other modes. Lease mode acquires leadership through the existing lifecycle before teardown; interruption before leadership or successful completion exits nonzero. |
| `-fleet-unregister-owned` | false | Full teardown from the persisted Fleet ownership ledger: permanently delete (irreversible, management `DeleteCollector`; `GC_FM_TOKEN` needs Fleet Management write access, and a refused delete is reported as `rejected`) every collector the ledger records for the configured `GC_FM_URL` and `GC_FM_STACK_ID`, including historical entries the current selection no longer names, and release each ID only after a confirmed-absence read. Prints one secret-free `fleet teardown receipt:` line and exits zero only when the status is `complete`. A missing or unbound ledger reports `no_ledger` and exits nonzero. Refuses dry-run, a foreign destination, a nonempty unbound legacy ledger, Kubernetes state with `HA_MODE=off`, and combination with other modes. See [fleet-management.md](fleet-management.md#full-teardown-from-the-ownership-ledger). |
| `-dump` | false | With `-once`: print the full series/label inventory to stdout (diff against `signals/`). |
| `-validate` | false | Offline validation of the selected local blueprint set; print JSON cardinality projections and diagnostics, then exit non-zero on errors. |
| `-preflight` | false | Validate and probe mandatory live Grafana endpoints, then exit with redacted lane/reason output. |
| `-healthcheck` | false | Exit successfully only when the local control plane reports delivery readiness; used by Compose. |
| `-startupcheck` | false | Read-only local `/control/startup` probe: boot completion only, never delivery or admission. Uses `JSON_HTTP_ADDR` directly, not `-env`; cannot combine with other modes or `-one-shot-deadline`. Requires a compatible image. See [startup versus delivery readiness](control-plane.md#startup-versus-delivery-readiness). |
| `-version` | false | Print `{"version":"X.Y.Z","revision":"<40-hex>"}` as JSON, then exit. Local builds report `dev`/`unknown` unless stamped. |
| `-env <path>` | `.env` | Path to the `.env` file (optional; falls back to process environment). |

**Verification modes** (I32):

```bash
# Validate a selected set offline (no credentials needed, no state writes).
BLUEPRINT_NAMES=otlp-native ./synthkit -validate

# Print the full inventory of distinct series names + label keys — push nothing.
SELFOBS_ENABLED=false DRY_RUN=true BLUEPRINT_NAMES=otlp-native ./synthkit -env /dev/null -once -dump

# One live cycle (DRY_RUN=false to push real data).
DRY_RUN=false BLUEPRINT_NAMES=otlp-native ./synthkit -once

# The continuous loop (default).
./synthkit
```

`DRY_RUN` defaults to `true`. You must explicitly set `DRY_RUN=false` to push synthetic data to Grafana Cloud. See [Configuration](configuration.md) for the full environment variable reference, and [Credentials](credentials.md) for how the Grafana Cloud tokens are scoped.

`-validate` uses `BLUEPRINTS`, `BLUEPRINT_NAMES`, `BLUEPRINT_DATA_DIR` and the source
configuration in `CONFIG_SNAPSHOT_PATH`. It reads built-ins, namespaced uploads and already-fetched
git snapshots; it never fetches remote sources, writes a boot manifest, changes file permissions,
provisions Synthetic Monitoring, starts self-observability or contacts telemetry endpoints.
This remains offline even with `DRY_RUN=false`. Empty selection validates the empty setup-mode set;
`BLUEPRINT_NAMES=*` selects all available local blueprints. Unknown selected names, strict schema
errors, cross-blueprint identity collisions and unavailable projections fail the command.

Stdout is one JSON object with `ok`, `blueprints` and `diagnostics`. Each blueprint has `name`,
`provenance`, `cardinality`, `estimated` and warning `diagnostics`. Set/load errors carry
`severity`, `source`, `stage` and `detail` in the top-level diagnostics array. Cardinality is the
number of distinct metric series observed in one throwaway dry cycle (including native OTLP
metrics), **not** a long-term upper bound; low-volume request lanes and time-dependent families may
vary or be absent in that cycle. `cardinality: -1` means the projection was unavailable. Runtime
control overrides are not applied. Validation takes precedence over other mode flags except
`-startupcheck`, which refuses combinations with any other mode.

**What `-dump` output is deterministic, and what isn't.** The authoritative section of a
`-dump` — each sink's `<name> {[sorted label/attribute keys]}` inventory block — is the
structural contract: series names, label/attribute key sets, and (for sigil) the ingest-kind →
operation-name mapping. That block is byte-identical across consecutive runs and is what a
diff against `signals/` should compare. Named OTLP logs have a separate `event_name` section, so
record attribute keys for different event types from the same service stay separate. Unnamed
logs, including pod logs, remain grouped by service.

The `[dry-run <sink>] N series e.g. <series>` lines underneath it are NOT part of that
contract — each one logs a single randomly-sampled exemplar per batch, so which exemplar gets
printed varies run to run by design. Never `diff` two raw `-dump` outputs line-for-line; it will
show noise from this sampling (and, for sigil, from genuinely fresh per-run correlation IDs — see
below) and prove nothing about a regression.

For the same reason, the sigil block's final summary line —
`== sigil: generations=N workflow_steps=N scores=N ==` — is a live COUNT, not part of the
structural contract, and it is expected to vary run to run: `internal/ledger` mints a fresh,
cryptographically-random `SessionID`/correlation ID per conversation on every run (by design —
correlation ids must be unique and unguessable, never derived from a seed unit). Per-conversation
turn count is a deterministic hash of that id (`internal/workload/aiagent/minter.go`'s
`TurnCount`), so a fresh id set naturally reshuffles the aggregate turn-derived counts
(`generations`, `scores`) even though the *number of conversations minted per tick* is itself
fully deterministic (fixed `sessions_per_min` config × the shape engine's fixed-seed PRNG). Do
not treat a `generations=`/`scores=` count mismatch across two `-once -dump` runs as a
determinism regression; treat a mismatch in the structural inventory block as one.

The control plane is available at `http://<bind>:<port>/control/` (default port **8088**). See [control-plane.md](control-plane.md).

## synthkit-deploy.py — deployment identity and rollback helper

The stdlib-only helper emits closed, secret-safe JSON reports. It never prints `.env` values or
private state content.

| Subcommand | Mutation boundary |
|---|---|
| `resolve-image` | Read-only selector precedence and mutable-tag report. |
| `set-image` | Compare-and-swap only `SYNTHKIT_IMAGE_REF`; preserves unrelated bytes and aborts on drift. Mutable `main`/`latest` needs `--allow-mutable`. |
| `snapshot-state` | Requires the named container stopped; creates an integrity-manifested external private snapshot. |
| `restore-state` | Requires the container stopped; verifies the snapshot, atomically replaces the validated state target, and retains displaced state. |
| `write-record` | Writes one external mode-0600 closed identity record. |
| `verify-image` | Read-only exact index/platform/config/binary/signature/provenance verification. |
| `check-compose` | Read-only minimum-version and default/profile rendering check with a fake env file. |
| `inspect-running` | Read-only cross-check of configured index, platform/config/image ID, health, binary version, and revision against expected values. |

`verify-image` trusts the reusable
`rknightion/.github/.github/workflows/container-publish.yml` workflow path across signer revisions.
That trade-off puts control of the workflow repository inside the trust boundary; it does not relax
the GitHub Actions OIDC issuer, synthkit source repository/digest/ref, OCI version/revision labels,
selected platform, or binary identity checks.

See [Deployment](deployment.md#reproducible-upgrade) for the ordered upgrade and rollback commands.

## sm-provision — Synthetic Monitoring provisioner

One-shot snapshot-bound provisioner for Synthetic Monitoring. The published image contains both
the emitter and provisioner at the same source version. The tool must match the current snapshot
version, but v2 activation survives release-only bumps with unchanged specs/target/schema. The first
v2 format upgrade requires explicit apply/restart. Preview is always the default.

```bash
docker compose --profile sm-provision run --rm sm-provision
SM_PROVISION_APPLY=true docker compose --profile sm-provision run --rm sm-provision
docker compose restart synthkit
```

Explicit ownership-bound cleanup is a separate subcommand. Preview it, then apply exactly the
previewed plan:

```bash
docker compose --profile sm-provision run --rm sm-provision cleanup
SM_PROVISION_APPLY=true docker compose --profile sm-provision run --rm sm-provision cleanup -confirm=<plan>
docker compose --profile sm-provision run --rm sm-provision help
```

Cleanup deletes only resources the ledger records as owned for the configured target, by recorded
ID, after rechecking each one's revision and specification. Every delete first stores a pending
intent; a delete counts as done only when an inventory read shows the ID gone. Every run that
reaches a plan prints a secret-free receipt line; a refused run prints none. Cleanup also runs
after SM is deselected or `STARTUP_DISABLED_KINDS=synthetic_monitoring` is set: with no snapshot
published, it binds to the ledger's recorded target and the stored state instead, and it never
re-enables SM emission. The Helm chart runs it through `smProvision.cleanup` (see
[Kubernetes](kubernetes.md#synthetic-monitoring-cleanup-job)). Any other argument is rejected
before configuration is read. See
[synthetic-monitoring.md](synthetic-monitoring.md#remove-provisioned-resources-explicit-cleanup).

| Environment variable | Required | Description |
|---|---|---|
| `GC_SM_URL` | yes | SM API base URL |
| `GC_SM_TOKEN` | yes | SM API bearer token |
| `CONFIG_SNAPSHOT_PATH` | no | File-mode emitter state path; Compose sets `/data/control-state.json`. Ignored by diskless Kubernetes SM storage. |
| `STATE_BACKEND` | no | `file` default or `kubernetes`; the latter uses in-cluster credentials only. |
| `STATE_SM_CONFIGMAP` | Kubernetes | Distinct precreated SM state slot. |
| `SM_PROVISION_LEASE_NAME` | Kubernetes | Precreated provisioning Lease distinct from `HA_LEASE_NAME`, shared by all writers to that SM slot. |
| `HA_NAMESPACE`, `POD_UID` | Kubernetes | Installation namespace and downward-API process identity. |
| `SM_PROVISION_APPLY` | no | Exact `true` enables mutations; absent/`false` previews |
| `SM_PROVISION_ADOPT_LEGACY` | no | Exact `true` records the exact-match plan during preview and allows only that same plan during apply |
| `SM_PROVISION_MIGRATE_TARGET` | no | Exact `true` previews or applies a credential/endpoint target migration; apply also requires `SM_PROVISION_APPLY=true` and a matching preview no older than 15 minutes |

`DRY_RUN` does not control this command. Source checkouts may use `go run ./cmd/sm-provision`, but
the Compose profile is the supported Docker-only deployment route. See
[synthetic-monitoring.md](synthetic-monitoring.md) for ownership and crash-recovery rules.
The in-cluster tool acquires its separate Lease before any SM request/state update and reuses the
HA request/operation/fence budgets. Acquisition is capped at two minutes; the invocation at ten.
There is no environment-selected API endpoint, KUBECONFIG fallback or automatic provisioning.
The [Kubernetes-state Helm Job](kubernetes.md#diskless-one-shot-job) supports HA emitters with
separate named state and Lease authority. Use matching emitter/tool images at least 1.6.0-rc.176;
preview, explicit apply and emitter restart/reacquisition remain required. File mode is still available.

## agento11y-provision - manual Agent Observability provisioning

Source-built, same-user local command that creates, disables and tears down the Agent Observability
resources declared in a blueprint's `agent_observability:` block. It is not in the published image
or Compose and installs no runtime admission. Build it with
`just build-packages ./cmd/agento11y-provision </dev/null`; flags, private inputs, lifecycle and exit
codes are in [agent-observability-provisioning.md](agent-observability-provisioning.md).

## blueprint-schema — schema artifact generator

Regenerates the blueprint schema artifacts from the live Go types: `BLUEPRINT-SCHEMA.md` (the human reference) and `internal/blueprintschema/fielddocs.json` (the embedded field-description index used by the control-plane UI). Run this whenever a blueprint field or construct/workload config changes.

```bash
go run ./cmd/blueprint-schema
# or
just gen
```

The gate test `TestSchemaCurrent` (run by `go test ./...`) fails if these artifacts drift from the live types. See [blueprint-reference.md](blueprint-reference.md).

## skcapture — environment snapshot tool

Inspects a Kubernetes environment via `kubectl` and writes a versioned, optionally age-encrypted inventory file for later processing by `skforge`.

```bash
skcapture [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--out <path>` | `capture.age` | Output file path. |
| `--passphrase-file <path>` | — | Path to a file containing the encryption passphrase. Required unless `--plain`. |
| `--plain` | false | Write unencrypted JSON. Mutually exclusive with `--passphrase-file`. |
| `--namespaces <list>` | (all) | Comma-separated namespace allow-list. |
| `--exclude-namespaces <list>` | `kube-system,kube-node-lease,kube-public` | Comma-separated namespace deny-list. |
| `--collectors <list>` | `k8s` | Comma-separated list of enabled collectors. |
| `--version` | — | Print tool version and schema version, then exit. |

`skcapture` imports only `internal/capture` and the Go standard library — it has no dependency on any blueprint, construct, or workload package. It never captures Secret or arbitrary ConfigMap data values; the former flags promising that behavior were removed. Its optional identity lookup reads only one named ConfigMap's `cluster` key. See [tools.md](tools.md) for the full capture-to-blueprint workflow.

## skforge — blueprint forge

Converts a captured inventory into a synthkit blueprint draft. Three subcommands:

```bash
skforge inspect <capture> --key <passphrase-file> [--plain]
skforge prompt  <capture> --key <passphrase-file> [--plain] [--report <path>]
skforge validate <blueprint.yaml>
```

| Subcommand | Description |
|---|---|
| `inspect` | Decrypt (or read plain) a capture file and print it as indented JSON. |
| `prompt` | Decrypt, map the deterministic skeleton, and emit a self-contained LLM prompt to stdout. Optionally write a coverage report to `--report`. |
| `validate` | Load a blueprint through the real registry + cardinality projection and print the result. Exits non-zero if invalid. |

| Flag | Applies to | Description |
|---|---|---|
| `--key <file>` | inspect, prompt | Path to the passphrase file. Required unless `--plain`. |
| `--plain` | inspect, prompt | Skip decryption; treat the file as plain JSON. |
| `--report <path>` | prompt | Write a coverage report to this path. |

See [tools.md](tools.md) for the full skcapture → skforge → blueprint workflow.

## synthkit-dash — dashboard generator

Generates Grafana v2 dashboards for a blueprint's synthetic telemetry. Resolves the blueprint, derives the signal manifest, runs registered templates, and writes dashboard JSON files.

```bash
just dashgen -blueprint <path> -out <dir> -datasource <group=name> [flags]
```

| Flag | Required | Description |
|---|---|---|
| `-blueprint <path>` | yes | Path to the blueprint YAML. |
| `-out <dir>` | yes | Output directory for generated JSON files. |
| `-integrations <path>` | no | Optional integrations config YAML for deep-link index. |
| `-folder <uid>` | no | UID for the generated Folder resource (defaults to `<blueprint>-dashboards`). |
| `-namespace <name>` | no | Derive every generated folder, dashboard and rule identity, internal `/d/` link, dropdown tag and inventory UID from `(namespace, legacy UID)` so independent installs of one blueprint do not collide. 1 to 12 characters of `a-z`, `0-9` and `_`, starting with a letter or digit; refused with no output if malformed. Absent: legacy UIDs, byte-identical output. See [tools.md](tools.md#namespacing-dashboard-uids). |
| `-datasource <group=name>` | yes, repeated | Explicit Grafana datasource UID for every rendered query group; v2 `datasource.name` is a resource UID. |

Always emits a Folder resource, a thin index dashboard, a metrics dashboard, and a panel inventory. Per-blueprint templates produce additional dashboards when registered. Use `-verify-inventory` and `-observations` to classify every panel as rendered, empty, or errored from normalized read-only observations. Push and validate with `gcx`. See [tools.md](tools.md).

## synthkit-control-dash — control dashboard generator

Generates the customer self-serve control dashboard: an Infinity-datasource-backed Grafana v2 dashboard exposing the master volume multiplier and incident scenario controls as read panels with native action buttons.

```bash
go run ./cmd/synthkit-control-dash -ds-name <name> -out <dir> [flags]
```

| Flag | Required | Description |
|---|---|---|
| `-ds-name <name>` | yes | Infinity datasource name. |
| `-out <dir>` | yes | Output directory for generated JSON. |
| `-write-base-url <url>` | required with `infinity` | Base URL for action-button POSTs; it must not end in `/control` because the generator appends `/control/...`. In `fetch` mode the browser must reach it; in `infinity` mode it must be an absolute HTTP or HTTPS URL without embedded credentials, a query or a fragment and the Infinity datasource must reach it. An empty fetch-mode value leaves relative paths. |
| `-blueprints <dir>` | no | Directory of `*.yaml` blueprints to enumerate scenarios from (default `./blueprints`). |
| `-action-mode <mode>` | no | `fetch` (default): browser-direct POST buttons. `infinity`: Grafana sends each POST server-side through the Infinity datasource. Requires `-ds-uid`, `-write-base-url`, and Grafana's `vizActionsAuth` feature toggle. |
| `-ds-uid <uid>` | with `infinity` | Infinity datasource UID used by server-side actions. |
| `-layout <name>` | no | `customer` (default) or `control-plane` instructor console. The latter requires `-action-mode infinity`. |
| `-prom-uid`, `-loki-uid` | with `control-plane` | Datasource UIDs for impact charts. |
| `-folder <uid>` | no | Target Grafana folder UID. |

Without `-write-base-url`, the buttons POST to relative `/control/...` paths on Grafana's own origin.
They work only when a reverse proxy on that origin routes `/control/` to the synthkit control plane.
Otherwise pass a browser-reachable `-write-base-url`.

In `infinity` mode, plain HTTP is acceptable only for the hop from Grafana through Private Data Source
Connect (PDC), or from inside the cluster, to a ClusterIP control-plane Service. Never expose the
control plane over plain HTTP across the public internet; use HTTPS elsewhere.

When `CONTROL_TOKEN` is set, the Infinity datasource stores the credential for server-side reads
and `infinity` actions; `fetch` actions use the browser's separate Basic challenge. No token is
embedded in the dashboard JSON. Anyone who can query the Infinity datasource can issue authenticated
control POSTs and change load or scenarios, even without viewing this dashboard or using its action
buttons. Restrict datasource query access and dashboard visibility to operators. Grafana's Viewer
restriction on dashboard actions does not protect the datasource from direct queries. See
[Grafana's feature note](https://grafana.com/whats-new/2025-09-03-actions-authentication-with-the-infinity-data-source/).

## just recipes

`just --list` is the authoritative recipe catalogue; use `just --show <recipe>` to inspect one
without guessing its implementation. Run `just check` before committing. `just ci` is the
Docker-capable CI superset.

| Recipe | Detail not carried by the recipe list |
|---|---|
| `just corpus-gcx <context> [since]` | Requires an explicit gcx context and confirms before it cumulatively merges read-back evidence into `reality-corpus/`. |
| `just published-e2e` | Requires `SYNTHKIT_PUBLISHED_IMAGE_REF`, `SYNTHKIT_EXPECTED_VERSION`, and `SYNTHKIT_EXPECTED_REVISION`; it exercises that exact published image through committed Compose. |
| `just lab [permutations...]` | Long-running k3d capture matrix (about 45 minutes) requiring Docker, k3d, Helm, and kubectl. |
| `just proto-drift-check` | Network call outside `just check`; run before re-vendoring the RW2 proto or cutting a release. |

## Claude Code marketplace plugin

The supported marketplace host is **Claude Code** with plugin marketplace support. It is a host
application prerequisite; the following are **not shell commands**. Open Claude Code, focus its
chat input, and enter each slash command there:

```text
/plugin marketplace add rknightion/synthkit
/plugin install synthkit@synthkit
```

After installation, start each bundled skill from the Claude Code chat input (again, not from a
shell):

```text
/synthkit:initial-setup
/synthkit:verify-deployment
/synthkit:create-blueprint
/synthkit:setup-fleet-management
```

The plugin supplies guidance and helper scripts only. It does not clone synthkit or install its
binary. Clone or locate the checkout separately, then open that checkout in Claude Code before
starting a deployment or blueprint skill.

Plugin installation is relocation-safe: install it from any directory, then later open or `cd` to
the synthkit checkout and invoke a namespaced skill. The skill resolves its own helper files from
the installed plugin and verifies the checkout root before touching repository files. Do not copy
the plugin directory into the checkout or try to paste `/plugin …` commands into a terminal.
