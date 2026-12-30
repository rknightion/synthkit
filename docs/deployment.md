---
title: Deployment
description: How to deploy synthkit with Docker Compose or the Helm chart, including volume setup, networking, and the published container image.
kind: guide
reader: operator
---

# Deployment

There are two supported deployments, both running the same published image with the same
environment surface:

- **Docker Compose** on a persistent host — the canonical deployment, and the subject of this page.
  The committed `docker-compose.yml` is secret-free; all credentials and configuration come from a
  gitignored `.env` file you provision on the host.
- **Kubernetes**, via the Helm chart in `charts/synthkit/` — see [Kubernetes](kubernetes.md). The
  chart supplies credentials from existing Secrets grouped by destination stack, keeps the control
  plane closed by default, and holds `/data` on a PersistentVolumeClaim.

Everything on this page about the `/data` contract, queue memory, image verification and counter
resets applies to both. The two pages differ only in how values are supplied and what is reachable
from outside the process.

---

## Quick deploy

=== "Docker Compose (canonical)"

    Follow the [Docker Quick Start](quickstart.md) for a fresh public clone. It contains the complete configuration, private state-directory preparation, offline preview, preflight and browser readback path without a host Go/Node/just installation.

    For an already configured first deployment:

    ```bash
    docker compose up -d --wait --wait-timeout 180 synthkit
    ```

    Replacing an existing deployment is a different operation: use the [snapshot/CAS upgrade and rollback procedure](#reproducible-upgrade). Do not overwrite its `.env` or clear its state to restart onboarding.

=== "Kubernetes (Helm)"

    ```bash
    git clone https://github.com/rknightion/synthkit.git
    cd synthkit

    # Dry run first — renders every estate, pushes nothing, needs no credentials.
    helm install synthkit ./charts/synthkit \
      --namespace synthkit --create-namespace \
      --set config.blueprintNames=otlp-native

    kubectl -n synthkit rollout status deploy/synthkit

    # The control plane is closed by default; reach it without exposing anything.
    kubectl -n synthkit port-forward deploy/synthkit 8088:8088
    open http://127.0.0.1:8088/control/ui
    ```

    Credentials, the exposure acknowledgement, the state claim and resource sizing are all
    covered in [Kubernetes](kubernetes.md).

=== "Local binary"

    ```bash
    go build ./cmd/synthkit

    # Dry run (offline, no push):
    SELFOBS_ENABLED=false DRY_RUN=true BLUEPRINT_NAMES=otlp-native ./synthkit -env /dev/null -once -dump

    # Live run:
    install -m 600 .env.example .env   # fill credentials
    ./synthkit
    ```

---

## Helm startup command opt-in

The chart defaults `probes.startupCommand` to `-healthcheck` for compatibility with older
images. The only other accepted value is `-startupcheck`; it changes **only** the startup probe.
Before opting in, verify the exact selected image digest and its binary's full source revision
using [image verification](#container-image), and verify that this exact binary implements
`-startupcheck`. Helm rendering cannot attest flag support or image compatibility. Do not assume
the chart's current default image supports the new flag. Select a verified compatible image
explicitly with `image.repository` and `image.digest` (or clear `image.digest` when deliberately
using `image.tag`) alongside `probes.startupCommand: "-startupcheck"`.

On a compatible binary, startup success proves boot only, not live delivery. Readiness continues
to run `-healthcheck`: selecting `DRY_RUN` or a sparse lane without a current successful sink
acknowledgement must not become Kubernetes Ready or Argo Healthy merely because startup passed.
Keep readiness and startup probes enabled and retain their timing and failure thresholds; do not
raise emission rates to force readiness. Liveness remains **off by default** and, if explicitly
enabled, still uses the delivery-aware `-healthcheck`, which can crash-loop during a backend
outage. This opt-in neither changes readiness/liveness commands nor certifies backend readback.

## The `/data` volume contract

!!! warning "Must be a DIRECTORY — not a single-file bind mount"
    The control plane saves state atomically (write → rename). A single-file bind mount breaks the rename step and silently wipes state on every tick. Mount a **directory** and let synthkit manage the files inside it.

The Helm chart mounts the same `/data` on a PersistentVolumeClaim and sets `fsGroup: 65532` so
the same ownership requirement is met without a manual `install -d`; see [Kubernetes](kubernetes.md).

The `/data` directory holds:

- `control-state.json` - live control-plane state (volume multiplier, active scenarios, scaling overrides). Startup probes persistence by writing the current snapshot.
- `blueprints/` — staged custom and git-sourced blueprints (subdirectories `custom/`, `git/<id>/`, `.boot-manifest.json`).
- `runtime/` — owner-only Synthetic Monitoring snapshot, activation registration, durable ownership
  ledger, adoption-preview marker, lock, and pending journal used by the version-matched one-shot
  provisioner.

For a direct container deployment using file state, set `CONFIG_SNAPSHOT_PATH` to a file inside a
retained writable directory mount, such as `/data/control-state.json`, and set `BLUEPRINT_DATA_DIR`
to a directory on the mount, such as `/data/blueprints`. Their relative defaults resolve inside
`/app`, which is root-owned and not writable by uid 65532. If you are upgrading a direct deployment
that stored state under `/app`, preserve its snapshot, related state and staged blueprints in the
retained directory before replacing the container, then set both paths to the preserved locations.
Otherwise the snapshot write probe fails and blueprint staging cannot write there.

The container image runs as **uid 65532** (distroless nonroot). The bind-mount directory must be owned by this uid or state saves fail. Use the pinned helper command in the [Docker Quick Start](quickstart.md#2-prepare-private-storage-and-preview-offline), which avoids `sudo` and works when Docker owns the bind-mount filesystem:

```bash
state_dir="$PWD/control-state-data"
if [ -L "$state_dir" ] || { [ -e "$state_dir" ] && [ ! -d "$state_dir" ]; }; then echo 'refusing unsafe state path' >&2; exit 1; fi
mkdir -p "$state_dir"
chmod 700 "$state_dir"
docker run --rm --volume "$state_dir:/data" --entrypoint /bin/sh \
  node:24-alpine@sha256:d32cdf619f63fe0471182d08996dd516c6275bb5fd31ae06e55a570bd9e1ad43 \
  -ceu 'chown 65532:65532 /data; chmod 0700 /data'
```

If a control-plane change made in the operator UI doesn't survive a restart, check `persist.last_error` in `/control/status` — a `permission denied` there confirms the ownership problem.

Resetting state is destructive maintenance, not an upgrade or rollback technique. Stop synthkit and
take a retained integrity snapshot before removing anything. Resetting only control-plane choices
removes `control-state-data/control-state.json`; a full `/data` reset also removes
`control-state-data/runtime/`, including Synthetic Monitoring ownership, registration,
adoption-preview, and crash-recovery state. Existing remote resources then become foreign until
explicitly previewed and adopted. Never remove runtime state from a running container.

---

## Networking and exposure

By default `SYNTHKIT_BIND=127.0.0.1` — the control plane is loopback-only and may remain token-free.

!!! danger "Non-loopback exposure requires an explicit policy"
    Startup fails unless a non-loopback deployment has `CONTROL_TOKEN` and
    `CONTROL_EXPOSURE_ACK=trusted-network` or `tls-proxy`. Basic auth protects sensitive reads and
    mutations but does not encrypt them. Never send it over untrusted plaintext HTTP.

| Scenario | What to do |
|---|---|
| Grafana Cloud Infinity datasource on a **different host** | Set a non-loopback `SYNTHKIT_BIND`, `CONTROL_TOKEN`, and the appropriate `CONTROL_EXPOSURE_ACK`; configure the datasource with Basic auth. |
| Grafana Cloud reaching it **privately** | Use a PDC Tailscale connection — Grafana Cloud reaches the Tailscale IP directly; no public exposure needed. |
| Browser-trusted HTTPS endpoint | Run `tailscale serve https:443 / http://127.0.0.1:8088` alongside synthkit. Set `CONTROL_TOKEN`, or list the HTTPS address in [`CONTROL_ALLOWED_ORIGINS`](control-plane.md#host-names-without-a-token). |
| Secure remote access | SSH-tunnel: `ssh -L 8088:localhost:8088 <host>` and access `http://localhost:8088/control/ui` locally. |

The compose file uses the same interpolated `${SYNTHKIT_BIND:-127.0.0.1}` for port publication and
inside the container's exposure check. The binary itself binds `0.0.0.0:8088` inside the container.

On Kubernetes the equivalent gate is `controlPlane.exposure.ack`, which takes the same two exact
values and additionally requires a control-token Secret before any Service is rendered. The closed
default binds loopback inside the pod and is reached with `kubectl port-forward`, which enters the
pod's network namespace. See [Kubernetes](kubernetes.md#the-control-plane-is-closed-by-default).

---

## Docker-only Synthetic Monitoring provisioning

`docker compose up -d` never provisions Synthetic Monitoring. With an SM blueprint selected and
`GC_SM_URL`/`GC_SM_TOKEN` configured, the emitter first writes the exact private snapshot and keeps
SM emission suppressed. Preview and apply the opt-in one-shot job from the same image:

    docker compose --profile sm-provision run --rm sm-provision
    SM_PROVISION_APPLY=true docker compose --profile sm-provision run --rm sm-provision
    docker compose restart synthkit

The job receives only `GC_SM_URL`, `GC_SM_TOKEN`, its three explicit control flags, and `/data`; it
does not inherit the emitter's other credentials. It has no port, restart policy, host Go toolchain,
or long-running role. The restart validates the matching registration and activates the lane.
The first v2 activation-format upgrade requires explicit apply/restart and preserves all v1 ownership,
preview, pending and lock evidence. Subsequent release-only image changes retain activation when
specification/target/schema match; the write tool must still equal the current snapshot version.
Compose remains file-mode. The standalone in-cluster command can use a dedicated named SM Lease and
aggregate ConfigMap without shared disk. The [Kubernetes-state Helm Job](kubernetes.md#diskless-one-shot-job)
also wires named SM state into HA emitters using matching images at least 1.6.0-rc.176, separate
principals and Leases, and explicit preview/apply/restart. If a
collision, stale binding, or pending/ambiguous journal is reported, leave the emitter suppressed
and inspect ownership before retrying. The provisioner never deletes remote resources.

Credential or endpoint rotation requires a new emitter snapshot plus an explicit
`SM_PROVISION_MIGRATE_TARGET=true` preview. Apply within 15 minutes with both the migration and apply
flags; the preview-bound migration revalidates every owned resource before atomically rebinding the
ledger and makes no remote API writes. Reconcile resource/configuration changes separately. An
interrupted post-rebind migration retains its marker and requires the same migration-plus-
apply command to resume. See [Synthetic Monitoring](synthetic-monitoring.md) for the exact sequence.

---

## Capacity, queue memory, and container limits

Each configured sink has its own in-memory queue. `SEND_QUEUE_CAPACITY` is the maximum queued item
count **per sink**, divided across `SEND_SHARDS`; it is not a byte limit. Items differ substantially:
a metric series, Loki stream, OTLP resource, Faro beacon, profile, and Sigil export retain different
maps, slices, strings, and encoded payloads. Do not estimate memory as capacity times one universal
struct size.

Use a controlled fake-sink pressure test for the selected blueprint set and calculate:

```text
retained bytes/item for sink ~= (heap_at_depth - steady_heap) / (depth_at_sample - steady_depth)
queue memory budget          ~= sum(capacity_per_sink * measured bytes/item for that sink)
container memory             >= steady_heap + queue budget + encoding/retry headroom
```

`/control/health` exposes `process.heap_bytes`; `/control/status` exposes each queue's `depth`,
`blocked_enqueues`, cumulative `dropped_items`, and current/recovered loss state. Sample after several
ticks at steady state, then during an isolated fake-sink stall. Never stall a real Grafana endpoint
to size the queue.

On 2026-08-21 the single-blueprint standing deployment measured about 300.5 MiB resident
memory and 0.53% of one CPU in a one-shot `docker stats` sample. That is a baseline, not a full-queue
capacity guarantee. A practical initial allocation for a small explicit blueprint set is 1 CPU and
1 GiB, with at least 2x the measured steady heap free; increase memory or reduce
`SEND_QUEUE_CAPACITY` when the pressure calculation exceeds that headroom. For a larger catalog,
measure first rather than copying the small-deployment limit.

Example operator override:

```yaml
services:
  synthkit:
    cpus: "1.0"
    mem_limit: 1g
    logging:
      driver: json-file
      options:
        max-size: "10m"
        max-file: "3"
```

Backpressure is intentional: when one shard buffer fills, the producer tick blocks instead of
growing memory without bound. A slow or unavailable sink can therefore lengthen a cycle and cause
later scheduled ticks to be dropped. OTLP has the longest retry window (up to five minutes), so an
OTLP outage can hold a shard and apply backpressure much longer than the other HTTP sinks. After
retry exhaustion, failed sub-batches are discarded and counted; there is no disk replay. Keep Docker
log rotation bounded because repeated outage warnings otherwise compete with queue memory and state
on the host filesystem.

---

## Container image

The published multi-arch image (amd64 + arm64) is at:

```text
ghcr.io/rknightion/synthkit:<X.Y.Z>
ghcr.io/rknightion/synthkit:latest
ghcr.io/rknightion/synthkit:main
```

Built by CI on each push to `main` and each tagged release. Release Git tags have the form
`vX.Y.Z`; GHCR strips the leading `v` from the image tag. The image is signed with cosign and ships
with SBOM and provenance attestations.

`SYNTHKIT_IMAGE_REF` is the preferred Compose selector and may contain a release tag or complete
index-digest reference. The committed `.env.example` selects a published, healthcheck-capable image;
copying it preserves that known-good pin. The current default is 1.6.4. Earlier pins are retained
below so their historical identities can still be checked. Independent publication inputs are:

| Selection | Reference | Binary version | Full source revision | Publication |
| --- | --- | --- | --- | --- |
| Current Compose default | `ghcr.io/rknightion/synthkit@sha256:b675f4b2a7efa18b51f2b00e690aea134a83221fe5540a2e57e13a788718c5f4` | `1.6.4` | `affa09d9c59f76cd4ceec7c8545891c187d1c840` | [v1.6.4 release](https://github.com/rknightion/synthkit/releases/tag/v1.6.4), Git ref `refs/tags/v1.6.4`; OCI version label `1.6.4` |
| Previous Compose default | `ghcr.io/rknightion/synthkit@sha256:6c63a879bbc2af4921392f2dc95ce08a633e9edc09435c8e190c0da582f2730d` | `1.6.3` | `87f8376f8551e73d7fa916a0f36ca65d38055cac` | [v1.6.3 release](https://github.com/rknightion/synthkit/releases/tag/v1.6.3), Git ref `refs/tags/v1.6.3`; OCI version label `1.6.3` |
| Earlier Compose default | `ghcr.io/rknightion/synthkit@sha256:098eda6ae8bc36b72cffe7e1e81c3b809345e4680d404910fecb7e8d2a4eecf9` | `1.6.1` | `975f1bbe000e30ca3fd578e8872adfc3cc037fdd` | [v1.6.1 release](https://github.com/rknightion/synthkit/releases/tag/v1.6.1), Git ref `refs/tags/v1.6.1`; OCI version label `1.6.1` |
| Historical Compose default | `ghcr.io/rknightion/synthkit@sha256:0ddf2e621d7a0023c058d39e366de4aa00fc947ca748cf31f6a4399a2069525f` | `1.3.1` | `bcf9a1e6dfe099bfd04bd7b69e4cb75c0a9999de` | [v1.3.1 release](https://github.com/rknightion/synthkit/releases/tag/v1.3.1), Git ref `refs/tags/v1.3.1`; OCI version label `v1.3.1` |

The 1.6.4 default includes `/app/synthkit-dash` and the native HTTP template for `otlp-native`;
use the [Docker dashboard export](tools.md#synthkit-dash-grafana-dashboard-generator) without a
host development toolchain. The historical 1.3.1 pin contains neither. A current Dockerfile or a
blueprint with the same name does not establish what an older image contains: check its independent
publication inputs and supported commands before selecting it.

The running-image inspector selects the explicitly expected index from Docker's local digest
aliases. It still verifies the selected registry platform, config identity and running binary;
additional index or platform aliases do not replace those checks.

`SYNTHKIT_IMAGE_TAG` is legacy compatibility for a bare
tag and is consulted only when `SYNTHKIT_IMAGE_REF` is absent or empty. A malformed or unavailable
preferred reference fails: Compose and the deployment helper never fall back silently.

| Selector | Image | Notes |
|---|---|---|
| `SYNTHKIT_IMAGE_REF=ghcr.io/rknightion/synthkit@sha256:<index>` | immutable release index | Preferred for standing deployments. |
| `SYNTHKIT_IMAGE_REF=ghcr.io/rknightion/synthkit:X.Y.Z` | released version tag | Reproducible while the registry tag remains intact; record its resolved digest. |
| `SYNTHKIT_IMAGE_REF=...:main` or `...:latest` | mutable edge | Deliberate testing only. Pass `--allow-mutable` to `set-image` and pull explicitly before recreate. |
| `SYNTHKIT_IMAGE_TAG=X.Y.Z` | legacy fallback | Bare tag only; ignored when the preferred selector is non-empty. |

An image has several related identities. The **registry index digest** names the multi-platform
artifact; the **platform manifest digest** selects one OS/architecture from that index; the **OCI
config digest** identifies the selected image configuration; and Docker's **running image ID** is a
distinct runtime observation. `inspect-running` accepts two closed identity paths:

- **Classic Docker config ID** (`runtime_identity: oci_config_digest`): the running image ID equals
  the selected platform manifest's OCI config digest.
- **Containerd index ID** (`runtime_identity: index_with_platform_descriptor`): the running image ID
  equals the configured immutable index digest, and the container's `ImageManifestDescriptor.digest`
  equals the exact child manifest selected from that index for the runtime OS/architecture. The
  helper still resolves that child manifest's OCI config digest; it does not require the index ID
  to equal the config digest.

Both paths require the exact configured digest reference in `ghcr.io/rknightion/synthkit`, a matching
runtime repository index digest, one matching platform manifest, and the running binary's expected
version and complete source revision. Missing, malformed or mismatched descriptor evidence cannot
close the containerd path. `inspect-running` binds runtime identity only: it does **not** verify a
signature or provenance, and neither path replaces the artifact verification below.

Verify a release before changing a deployment. The current publisher labels a stable Git tag
`vX.Y.Z` with binary and OCI version `X.Y.Z`. Prereleases retain the Git tag spelling in the OCI
label, such as `vX.Y.Z-rc.N`, while their binary version omits the leading `v`. Keep these inputs
independent and use the publication record for older artifacts, including the prefixed `v1.3.1`
label above. Never derive an expected label from the candidate being verified.

```bash
uv run --locked python scripts/synthkit-deploy.py verify-image \
  --reference ghcr.io/rknightion/synthkit@sha256:<index> \
  --expected-version X.Y.Z \
  --expected-oci-version X.Y.Z \
  --expected-revision <40-hex-source-sha> \
  --source-ref refs/tags/vX.Y.Z \
  --platform linux/amd64
```

This checks the exact index and selected manifest/config, `synthkit -version`, the keyless cosign
signature, and GitHub provenance bound to the repository, tag ref, source SHA, reusable signer
workflow path, and GitHub Actions OIDC issuer. The signer workflow revision is deliberately not
pinned: verification accepts any revision of
`rknightion/.github/.github/workflows/container-publish.yml`, so the trust boundary includes Rob's
continued control of that repository and workflow. The source repository, source revision and ref,
OCI version/revision labels, selected platform identity, and binary-reported identity remain exact
requirements. Its output contains closed statuses and non-secret identities.

The `verify-image` command above is release-only: its `--expected-oci-version` validation does not
accept `main`. Do not substitute a made-up release version for a main build or treat a successful
`inspect-running` report as cryptographic verification. For a main artifact, retain separate public
signature and provenance verification bound to the exact index, source repository
`rknightion/synthkit`, full source revision and `refs/heads/main`, the same reusable signer workflow
and GitHub Actions OIDC issuer above. Also check the selected platform manifest/config, actual OCI
version/revision labels and binary-reported version/revision. The helper's release verification
interface does not automate that main-build verification.

For example, the public [publish run 40035246758](https://github.com/rknightion/synthkit/actions/runs/40035246758)
identifies `main-7573924`, source `7573924c31d51b1868dc4dfba1211f42aafd2b44`, and immutable index
`ghcr.io/rknightion/synthkit@sha256:73995cff362e1da8429a8ff9562014730f6e511b83baeee31226b1d48ce2cb80`.
These public identities locate the artifact; they are not a substitute for the verification
requirements above. The cleanup workflow protects `main-7573924` alongside the current chart image
and stable tags; ordinary unprotected main-SHA edge images retain their seven-day expiry.

**Building from source (opt-in).** If you need to test local changes, override the compose file:

```bash
docker compose -f docker-compose.yml -f docker-compose.build.yml up -d --build
```

The `VERSION` build-arg is stamped as `service.version` in self-observability and as the default
`version` tag in synthkit's own process profiles. Go SDK-push workload profiles use the
[workload version](workloads.md) instead. `REVISION` supplies the complete source commit reported
by `synthkit -version`. Published images have both stamped by CI.

---

## Reproducible upgrade

!!! warning "Selection default changed to emit nothing"
    Empty or unset `BLUEPRINT_NAMES` now starts setup mode. Before upgrading an existing deployment
    that relied on the former implicit full catalog, set `BLUEPRINT_NAMES=*` to preserve that
    behavior, or preferably list the exact blueprint identities you intend to emit.

Use Docker Compose 2.24.4 or later. Never run raw `docker compose config` against the real `.env`;
render with `.env.example` or generated fake inputs through `just compose-check`.

### Public release ledger for the tested transition

The following public GHCR index digests were resolved from the registry on 2026-08-30. They are
immutable references; the tag column is provenance only and must not be substituted into an
upgrade or rollback command.

| Release | Immutable index reference | Version | Complete revision |
|---|---|---|---|
| `1.4.0-rc.38` | `ghcr.io/rknightion/synthkit@sha256:3a434bfbde910c71d7f98c81968f92a68a7bb854d563dcf1b34f4a622043c2cf` | `1.4.0-rc.38` | `c6e4d1fa1776e4f7589acbb82bfde75f4773ccb2` |
| `1.4.0-rc.37` | `ghcr.io/rknightion/synthkit@sha256:f3598bc125d40e82ac820a3ad971266838da2427daa727a29ec941ed41c28a66` | `1.4.0-rc.37` | `0683180cc71e3aa2cbea3a8bfcf42a9ec85ae30b` |

Use rc.37 → rc.38 for the reproducible upgrade, then rc.38 → rc.37 for the rollback below. Before
each selector change, verify the exact digest and its complete revision from public registry,
signature, and provenance evidence:

```bash
uv run --locked python scripts/synthkit-deploy.py verify-image \
  --reference ghcr.io/rknightion/synthkit@sha256:f3598bc125d40e82ac820a3ad971266838da2427daa727a29ec941ed41c28a66 \
  --expected-version 1.4.0-rc.37 --expected-oci-version v1.4.0-rc.37 \
  --expected-revision 0683180cc71e3aa2cbea3a8bfcf42a9ec85ae30b \
  --source-ref refs/tags/v1.4.0-rc.37 --platform linux/amd64
uv run --locked python scripts/synthkit-deploy.py verify-image \
  --reference ghcr.io/rknightion/synthkit@sha256:3a434bfbde910c71d7f98c81968f92a68a7bb854d563dcf1b34f4a622043c2cf \
  --expected-version 1.4.0-rc.38 --expected-oci-version v1.4.0-rc.38 \
  --expected-revision c6e4d1fa1776e4f7589acbb82bfde75f4773ccb2 \
  --source-ref refs/tags/v1.4.0-rc.38 --platform linux/amd64
```

The helper's successful closed reports are the release evidence. Do not use private release
metadata, image cache observations, a mutable tag, or a shortened revision as a substitute.

Set the candidate identity from the verified release, and the current expected identity from its
previous deployment record. Records and snapshots belong outside the checkout:

```bash
CHECKOUT="$(git rev-parse --show-toplevel)"
STATE_DIR="$(cd control-state-data && pwd -P)"
DEPLOYMENT_ROOT="$(dirname "$STATE_DIR")"
RECORDS_DIR="/absolute/private/path/synthkit-deployment-records"
CONTAINER_ID="$(docker compose ps -q synthkit)"
CANDIDATE_REF="ghcr.io/rknightion/synthkit@sha256:3a434bfbde910c71d7f98c81968f92a68a7bb854d563dcf1b34f4a622043c2cf"
CANDIDATE_VERSION="1.4.0-rc.38"
CANDIDATE_OCI_VERSION="v1.4.0-rc.38"
CANDIDATE_REVISION="c6e4d1fa1776e4f7589acbb82bfde75f4773ccb2"
PREVIOUS_RECORD="$RECORDS_DIR/current.json"

test -f "$PREVIOUS_RECORD" && test ! -L "$PREVIOUS_RECORD" || exit 1
CURRENT_REF="$(jq -er '.identity.configured_ref | strings | select(length > 0)' "$PREVIOUS_RECORD")"
CURRENT_VERSION="$(jq -er '.identity.version | strings | select(length > 0)' "$PREVIOUS_RECORD")"
CURRENT_REVISION="$(jq -er '.identity.revision | strings | select(test("^[0-9a-f]{40}$"))' "$PREVIOUS_RECORD")"
case "$CURRENT_REF" in
  ghcr.io/rknightion/synthkit@sha256:*) ;;
  *) echo "previous deployment record is not digest-bound" >&2; exit 1 ;;
esac

just compose-check
uv run --locked python scripts/synthkit-deploy.py verify-image \
  --reference "$CANDIDATE_REF" --expected-version "$CANDIDATE_VERSION" \
  --expected-oci-version "$CANDIDATE_OCI_VERSION" --expected-revision "$CANDIDATE_REVISION" \
  --source-ref "refs/tags/v$CANDIDATE_VERSION" --platform linux/amd64
```

If the previous record contains a tag rather than an index digest, stop here. Resolve that tag to
its exact index digest, verify the artifact and source identity, and write a replacement
digest-bound record before continuing; `inspect-running` deliberately does not accept a tag.

Before stopping it, record the selected blueprint set and force a small, explicit control-state
change. These authenticated reads are the config-snapshot persistence assertion; they do not read
or print credentials. `curl -u control` prompts for `CONTROL_TOKEN` rather than placing it in a
command line.

```bash
curl -fsS -u control http://127.0.0.1:8088/control/schema \
  > "$RECORDS_DIR/schema-before-upgrade.json"
jq -e '.blueprints | index("otlp-native")' \
  "$RECORDS_DIR/schema-before-upgrade.json" > /dev/null
curl -fsS -u control -X POST http://127.0.0.1:8088/control/load \
  -H 'Content-Type: application/json' -d '{"volume_multiplier":1.25}' \
  > /dev/null
curl -fsS -u control http://127.0.0.1:8088/control/state \
  > "$RECORDS_DIR/control-state-before-upgrade.json"
jq -e '.volume_multiplier == 1.25' \
  "$RECORDS_DIR/control-state-before-upgrade.json" > /dev/null
```

Now inspect the current deployment with its recorded expected values, stop it, and snapshot `/data`.
The snapshot is deliberately taken after the state readback, so its retained manifest contains the
same persisted control state that the candidate and rollback checks compare:

```bash
CURRENT_JSON="$(uv run --locked python scripts/synthkit-deploy.py inspect-running \
  --container "$CONTAINER_ID" --expected-reference "$CURRENT_REF" \
  --expected-version "$CURRENT_VERSION" --expected-revision "$CURRENT_REVISION")"
docker compose stop synthkit
SNAPSHOT_JSON="$(uv run --locked python scripts/synthkit-deploy.py snapshot-state \
  --state-dir "$STATE_DIR" --records-dir "$RECORDS_DIR" --checkout-root "$CHECKOUT" \
  --name before-upgrade --container "$CONTAINER_ID")"
SNAPSHOT_MANIFEST_SHA="$(jq -r .manifest_sha256 <<<"$SNAPSHOT_JSON")"
```

Write the private deployment record from the closed identity report and snapshot manifest. The
directory is created mode `0700`; records, manifests, and stored files are mode `0600`. The helper
rejects links, devices, sockets, FIFOs, and records inside the checkout.

```bash
uv run --locked python scripts/synthkit-deploy.py write-record \
  --records-dir "$RECORDS_DIR" --checkout-root "$CHECKOUT" --name known-good \
  --field "configured_ref=$(jq -r .configured_ref <<<"$CURRENT_JSON")" \
  --field "index_digest=$(jq -r .index_digest <<<"$CURRENT_JSON")" \
  --field "platform_manifest_digest=$(jq -r .platform_manifest_digest <<<"$CURRENT_JSON")" \
  --field "oci_config_digest=$(jq -r .oci_config_digest <<<"$CURRENT_JSON")" \
  --field "running_image_id=$(jq -r .running_image_id <<<"$CURRENT_JSON")" \
  --field "version=$(jq -r .version <<<"$CURRENT_JSON")" \
  --field "revision=$(jq -r .revision <<<"$CURRENT_JSON")" \
  --field "state_manifest_sha256=$(jq -r .manifest_sha256 <<<"$SNAPSHOT_JSON")"
```

Change only `SYNTHKIT_IMAGE_REF` with compare-and-swap, retaining the returned new `.env` hash for
rollback. A concurrent byte, inode, ownership, or mode change aborts rather than restoring unrelated
content:

```bash
ENV_SHA="$(uv run --locked python -c 'import hashlib, pathlib; print(hashlib.sha256(pathlib.Path(".env").read_bytes()).hexdigest())')"
SELECTOR_JSON="$(uv run --locked python scripts/synthkit-deploy.py set-image \
  --env-file .env --expected-sha256 "$ENV_SHA" --reference "$CANDIDATE_REF")"
ROLLBACK_ENV_SHA="$(jq -r .sha256 <<<"$SELECTOR_JSON")"
docker compose up -d --wait --force-recreate synthkit
CANDIDATE_JSON="$(uv run --locked python scripts/synthkit-deploy.py inspect-running \
  --container "$(docker compose ps -q synthkit)" --expected-reference "$CANDIDATE_REF" \
  --expected-version "$CANDIDATE_VERSION" --expected-revision "$CANDIDATE_REVISION")"
```

Finally require public readiness, writable persisted state, authenticated status, and every signal
declared by the selected blueprints after its emission interval plus delivery deadline. Preserve
`ROLLBACK_ENV_SHA`, the exact record hash, and snapshot manifest hash outside shell history or a
public issue. A legacy image without `-version` cannot produce a fully bound record; document that
gap and first upgrade to a versioned known-good target before treating rollback as proven.

Read back the same selected blueprint and persisted control state after the candidate restart. The
byte-for-byte control-state comparison proves that the `/data` snapshot survived; the schema check
proves the selected bundled blueprint was loaded again.

```bash
curl -fsS -u control http://127.0.0.1:8088/control/schema \
  > "$RECORDS_DIR/schema-after-upgrade.json"
jq -e '.blueprints | index("otlp-native")' \
  "$RECORDS_DIR/schema-after-upgrade.json" > /dev/null
jq -S '.blueprints' "$RECORDS_DIR/schema-before-upgrade.json" \
  | cmp - <(jq -S '.blueprints' "$RECORDS_DIR/schema-after-upgrade.json")
curl -fsS -u control http://127.0.0.1:8088/control/state \
  | jq -S . > "$RECORDS_DIR/control-state-after-upgrade.json"
jq -S . "$RECORDS_DIR/control-state-before-upgrade.json" \
  | cmp - "$RECORDS_DIR/control-state-after-upgrade.json"
```

For a live deployment, use `gcx` 1.2.0+ and an explicitly selected customer-stack context to
observe the intentional counter reset. `resets()` should identify the restart; use `rate()` or
`increase()` for operational interpretation, never the raw post-restart counter value as a spike:

```bash
gcx --context <customer-stack> metrics query \
  'resets(http_server_request_duration_seconds_count{service_name="otlp-api-enriched"}[10m])'
gcx --context <customer-stack> metrics query \
  'sum(rate(http_server_request_duration_seconds_count{service_name="otlp-api-enriched"}[5m]))'
```

## Rollback

Stop the candidate, snapshot its quiesced state, and write its exact identity record before any
restore. This preserves both sides of the tested transition rather than retaining only the old
known-good target. If backward state compatibility is not explicitly proven, then restore the
retained pre-upgrade snapshot before selecting the old exact reference:

```bash
ROLLBACK_CONTAINER_ID="$(docker compose ps -q synthkit)"
docker compose stop synthkit
CANDIDATE_SNAPSHOT_JSON="$(uv run --locked python scripts/synthkit-deploy.py snapshot-state \
  --state-dir "$STATE_DIR" --records-dir "$RECORDS_DIR" --checkout-root "$CHECKOUT" \
  --name candidate-after-upgrade --container "$ROLLBACK_CONTAINER_ID")"
uv run --locked python scripts/synthkit-deploy.py write-record \
  --records-dir "$RECORDS_DIR" --checkout-root "$CHECKOUT" --name candidate \
  --field "configured_ref=$(jq -r .configured_ref <<<"$CANDIDATE_JSON")" \
  --field "index_digest=$(jq -r .index_digest <<<"$CANDIDATE_JSON")" \
  --field "platform_manifest_digest=$(jq -r .platform_manifest_digest <<<"$CANDIDATE_JSON")" \
  --field "oci_config_digest=$(jq -r .oci_config_digest <<<"$CANDIDATE_JSON")" \
  --field "running_image_id=$(jq -r .running_image_id <<<"$CANDIDATE_JSON")" \
  --field "version=$(jq -r .version <<<"$CANDIDATE_JSON")" \
  --field "revision=$(jq -r .revision <<<"$CANDIDATE_JSON")" \
  --field "state_manifest_sha256=$(jq -r .manifest_sha256 <<<"$CANDIDATE_SNAPSHOT_JSON")"
uv run --locked python scripts/synthkit-deploy.py restore-state \
  --state-dir "$STATE_DIR" --expected-root "$DEPLOYMENT_ROOT" \
  --records-dir "$RECORDS_DIR" --name before-upgrade \
  --expected-manifest-sha256 "$SNAPSHOT_MANIFEST_SHA" --container "$ROLLBACK_CONTAINER_ID"
uv run --locked python scripts/synthkit-deploy.py set-image \
  --env-file .env --expected-sha256 "$ROLLBACK_ENV_SHA" --reference "$CURRENT_REF"
docker compose up -d --wait --force-recreate synthkit
uv run --locked python scripts/synthkit-deploy.py inspect-running \
  --container "$(docker compose ps -q synthkit)" --expected-reference "$CURRENT_REF" \
  --expected-version "$CURRENT_VERSION" --expected-revision "$CURRENT_REVISION"
```

Repeat the schema, state, and reset-aware counter checks above after rollback. The control snapshot
must still match the record captured before the upgrade, and the verified output of
`inspect-running` must report rc.37 with revision `0683180cc71e3aa2cbea3a8bfcf42a9ec85ae30b` for
the published transition documented here.

The restore retains the candidate state beside the live tree as an exact
`.control-state-data.displaced-*` directory. Re-run the same readiness, writability, authenticated
status, and declared-signal checks after rollback. Do not automatically remove snapshots, records,
or displaced state.

Restoring uid/gid metadata can require elevated host privileges. If the helper returns
`restore_requires_elevated_privileges`, revalidate every exact path and rerun only the
`restore-state` command. Use absolute paths to a root-controlled copy of the helper and a
root-owned Python 3.15 installation outside any checkout or virtual environment. Do not invoke the script's shebang,
reuse the caller's environment, or run the entire upgrade workflow as root.

```bash
sudo -- /absolute/path/to/root-owned/python3.15 -I /absolute/path/to/trusted/synthkit/scripts/synthkit-deploy.py restore-state \
  --state-dir "$STATE_DIR" --expected-root "$DEPLOYMENT_ROOT" \
  --records-dir "$RECORDS_DIR" --name before-upgrade \
  --expected-manifest-sha256 "$SNAPSHOT_MANIFEST_SHA" --container "$ROLLBACK_CONTAINER_ID"
```

After the rollback window, review each exact artifact path and account for backups or encrypted
storage before removal. Arm only one validated target, pause for operator confirmation, then remove
that exact path; never use a wildcard or a broad recursive target:

```bash
REMOVE_TARGET="/absolute/private/path/synthkit-deployment-records/before-upgrade"
test -d "$REMOVE_TARGET" && test ! -L "$REMOVE_TARGET" || exit 1
find "$REMOVE_TARGET" -xdev -print
read -r -p "Remove exactly this retained artifact? [y/N] " answer
[ "$answer" = y ] && rm -r -- "$REMOVE_TARGET"
```

Repeat separately for the exact displaced-state path only after validating it remains beneath the
expected deployment root. Secure erase is storage-dependent; deletion on copy-on-write, SSD, or
backed-up filesystems may not erase every historical block.

---

## Counter resets and rate windows

Container restart = counter reset = a clean `rate()` window in Grafana. This is intentional. No counter-state volume exists or should — synthetic counters restart from zero on each run, which produces a brief stale window in `rate()` queries after a restart but no stale-series accumulation. Plan maintenance windows accordingly or use `increase()` with a long lookback.

---

## See also

- [kubernetes.md](kubernetes.md) — the Helm chart: credential groups, exposure gate, state claim
- [configuration.md](configuration.md) — all environment variables
- [RUNBOOK.md](RUNBOOK.md) — credentials → telemetry end-to-end walkthrough
- [control-plane.md](control-plane.md) — operator UI and HTTP API
