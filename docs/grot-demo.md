---
description: Run the fictional Grot International coding pilot and match desk in one container and check the data in Grafana.
kind: guide
reader: operator
---

# Grot International demo

This page runs two fictional demos from the published image: a coding-agent
pilot, and a match desk you can add to the same container. To check and
configure the destination stack from the console, see
[Grot demo stack setup](grot-demo-setup.md).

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

To run [demo setup](grot-demo-setup.md#check-and-configure-a-grot-demo-stack),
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
   To demonstrate [ticket redaction](grot-demo-setup.md#test-ticket-redaction),
   confirm the separate scoped rule and send one ticket probe. In **Guards**,
   check the redaction count for `grot_redaction_demo`.
4. For an unattended demo, choose **Start guard schedule**. The first pair
   runs after ten minutes. [Stop the schedule](grot-demo-setup.md#keep-guard-decisions-visible)
   when you finish. Closing the browser leaves it running.
5. For a deterministic quality check, choose **Review evaluation setup**,
   then **Create evaluation**. Keep fictional content enabled. Wait for
   new answers, then check the [reader card results](grot-demo-setup.md#check-answer-length).
   Cloud checks the 220-character limit without calling a model. Compare
   [the two orchestrator versions](workloads.md#compare-match-desk-answers)
   in **Quality**. One favours longer explanations and the other fits
   answers to the reader card.
6. To demonstrate [reader feedback](grot-demo-setup.md#send-fictional-reader-feedback),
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

With full fictional content enabled, use [Prepare human review](grot-demo-setup.md#prepare-human-review)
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
