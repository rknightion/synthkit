---
title: Quick Start
description: Run one synthetic telemetry demo with Git and Docker, then verify fresh metrics, logs and traces in Grafana.
---

# Quick Start

For a single-container Agent Observability demo, [run the Grot coding pilot](#grot-international-coding-pilot).
The pilot needs Docker, a browser and two sets of ingest credentials.
To follow a browser request through the backend and five agents,
[add the match desk](#grot-international-match-desk) to the same container.
Both blueprints come with the image. No checkout, real agents or inference calls are required.

Run the bundled `otlp-native` example without building synthkit. You need Git, a running Docker
Engine with Docker Compose, a shell and a browser. The supported baseline is Docker Engine 24+
and Compose 2.24.4+. Go, Node.js, `just`, `gcx` and an AI assistant are optional.
The commands below use a POSIX-style shell on Linux or macOS.

Start with an offline preview, then connect your Grafana Cloud stack. This walkthrough is the
complete first-run path; [Installation](installation.md) covers optional source builds and
[Deployment](deployment.md) covers standing deployments.

For a prepared native-app tour using the shipped HTTP and MySQL examples, the repository's
[stock demo folder](https://github.com/rknightion/synthkit/tree/main/quickstart) includes its own
example configuration and presenter walkthrough. Its Compose file reuses the deployment below
with a separate local configuration and state directory.

Use a fresh, unused configuration and state directory for this walkthrough. If a running or
stopped deployment already owns the configuration or persisted state, preserve both and follow
[Reproducible upgrade](deployment.md#reproducible-upgrade) instead.

## 1. Clone and create local configuration

```bash
git clone https://github.com/rknightion/synthkit.git
cd synthkit
docker --version
docker compose version
docker info
```

Docker must be running and reachable from this shell. Create the ignored configuration file
without overwriting an existing file or following a symlink:

```bash
if [ -L .env ] || { [ -e .env ] && [ ! -f .env ]; }; then
  echo "refusing symlink or non-file .env" >&2
  exit 1
fi
if [ ! -e .env ]; then
  if ! (umask 077; set -C; cat .env.example > .env); then
    echo "could not create .env without overwriting another file" >&2
    exit 1
  fi
else
  echo "Keeping existing .env; review it before continuing."
fi
chmod 600 .env
```

Open `.env` in a local text editor and set these existing entries. Use the current
`SYNTHKIT_IMAGE_REF` from `.env.example` only for this unused first-run configuration; its release
identity is recorded in [Container image](deployment.md#container-image). Do not change an existing
deployment's image selector here, even if its emitter is stopped. Its
[upgrade procedure](deployment.md#reproducible-upgrade) preserves configuration and state with a
snapshot and a checked selector change. Updating the checkout does not rewrite an ignored `.env`.

```dotenv
BLUEPRINT_NAMES=otlp-native
DRY_RUN=true
SELFOBS_ENABLED=false
SYNTHKIT_BIND=127.0.0.1
```

`BLUEPRINT_NAMES` selects exact runtime names. Empty means setup mode with no synthetic
blueprints loaded; comma-separated names select several; `*` explicitly selects the available
catalogue. Use the exact example name above for this first run.

`DRY_RUN=true` prevents synthetic delivery. `SELFOBS_ENABLED=false` separately disables telemetry
about the synthkit process itself; that path has its own credentials and otherwise operates
independently of dry-run. Leave the optional Synthetic Monitoring, Fleet Management, Git-source,
Faro and profiling credentials empty for this example. Put comments on their own lines in `.env`.

The Compose deployment binds port 8088 to loopback. Keep that default for this walkthrough.
When `CONTROL_TOKEN` is set, the browser asks for username `control` and that token as its password.

## 2. Prepare private storage and preview offline

Run this one-shot preview before starting the continuous emitter. It shares the mounted state
directory and writes probe, boot and blueprint-source metadata even though telemetry delivery is
offline. Do not run another `-once -dump` alongside an active emitter; inspect the running
console or [current inventory](http://127.0.0.1:8088/control/inventory) instead.

The container runs as uid 65532. Its mounted state directory must be writable by that uid and
private. This pinned helper prepares the directory using Docker; no host-side Node installation
or `sudo` is needed:

```bash
state_dir="$PWD/control-state-data"
if [ -L "$state_dir" ] || { [ -e "$state_dir" ] && [ ! -d "$state_dir" ]; }; then
  echo "refusing non-directory or symlink state path: $state_dir" >&2
  exit 1
fi
(umask 077; mkdir -p "$state_dir")
docker run --rm --volume "$state_dir:/data" --entrypoint /bin/sh \
  node:24-alpine@sha256:d32cdf619f63fe0471182d08996dd516c6275bb5fd31ae06e55a570bd9e1ad43 \
  -ceu 'chown 65532:65532 /data; chmod 0700 /data'

docker compose config --quiet
docker compose pull synthkit
BLUEPRINT_NAMES=otlp-native docker compose run --rm --no-deps \
  -e DRY_RUN=true -e SELFOBS_ENABLED=false synthkit -once -dump
```

Pulling the images needs network access. The final command derives the selected blueprint's
inventory offline and sends no synthetic or process telemetry. `-once` performs one cycle and
exits; `-dump` prints emitted metric names and labels alongside dry-run summaries. Expect
`selected blueprints: 1 [otlp-native]` and both `otlp-api-enriched` and `otlp-api-naked` in the
output. An unknown blueprint name stops startup and lists the available names.

The published image contains its own bundled blueprints and operator UI. Editing a YAML file in
the checkout does not change the image's `/app/blueprints`. For custom YAML, use the operator UI's
upload or Git-source flow described in [Custom Blueprints](custom-blueprints.md), including its
effective namespaced identity and apply/restart rules. Compose does not automatically mount the
checkout's blueprint directory.

The starter contains the `otlp-api-enriched` and `otlp-api-naked` HTTP services plus Kubernetes
telemetry. With this walkthrough's settings, optional integration rows in preflight are
intentionally disabled rather than missing required credentials. The starter has no named
incident scenarios; choose a supported scenario-bearing example later when rehearsing failure
injection.

You can stop here if you only want to inspect the generated signals.

## 3. Connect your Grafana Cloud stack

In your Grafana Cloud account, find the stack's metrics, logs and OpenTelemetry connection
settings. Create a Cloud Access Policy token with `metrics:write`, `logs:write` and `traces:write`
for that stack. The [credential guide](credentials.md#finding-the-three-required-numeric-identifiers)
explains where the three usernames come from; they are different identifiers.

Edit the existing entries in `.env`, keeping `DRY_RUN=true` until preflight succeeds:

```dotenv
GC_TOKEN=<your-stack-scoped-write-token>
GC_PROM_RW=<Prometheus-remote-write-URL>
GC_PROM_USER=<metrics-instance-id>
GC_OTLP_ENDPOINT=<OTLP-gateway-base-URL-ending-in-/otlp>
GC_OTLP_USER=<stack-id>
GC_LOKI=<Loki-push-URL>
GC_LOKI_USER=<logs-instance-id>
BLUEPRINT_NAMES=otlp-native
DRY_RUN=true
SELFOBS_ENABLED=false
```

Replace the placeholders with the values for your destination. Keep the token in `.env`, not in
a shell command, blueprint or shared screenshot. Keep the three endpoint/user pairs together.

Run the image's connection preflight:

```bash
BLUEPRINT_NAMES=otlp-native docker compose run --rm --no-deps \
  -e SELFOBS_ENABLED=false synthkit -preflight
```

Preflight makes authenticated network calls, including empty protocol requests. It does not
start the synthetic emit loop. Continue only when every required destination reports ready.
If it fails, check the endpoint, its matching username and the token's scope before starting live.

## 4. Start live delivery

In the same `.env`, change `DRY_RUN=true` to `DRY_RUN=false`. Keep
`BLUEPRINT_NAMES=otlp-native` and `SELFOBS_ENABLED=false`, then run:

```bash
BLUEPRINT_NAMES=otlp-native docker compose up -d --wait --wait-timeout 180 synthkit
docker compose ps
```

Open [the operator UI](http://127.0.0.1:8088/control/ui) in your browser. It should show the
selected blueprint and live delivery rather than dry-run. The sink strip reports local push
results; inspect any error detail before checking Grafana.

Use its X-ray view or `GET /control/inventory` for the active process's current inventory.

Open [readiness](http://127.0.0.1:8088/control/readiness) in another browser tab. For this selected
live run, check `ready: true`, `setup_required: false`, `live_ready: true` and
`persisted_state.writable: true`. Healthy setup mode with zero loaded blueprints is a different
result and does not establish live delivery.

The master clock defaults to five seconds, but the selected construct/workload metrics collect
at one-minute intervals. Allow a full collection interval plus queue delivery time before judging
initial readiness, and leave the demo running for about five minutes before assessing five-minute
rate or quantile graphs. Trace search can lag ingestion too. Do not raise blueprint rates to make
data appear sooner.

If startup does not become healthy, inspect its recent diagnostic output:

```bash
docker compose logs --tail 100 synthkit
```

## 5. Read back fresh data in Grafana

Open Grafana Explore in your destination stack and select a recent time range covering this run.
Local readiness proves accepted pushes, not backend readback. Confirm fresh sample timestamps,
log timestamps and trace start times after this run started.

In the stack's Prometheus datasource, query:

```promql
http_server_request_duration_seconds_count{service_name="otlp-api-enriched"}
```

Expect non-empty cumulative counts. The native OTLP duration histogram is projected into classic
`_bucket`, `_sum` and `_count` series by the documented receiver. Its active-request instrument
is a gauge:

```promql
http_server_active_requests{service_name="otlp-api-enriched"}
```

The enriched resource's identity is visible separately:

```promql
target_info{service_name="otlp-api-enriched",k8s_cluster_name="otlp-native-prod-euw1"}
```

In the stack's Loki datasource, query:

```logql
{source="app",service_name="otlp-api-enriched",cluster="otlp-native-prod-euw1"}
```

In its Tempo datasource, use TraceQL:

```traceql
{ resource.service.name = "otlp-api-enriched" }
```

Open a returned trace and check its HTTP root span. Repeat the service-name checks for
`otlp-api-naked` to compare its SDK-only resource shape. The naked service has no Kubernetes
resource attributes, so do not require the enriched `target_info` selector to match it.

Missing data remains unverified. Keep emission active while checking the selected blueprint,
datasource, query time range, destination credentials and delivery diagnostics. A successful
preflight, green sink strip or empty successful query alone is not proof that every signal arrived.

To pause the demo while keeping its local configuration and staged blueprints:

```bash
docker compose stop synthkit
```

<a id="step-1-build"></a>

## Grot International coding pilot

Use a dedicated Grafana Cloud stack with Agent Observability enabled.
Ten fictional developers use eleven client names. Two extra Cursor profiles
send fictional content so you can compare capture policies. The other
entries use `metadata_only`. Keep real rules and live judges off this fleet.
Check your stack's ingestion and retention settings before starting.

### Start one container

Create a private file called `grot.env` outside any checkout. Use a text editor,
restrict access to the current user and replace all six values. Keep tokens out
of command arguments, shell history and screenshots.

```dotenv
GC_OTLP_ENDPOINT=https://your-otlp-gateway.example/otlp
GC_OTLP_USER=your-numeric-stack-id
GC_TOKEN=your-otlp-write-token
GC_SIGIL_ENDPOINT=https://your-generation-ingest.example
GC_SIGIL_TENANT_ID=your-numeric-stack-id
GC_SIGIL_TOKEN=your-generation-write-token
```

Copy the OTLP gateway and stack ID from your stack's connection details. The
OTLP token needs metrics, logs and traces write access. Use the Agent Observability
setup page for the generation endpoint, tenant and token. Use the HTTPS origin
without a path or trailing slash. Both IDs must match. No direct Loki or remote
write endpoint is needed. Use a trusted laptop and keep the unauthenticated
control port on loopback.

Both commands use the [published Linux image](https://github.com/rknightion/synthkit/actions/runs/49327316419)
for amd64 and arm64, pinned to the index built from commit `fac6202c742d52f2bfe71d0be49a8f7040bca39b`.
In a terminal in the private folder, run the following command. Keep it open.

```bash
docker run --rm -i --name grot-coding \
  --tmpfs /data:uid=65532,gid=65532,mode=0700 \
  -p 127.0.0.1:8088:8088 \
  -e JSON_HTTP_ADDR=:8088 -e SYNTHKIT_BIND=127.0.0.1 \
  -e CONFIG_SNAPSHOT_PATH=/data/control.json -e BLUEPRINT_DATA_DIR=/data/blueprints \
  -e BLUEPRINT_NAMES=grot-coding -e DRY_RUN=false -e SELFOBS_ENABLED=false \
  ghcr.io/rknightion/synthkit@sha256:f162ba44ddfaf7ad30c3d8165ecce39ca5c0ed7c9ad4c85a43132ebb46bb02d2 -agent-otlp -env /dev/stdin < grot.env
```

**Stop traffic** from a second terminal with `docker stop grot-coding`.
The container and temporary control state disappear. The private file and data
already sent to Grafana remain. Remove the file when you no longer need it.

### Verify fresh data

Note the start time. Open [the local console](http://127.0.0.1:8088/control/ui)
and [delivery status](http://127.0.0.1:8088/control/status). Look for successful
pushes on `otlp`, `otlpmetrics`, `otlplogs` and `sigil`. Sessions arrive at
different times and can be sparse outside London working hours. Allow several
minutes. The first tick can be empty. Readiness can return HTTP 503 until
the first terminal session produces logs.

Check the destination stack in a signed-in browser. Set the time range to start
at launch and refresh. Require results newer than launch for all four checks.
If one stays empty, check the relevant sink status, permissions and time range
before presenting. A successful push alone does not prove delivery.

1. In Explore with Prometheus, run
   `sum by (gen_ai_agent_name) (gen_ai_client_operation_duration_seconds_count{k8s_cluster_name="grot-pilot"})`.
   Look for more agents as sessions arrive. Check `claude_code_session_count_total`
   for a native client counter.
2. In Explore with Loki, run
   `{service_name=~"claude-code|codex"} |~ "claude_code.tool_result|codex.sse_event|codex.tool_result"`.
   Open a tool event. Claude Code masks project Model Context Protocol (MCP) tool names as `mcp_tool`.
3. In Explore with Tempo, run `{ resource.k8s.cluster.name = "grot-pilot" }`.
   Open a model call and note its trace ID.
4. In Agent Observability, open Conversations. Check the pilot user, repo, branch
   and team on a recent generation. Follow its trace link and confirm the same
   call in Tempo. Open Performance and filter by agent. Compare `cursor`,
   `cursor-no-tool-content` and `cursor-full` using the
   [capture table](workloads.md#compare-coding-agent-capture). Inspect the
   capture mode in generation metadata as well as the trace. A stack may
   omit tool arguments and results from returned spans even in full mode.

The pilot dashboard also shows output by branch and [skill loads](workloads.md#native-coding-client-signals). Look for
`code-review` under Claude Code, OpenCode and Pi. For Antigravity, look for
`agy` in Conversations. The Coding Agents filter excludes that name.
Compare `grok-build` and `cursor` in Performance. They represent the
default and override names of the same editor hook.
The pilot covers ten of the eleven launcher names in the pinned coding
filter. The pinned SDK has no verified `oh-my-pi` adapter. The `pi`
profile represents Pi alone.

In **Coding Agents**, select `pilot-01`. Break down activity by repository
to see the same developer use Cursor on checkout and Claude Code on the
basket. Look for the three [MCP readers](workloads.md#filter-the-coding-pilot)
over several sessions. In **Conversations**, follow a `claude-code/explore`
summary back to the parent Claude Code generation.

The fictional repositories populate activity by user, repository and branch.
**Outcomes** needs a GitHub data source, access to a real `owner/name`
repository and pull requests that match the branch. The pilot leaves this
view empty for Grot. See [coding pilot filters](workloads.md#filter-the-coding-pilot).

The pilot assumes one in 25 Claude Code tool calls fails. In Prometheus,
check which tools failed. These counts exclude blocked guard proposals.

```promql
sum by (gen_ai_tool_name) (
  gen_ai_client_operation_duration_seconds_count{
    k8s_cluster_name="grot-pilot", gen_ai_agent_name="claude-code",
    gen_ai_operation_name="execute_tool", error_type="tool_execution_error"
  }
)
```

### Run the incident and explain spend

In the local console, activate **Terminal provider errors**. The same effect
is scheduled daily at 14:20 Europe/London for 15 minutes. Around one in four
terminal calls now fails. Compare Claude Code and Codex to the editor fleet.
Find a failed generation and its error trace. Ask which team and repository are
affected. Stop the manual scenario in the console. The scheduled window can
still be active. Historical errors remain visible until the query window moves on.

Download the raw [pilot dashboard](https://github.com/rknightion/synthkit/blob/fac6202c742d52f2bfe71d0be49a8f7040bca39b/dashboards/showcase/coding/grot-coding.json)
and import it in Grafana. It expects the standard `grafanacloud-prom` and `grafanacloud-logs`
datasource UIDs. Adjust both panel and target references if yours differ.
Allow at least two samples and another session for changes in cumulative counters.
The [alert rules](https://github.com/rknightion/synthkit/blob/fac6202c742d52f2bfe71d0be49a8f7040bca39b/dashboards/showcase/coding/pilot.rules.yaml)
give two example PromQL conditions to use in Grafana Alerting. One detects
provider errors and one checks an example USD 25 terminal budget over 15 minutes.
They are optional and the container installs neither alerts nor dashboards.

Spend comes from backend pricing of recorded usage. Unpriced models can be absent.
Kiro CLI has no reported token usage. Check model coverage if spend is empty.
Do not sum the Claude Code client estimate with backend charges. Spend groups
by agent name, and native client panels include other producers on the stack.
The pilot uses team and repository tags for the separate usage panels.

## Grot International match desk

Follow a reader from Frontend Observability to Application Observability.
This companion adapts the [Touchline Times walkthrough](https://github.com/rknightion/grafana-cloud-agento11y-demo/blob/b36f0ea56710a6cdbfd9197090f83959c98e5f51/docs/demo-runbook.md)
to 16 fictional reader questions. Follow the same request through the browser,
site API, Redis lookup, orchestrator and four specialists. The container
simulates the entire journey. It runs no website, cache, model or real agent.
The five agents share a conversation on the reader trace. Four questions
include a bulletin lookup that adds a sixth model call. The coding pilot
has its own developer sessions.

The [match desk blueprint](https://github.com/rknightion/synthkit/blob/fac6202c742d52f2bfe71d0be49a8f7040bca39b/blueprints/grot-matchdesk.yaml)
sets `recorded_chats.capture_mode: full` to show fictional instructions,
questions, tool exchanges and answers.
For a permanent opt-out, save the linked file as `grot-matchdesk.yaml` in
your private folder. Set `capture_mode: metadata_only` under `recorded_chats`.
Insert this line before the image reference in the combined command.

```bash
  --mount "type=bind,src=$PWD/grot-matchdesk.yaml,dst=/app/blueprints/grot-matchdesk.yaml,readonly" \
```

Omitting the field also selects metadata only. For a running demo, choose **Global
controls > Recorded app chats > Metadata only**. This hides messages on future
app batches. It cannot retract queued or stored content. Clear the switch to
restore each blueprint's setting. The example uses a temporary control store,
so a new container starts from its blueprint.

### Add the match desk to the pilot

Stop the coding container first. Keep its six settings in the private file.
Add the [Remote Write and Loki settings](credentials.md) for the same stack
(`GC_PROM_RW`, `GC_PROM_USER`, `GC_LOKI`, `GC_LOKI_USER`). Use the database
tenant IDs for these two destinations. Check that `GC_TOKEN` can write metrics,
logs and traces. Enable Application Observability on the stack.

Register a dedicated Frontend Observability app called `grot-site-web`.
Split its collector URL at the last slash. Put the part ending in `/collect`
in `GC_FARO_COLLECTOR` and the final segment in `GC_FARO_APP_KEY`.
Keep both private. Without the pair, browser delivery is disabled.

To run [demo setup](control-plane.md#check-and-configure-a-grot-demo-stack),
add `CONTROL_TOKEN`, `GC_DEMO_GRAFANA_URL` and `GC_DEMO_GRAFANA_TOKEN` to
the same private file. Use a separate Grafana service account for the
destination stack. Anyone with the control password can request setup
actions with its permissions. Omit these settings for a delivery-only demo.

From the private folder, start both blueprints. Use normal delivery mode
because the coding-only switch excludes Faro, Remote Write and direct Loki.

```bash
docker run --rm -i --name grot-matchdesk \
  --tmpfs /data:uid=65532,gid=65532,mode=0700 \
  -p 127.0.0.1:8088:8088 \
  -e JSON_HTTP_ADDR=:8088 -e SYNTHKIT_BIND=127.0.0.1 \
  -e CONFIG_SNAPSHOT_PATH=/data/control.json -e BLUEPRINT_DATA_DIR=/data/blueprints \
  -e BLUEPRINT_NAMES=grot-coding,grot-matchdesk -e DRY_RUN=false -e SELFOBS_ENABLED=false \
  ghcr.io/rknightion/synthkit@sha256:f162ba44ddfaf7ad30c3d8165ecce39ca5c0ed7c9ad4c85a43132ebb46bb02d2 -env /dev/stdin < grot.env
```

### Check the stack and try a guard

If you enabled setup, sign in to the [local console](http://127.0.0.1:8088/control/ui)
as `control` with your control password. Open **Global controls > Grot demo
setup** and choose **Check demo setup**. Allow a few minutes for the first
browser events, generations and metrics, then check again.

1. Prefer Cloud span metrics and service graphs. Review the proposed changes
   before confirming any update. It affects the entire stack and can increase
   ingestion costs. Leave local generation off when Cloud produces these metrics.
2. Once Knowledge Graph is onboarded, use **Apply mapping** if the Grot
   mapping is missing. Allow time for the graph to refresh.
3. Use **Create guard** if needed, then **Exercise guard**. Cloud should allow
   Read and deny Edit for `grot-guard-demo`. No tool runs. In Agent Observability,
   open the guard's denied decisions for the last 24 hours.
   To demonstrate [ticket redaction](control-plane.md#test-ticket-redaction),
   confirm the separate scoped rule and send one ticket probe. In **Guards**,
   check the redaction count for `grot_redaction_demo`.
4. For an unattended demo, choose **Start guard schedule**. The first pair
   runs after ten minutes. [Stop the schedule](control-plane.md#keep-guard-decisions-visible)
   when you finish. Closing the browser leaves it running.
5. For a deterministic quality check, choose **Review evaluation setup**,
   then **Create evaluation**. Keep fictional content enabled. Wait for
   new answers, then check the [reader card results](control-plane.md#check-answer-length).
   Cloud checks the 220-character limit without calling a model. Compare
   [the two orchestrator versions](workloads.md#compare-match-desk-answers)
   in **Quality**. One favours longer explanations and the other fits
   answers to the reader card.
6. To demonstrate [reader feedback](control-plane.md#send-fictional-reader-feedback),
   check again after two full-content turns. Choose **Review reader feedback**
   and confirm **Send feedback**. In Conversations, find the two recent
   match desk answers with opposite ratings. This action is optional and
   never runs on a schedule.

The rules, evaluator, ratings, mapping and Cloud settings persist after shutdown.

For a separate [two-case experiment](agent-observability-provisioning.md#try-the-grot-reader-card-experiment)
you can compare the length check, a JSON schema, placeholder detection
and an LLM judge. This optional command sends its own fictional text and
requests real Cloud inference. Skip it for a metadata-only or model-free demo.
For unattended comparisons, [enable the daily schedule](agent-observability-provisioning.md#schedule-one-comparison-a-day)
in the experiment command. Keep the Cloud experiment for the day to preserve
the limit of two scheduled judge requests per tenant.

### Compare a human review with the length check

With full fictional content enabled, use [Prepare human review](control-plane.md#prepare-human-review)
in Grot demo setup to create a collection with two reader conversations
and one question. Open **Human review** in Agent Observability and choose
**Grot match desk review**. Read each answer and compare your judgement
with the automatic length check. The collection, question and any reviews
you submit persist in Grafana. Synthkit leaves both reviews for you.

### Follow a reader question

1. In the [local console](http://127.0.0.1:8088/control/ui), check that both
   blueprints loaded. Allow a few minutes for fresh sessions and metric samples.
2. In Frontend Observability open the app's latest session. Find the fetch for
   `POST /api/picks`. The earlier page views have no backend trace. Follow the
   fetch trace ID in Tempo through `grot-site-api`, the cache call and
   `grot-orchestrator` at `POST /v1/ask`. Look for four `POST /v1/agent`
   server spans and the Sonnet and Haiku client spans.
3. In Application Observability filter to namespace `grot`. Service discovery
   and the map depend on span metrics and service graphs. On a cold start
   the first browser events can arrive several minutes before the Cloud
   metrics. Check the processor settings before enabling local generation
   to avoid duplicate series. If neither processor is available from the
   stack, use **Global controls > Span-metrics emission**
   to enable local generation for `grot-matchdesk` only. Allow another
   minute for the next metrics cycle.
4. In Agent Observability, open **Conversations** and filter by
   `grot-orchestrator`. Match the trace ID from the fetch. Compare the five
   agents, their usage and replies. Check the message bodies here even if
   Tempo shows only the record marker. In a six-call conversation, open
   `grot-news` and match the `lookup_match_bulletin` tool call ID to the
   result on the next turn. In Tempo the execution span has the same
   `gen_ai.tool.call.id`.
5. In Knowledge Graph, check the `grot` namespace in `production`. With
   Knowledge Graph onboarded and service calls mapped, look for
   `grot-site-api` calling `grot-orchestrator` and the orchestrator calling
   `grot-news`, `grot-odds`, `grot-compliance` and `grot-editorial`. The
   `grot-site-web` Frontend entity calls `grot-site-api`. Use its fetch
   trace to check the browser join. To check the six directed relationships
   while the graph refreshes, run this query in Explore with Prometheus.

   ```promql
   sum by (service, dst_service) (
     asserts:relation:calls{namespace="grot",dst_namespace="grot",asserts_env="production"}
   ) > 0
   ```

6. In the console's Scenarios view activate `slow_browser`. Compare browser
   vitals with the site API's HTTP duration. Clear it, then activate
   `picks_outage`. Look for browser exceptions and failed requests. In Loki
   Explore use `{service_name="grot-site-api",level="error"}` and open a
   returned `trace_id` in Tempo. Check the failing service on the trace.
7. Clear the outage and check for fresh successful requests. In Prometheus
   Explore compare request rates by service and status over the same period.

```promql
sum by (service_name, http_response_status_code) (
  rate(http_server_request_duration_seconds_count{blueprint="grot-matchdesk"}[5m])
)
```

Stop both streams with `docker stop grot-matchdesk`. The registered app and
previously ingested data remain on the stack.

## Optional source builds

To change the generator or its bundled blueprints, follow the source-build path in
[Installation](installation.md). It builds the frontend before the Go binary so the operator UI
is embedded. The published-image walkthrough above needs neither build toolchain.

## Next steps

- [Dashboard tools](tools.md#synthkit-dash-grafana-dashboard-generator) covers optional offline
  exports using the current stable image's bundled generator. Grafana Explore is enough to
  verify this first run.
- [Custom Blueprints](custom-blueprints.md) covers UI uploads, Git sources and runtime selection.
- [Control Plane](control-plane.md) covers the operator UI, scaling and incident controls.
- [Deployment](deployment.md) covers persistent hosts, image identity and network exposure.
- [Verification runbook](RUNBOOK.md) adds deeper optional CLI checks.
- [Contributing](contributing.md) covers source builds and repository changes.
