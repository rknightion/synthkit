# Grafana Agent Observability — generation ingest, traces and client metrics

`sigil` is synthkit's historical internal package/sink name. The current vendor namespace is
`agento11y`. The `ai_agent` workload has three correlated lanes: native HTTP protojson generation,
workflow-step and score ingest (A), OTLP spans (B), and SDK client metrics plus optional **legacy
synthetic** evaluation metrics (C). IDs join the lanes; IDs never become metric labels. The workload registration is
substrate-scoped: no synthetic blueprint selector is added to these lanes.

Global rules: [canonical signal rules](00-canon.md). Vocabulary and native seam types:
[`internal/sigil`](../internal/sigil); shared gen_ai vocabulary: [`internal/genai`](../internal/genai).

A restart creates fresh session, generation, trace and span IDs, even for the
same blueprint at the same tick. Stable simulation draws preserve the scenario
shape. Check new conversation timestamps after every restart.

## Claude Code delegation (2026-12-14)

With `agent_tool_summaries`, the Go launcher model pairs a synchronous
`Agent` call with the following tool result. It adds one summary generation
for the named subagent. The summary shares the conversation, references
the parent generation and has its own trace. It carries `subagent=true`
only on the generation. The `execute_tool` span belongs to the parent.
The summary covers the gap before the following turn. There is no second
provider call or child token sample. The same capture policy applies to
both generations.

[Go launcher source](https://github.com/grafana/agento11y/tree/04e91bc9655aaef9470eca450fd8556057823706/plugins/agento11y/internal/agents/claudecode)
at `04e91bc9655aaef9470eca450fd8556057823706` defines result matching,
version and timing in `mapper/mapper.go`, execution spans in `tools.go`
and independent roots in `hook.go` and `internal/emit/emit.go`.
See also `go/agento11y/client.go` and `go/agento11y/codec/codec.go`
for generation tags and empty usage. The pilot models an occasional
summary, at most one per session. Its frequency is a scenario choice.

## Native coding clients (2026-12-13)

With `otel.metrics` and `otel.coding_clients` enabled, Claude Code and Codex
project the same conversations into cumulative OTLP sums and OTLP log records.
This models selected client instruments alongside the launcher. The pilot assigns
`service.name` values `claude-code` and `codex`. Use one producer per client
on a dedicated stack. Concurrent producers with identical resources can collide.
Trace and span IDs correlate records with the generating call. No log includes
arguments, results, prompt text or a working directory.

- [Claude Code monitoring](https://code.claude.com/docs/en/monitoring-usage)
  (read 2026-12-13) supplies `claude_code.session.count` once per session,
  `claude_code.token.usage` (tokens, model and type) and `claude_code.cost.usage`
  (USD, model). Split inclusive input into fresh `input`, `cacheRead` and
  `cacheCreation`. Count `output` separately. Only direct Anthropic Sonnet 4.6
  has a client estimate. [Standard pricing](https://platform.claude.com/docs/en/about-claude/pricing)
  (read 2026-12-13) in USD per million is 3 for fresh input, 0.30 for reads,
  3.75 for five-minute writes and 15 for output. Never add this estimate to
  backend spend or emit a backend cost series.
- Claude Code emits `claude_code.tool_result` with `event.name=tool_result`,
  `session.id`, `success` and `tool_name`. A declared project file reader
  (`mcp__fs__read` in the plugin main fixtures pinned below) substitutes for
  Read in both call and result. Its log carries `mcp_server_scope=project` and
  `mcp_tool` unless `otel.tool_details` models `OTEL_LOG_TOOL_DETAILS=1`.
  This switch concerns only the Claude Code log. Capture mode governs the launcher.
  With several declared MCP readers, each session selects one from its
  shape seed. The [SDK fixture](https://github.com/grafana/agento11y/blob/04e91bc9655aaef9470eca450fd8556057823706/conformance/guards/coding-agent-packs.json)
  uses `mcp__fs__read`. The pilot also models fictional `workspace` and
  `archive` servers with the same operation. See [Claude Code MCP](https://code.claude.com/docs/en/mcp)
  and monitoring (checked 2026-12-14). Cloud `e9f098a428dc8a96bae332b525ed59dd1476e33f`
  recognises the `mcp__` prefix in `apps/plugin/src/coding-agents/aggregate.ts`.
  Its `constants.ts` defines the user, client, branch and repository breakdowns.
  They use the same bounded fictional tags across sessions.
- [Codex configuration](https://developers.openai.com/codex/config-advanced/)
  and [Codex OTel source](https://github.com/openai/codex/tree/31cc1e26364623a7c47959bfba8cd4a03337f9f5/codex-rs/otel/src)
  (`metrics/names.rs`, `metrics/client.rs`, `events/session_telemetry.rs`,
  `tool_result.rs`) supply `codex.tool.call` (tool, success) and
  `codex.tool_result` (tool_name, success, call_id). Model cumulative export.
  For `codex.sse_event` with `event.kind=response.completed`, input_token_count,
  output_token_count and tool_token_count (total) are strings. cached_token_count
  and reasoning_token_count are integers. The pilot models successful tools only.
  A provider error suppresses completion and tool events for that call.

Grafana Cloud GET queries on 2026-12-13 returned `claude_code_session_count_total`,
`claude_code_token_usage_tokens_total`, `claude_code_cost_usage_USD_total` and
`codex_tool_call_total`. The dashboard groups Loki results by `tool_name` after
selecting `service_name`. Only the backend produces `agento11y_generation_cost_usd_total`.
The pilot dashboard uses its observed `gen_ai_agent_name` label for priced models.

## Source and producer contract (2026-12-13)

Compared the October baseline below with these revisions. Source revisions describe
capabilities. The demo uses native generation ingest and separate OTLP spans.

- [Coding plugin v0.58.0](https://github.com/grafana/agento11y/tree/54ecda932a93c6f553d25c890fff4fb77e5f7fe2/plugins/agento11y)
  marks Codex input inclusive, matching Claude Code. Both mappers retain configurable
  agent names. The instrumentation scope stays independent of the configured name.
- [SDK and plugin main](https://github.com/grafana/agento11y/tree/32584d787569931eda181a9381da5016290ea1ba)
  adds an independent OTLP generation exporter. Do not send the same generation over
  both transports. The Claude Code and Codex launchers omit the built-in `cwd` tag in
  metadata-only mode. The demo never reads a local directory or sets this tag.
  Codex can carry `codex.originator` when known.
- In Go, `client.go`, `decision.go` and `contentcapture/contentcapture.go` add
  `agento11y.tool.execution.kind` on classified tool durations, tool span tags and
  conditional `process.exit.code`. Metadata spans exclude `gen_ai.skill.description`,
  `gen_ai.skill.source.uri` and `process.executable.path`. The new
  `agento11y.decision.answers`, `agento11y.decision.answer.probability` and
  `agento11y.decision.outcomes` require decision observations. Ordinary coding turns
  supply none. The existing client duration and token instruments keep their names.
- Backend **bc242d159c38cdd715e6f94bd318ef196e34106c** adds optional generation
  fields `agent_id`, `deployment_environment` and `service_name` (31 to 33).
  The evaluation ingest schema is unchanged. Ingest prices persisted usage by model
  and provider. Use the backend's `agento11y_generation_cost_usd_total` for spend.
  Its breakdowns include agent and context tier. Arbitrary pilot tags need a different
  query. Check model coverage before adding a tenant rate.
- GET-only baseline on 2026-12-13 (app and datasource 1.38.0) found no series over
  seven days for `gen_ai_client_token_usage_count`, `gen_ai_client_operation_duration_seconds_count`,
  `agento11y_generation_cost_usd_total` or `agento11y_eval_judge_tokens_total`.
  An empty baseline cannot establish label shape or delivery.

October comparison points:

- SDK `grafana/agento11y` **75a1c548**: Go `go/agento11y/client.go`, `exporter.go`,
  `contentcapture/contentcapture.go`; Python `python/agento11y/client.py`, `usage.py`;
  plugins `plugins/agento11y/internal/agents/{claudecode,codex}` and `internal/otel/otel.go`.
- Backend `grafana/sigil` **bc963fb09**: `sigil/proto/sigil/v1/{generation,evaluation}_ingest.proto`,
  `sigil/internal/eval/{worker,ingest}`, `sigil/internal/inference/service.go`,
  `sigil/internal/eval/review_queue_types.go`.
- GET-only tenant baseline on 2026-10-21: historical `gen_ai_client_*` duration/token metrics over
  24 hours carried **`gen_ai_agent_name`**, not `agent_name`; instant query empty. Legacy
  `agento11y_eval_judge_tokens_total` was empty even over seven days. Backend-derived generation
  cost existed for real agents; that is not readback proof for synthetic ingest.

The historical June and September 2026 captures established the three-lane topology and core
metric names. Their older span prefixes, agent labels, eval model interpretation and shared eval
bucket set are **superseded** by the pinned contract below. Captured source data is not rewritten.

| Producer | synthkit policy |
|---|---|
| SDK generations, tools, workflow steps, ratings, experiment writes, OTLP spans, `gen_ai.client.*` | May emit through their actual SDK-side surfaces |
| Backend generation cost, model prices, exported-score `agento11y_eval_score_values_total`, experiment metrics | **Never synthesize** |
| Backend hook metrics, guard workflow steps, online-rule scores and eval metrics | Trigger through real provisioned rules/calls; **never forge** |
| Existing synthetic `scores:export` and other `agento11y_eval_*` | Retained only for blueprints without real rules scoring the same agents; not a second producer alongside real rules |

Exported bool/string scores already increment score-values in backend ingest. Emitting the same
family locally double-counts them, even if local labels differ. Numeric score values are never
enumerated as labels. This retirement does not remove the actual Lane-A scores.

## Bound-app executor subset [slug: sigil-app-pipeline]

`app.agent_pipeline` is a separate, bounded consumer of the vocabulary below, not an
expansion of the generic `ai_agent` emitter. Its initial component requires explicit
`services[].agent_observability`, placed Kubernetes identities and `otel.metrics: true`.
Ordinary CLI boot/live/persisted restore cannot install its required `GenerationStages`
collaborator and fail closed, including hooks disabled/ratings zero. A nonnil collaborator
is a construction dependency only, never destination/current/historical custody admission.
The concrete hook and rating transports exist (see Hook and rating transports) but nothing installs
them: no CLI, runner or blueprint wiring, and no backend readback is established by component tests.
Every pipeline graph service must be bound and used by the stage plan. Inline logs,
log-producing catalog profiles, pages and rum_faro declarations are unsupported and reject
at Build; this component does not project ordinary graph log/RUM or unbound-node outputs.
The existing ordinary app behavior is unchanged.

The component emits completed model generations and application workflow steps through
native HTTP; retrieval-only services emit workflow/tool telemetry, **no** model generation
or model metric. Planner identity owns retrieval preflight; rules match that producer,
not a fabricated tool-name predicate. Declared caller/source tool intersection selects
actual invocations. Disabled hooks or explicit hook-local fail-open may retain original
content; denial/redaction must prevent original content reaching dependent exports.
AfterGeneration runs once before publication/delegation; this does not install postflight HTTP.
Ratings use the separate conversation writer, carry no arbitrary comment/metadata in this
component, and do not certify generation delivery. Backend score/guard/cost/experiment
families remain forbidden synthetic producers.

### Capture provenance and admitted shapes

SDK **75a1c548** Go `content_capture.go`, `contentcapture/contentcapture.go` and
`client.go` tool recorder, plus Python `client.py` `_strip_content`,
`_strip_message_content` and tool recorder define the native-export/span split:

| Binding capture mode | Native generations | Shared tool spans |
|---|---|---|
| Omitted / `default` / `no_tool_content` | Full modeled content | No arguments/results; no per-tool IncludeContent opt-in exists here |
| `full` | Full modeled content | Actual completed call arguments and accepted text or JSON result |
| `full_with_metadata_spans` | Full modeled content | No arguments/results |
| `metadata_only` | Strip system/text/tool content and descriptions/schemas, retain roles, part structure, tool names/IDs, usage/timing | No arguments/results |

Native metadata stamps `agento11y.sdk.content_capture_mode` with the resolved mode.
Metadata-only removes `call_error` and `agento11y.conversation.title`; Go also removes
`sigil.conversation.title`, while the pinned Python policy retains an authored legacy-title
key. A nonempty call error becomes its category or `sdk_error`. Arbitrary authored metadata
and tags are **not** scrubbed. Keep them free of private content in every mode.
Generation spans carry identity/usage, not prompts/messages or arbitrary metadata.
Native message `name` and part `metadata.provider_type` retain their pinned proto fields
(`generation_ingest.proto` at backend bc963fb09); neither is an extra metric dimension.

The app span subset is generation CLIENT and execute_tool INTERNAL spans in SDK library
scopes, alongside ordinary app SERVER/CLIENT transport spans in scope `synthkit`.
Generation attributes are `gen_ai.operation.name`, provider/request/response model,
`gen_ai.response.id`, array-valued `gen_ai.response.finish_reasons`, agent name/optional
version, conversation ID, input/output token usage, `agento11y.generation.id`,
`agento11y.sdk.name`, configured client/context tags and positively marked token semantics.
Python adds array-valued `agento11y.generation.parent_generation_ids` when present.
Tool spans carry `gen_ai.operation.name`, `gen_ai.tool.name`, `gen_ai.tool.call.id`,
`gen_ai.agent.name` (source identity), `gen_ai.conversation.id` and `agento11y.sdk.name`,
plus arguments/result only under explicit full. They do not invent source model identity.
Ordinary app spans retain `app.correlation_id`, `request_id` and `session_id` attributes
under the existing trace contract; none becomes a metric label.

Metadata-only thinking: the native Part carries an explicit `Kind` (`PartKindThinking`),
and the encoder emits `Part_Thinking` with empty content for it instead of retyping to
text; the provider-type string never selects a payload. The app pipeline admits
selected thinking under every capture mode: metadata-only capture clears the content and
sets that kind, so the part encodes as an empty `thinking` payload with its provider-type
metadata retained, and other modes and JSON-derived usage are unchanged. The encoder
refuses a thinking kind carrying text and any unknown kind. No placeholder content and no
private reasoning retention are involved. The corpus
materializer emits no media; reduced Python media is refused, not claimed SDK parity.
Supported text/tool shapes are tested through actual native and OTLP encoders; this is not
complete SDK/media parity or whole-CLI admission proof.

### Native metric subset and identity

Only `gen_ai.client.operation.duration` (histogram, unit `s`) and
`gen_ai.client.token.usage` (histogram, unit `{token}`) are emitted, using the duration/token
bounds below and cumulative temporality. Observations count actual completed model executions,
including work whose subsequent callback/publication fails; metric-only ticks add no work.
Tool-count, TTFT, execute-tool duration and error instruments are not part of this initial
subset. Synthetic byte-based token modeling is not a vendor tokenizer measurement; Python
marks inclusive input, Go leaves it unspecified.

Point attributes are `gen_ai.operation.name`, `gen_ai.provider.name`, `gen_ai.request.model`,
`gen_ai.agent.name`, optional `gen_ai.agent.version` and configured `agento11y.tag.<k>`.
Token points add `gen_ai.token.type` and positively marked `gen_ai.token.semantics`.
Go client/context tags merge with context winning; Python accepts client tags only.
Generation-only tags override native-generation tags, never span/metric dimensions.
No duplicate SDK promrw instrument is emitted.

Resources retain actual `service.name`, `service.namespace`, `service.version`,
`deployment.environment.name`, `telemetry.sdk.name`, `telemetry.sdk.language`,
`k8s.cluster.name`, `k8s.namespace.name`, `k8s.pod.name` and the matching
`k8s.deployment.name` or `k8s.statefulset.name`; optional declared context/use-case/team
resource attributes follow the existing app identity contract. Scopes are the pinned Go/Python
library names below. App workload scoping remains blueprint-scoped (unlike `ai_agent`),
with selector stamping owned only by the root scoped writer. Direct component encoder
proof bypasses that writer and cannot certify composed scope or backend promotion.

Local synthkit-derived spanmetrics are explicitly unsupported; root must refresh the flag
before projection for a composed live-toggle fence. Backend graph/spanmetrics derived from
actual traces require separate observed evidence. See the [workload guide](../docs/workloads.md#bound-agent-observability-executor-component-boundary)
for exact selectors, bounds and authoring limitations.

## Lane A — native HTTP protojson [slug: sigil-lane-a]

- `POST /api/v1/generations:export`: `agento11y.v1.ExportGenerationsRequest`.
- `POST /api/v1/workflow-steps:export`: `agento11y.v1.ExportWorkflowStepsRequest`.
- `POST /api/v1/scores:export`: `sigil.v1.ExportScoresRequest` (evaluation namespace unchanged).

Generation ingest remains distinct from OTLP tracing. The backend also aliases legacy generation
gRPC names; synthkit uses HTTP, not gRPC. Vendored message types and hashes are documented in
[proto provenance](../internal/sink/sigil/v1/PROVENANCE.md). `just sigil-proto` generates messages only.

Basic mode sends `Authorization: Basic base64(tenant:token)` **and** `X-Scope-OrgID: <tenant>`.
The canonical hosted endpoint shape is `https://agento11y-prod-<region>.grafana.net`. Endpoint
selection is explicit configuration, never a sink-side rewrite of a caller's URL.

### Generation vocabulary

| Fields | Shape |
|---|---|
| `id`, `conversation_id` | Stable generation and conversation identifiers |
| `operation_name`, `mode` | `generateText` / `streamText`; `GENERATION_MODE_SYNC` / `GENERATION_MODE_STREAM` |
| `trace_id`, `span_id` | Matching Lane-B generation root, hex-32 / hex-16 |
| `model.provider`, `model.name`, `response_model`, `response_id` | Provider/request/response identity; model stays price-resolvable, not an inference-profile alias |
| `system_prompt`, `input[]`, `output[]`, `tools[]` | Content-bearing native ingest surface |
| `started_at`, `completed_at`, `stop_reason`, `call_error` | Completed call timing and outcome |
| `agent_name`, `agent_version` | Declared identity; absent version omitted |
| `tags`, `metadata` | Generation data, not automatically client metric dimensions |
| `max_tokens`, `temperature`, `top_p`, `tool_choice`, `thinking_enabled` | Optional request parameters; preserve scalar presence |
| `parent_generation_ids[]` | Explicit delegation tree |
| `effective_version` | Optional `sha256:<64 lowercase hex>`; synthkit supplies its existing deterministic prompt digest |

When effective_version is absent, the current backend derives its catalog key from agent_version
when present, otherwise the system prompt. That fallback is not the former tools+prompt rule.

Messages support `MESSAGE_ROLE_USER`, `MESSAGE_ROLE_ASSISTANT`, `MESSAGE_ROLE_TOOL`, and additive
`MESSAGE_ROLE_SYSTEM` (also represents an OpenAI developer role). Part payloads are a oneof:
`text`, `thinking`, `tool_call{id,name,input_json}`, `tool_result{tool_call_id,name,content,
content_json,is_error}`, or additive `media{kind,url,mime_type,name}`. Bytes use protojson base64.
Tool definitions carry `name`, `description`, `type`, `input_schema_json`, `deferred`.

### Token usage and dashboard impact

`usage.input_tokens`, `output_tokens`, `total_tokens`, `cache_read_input_tokens`,
`cache_write_input_tokens`, `reasoning_tokens`, and additive `input_semantics` are int64/enum fields.
For `TOKEN_INPUT_SEMANTICS_INCLUSIVE`, input **includes** both cache buckets; output **includes**
reasoning; derived total is **input + output**. Fresh input is input minus cache-read minus
cache-write. Do not add reasoning or cache buckets again in dashboards or cost calculations.

The Claude Code and Codex plugin mappers both mark inclusive semantics. Codex reports
neither a cache-write bucket nor a thinking-enabled flag. The modeled Python provider adapters normalize to inclusive. Synthkit
mirrors those markers rather than guessing semantics from a provider name. Coding input now
reports the whole prompt; its fresh portion remains the captured tiny 1–6 token shape. Reasoning
is an output sub-bucket, not extra tokens. Existing total/input/output and cost dashboards must
use the semantics marker and avoid summing all five token categories.

Metadata uses `agento11y.sdk.name` and canonical `agento11y.user.id`. **The SDK span user key is
still `user.id`**, not `agento11y.user.id`; metadata and span keys must not be blanket-renamed.

### Workflow steps and scores

Workflow steps carry ID/conversation, step_name/framework, timing, input_state/output_state,
error, tags/metadata, linked_generation_ids/parent_step_ids, agent identity and trace/span links.
Synthetic workflow steps describe application/framework work, never backend guard work.

Scores carry score_id, generation_id or trial_id, evaluator_id/evaluator_version, rule_id,
experiment_id, score_key, typed value, optional passed, explanation, metadata, created_at, source,
conversation/trace/span links, test_case_id and grader correlation. Additive `report_role` is
`primary_verdict` or `diagnostic`; it is **not** online `evaluator_role`. HTTP uses presence of
`passed` directly (including explicit false), not the protobuf's legacy `has_passed` sentinel.
String scores without a pass condition omit passed. Per-item acknowledgements must confirm every
score; duplicate acknowledgements count as idempotent delivery.

`score_id` is 1–128 Unicode characters after trimming. Source kind, rule_id, score_id and score_key
cannot start with reserved `__grafana_`; backend-compatible collation folding also rejects case,
accent, width and invisible-character lookalikes. The sink rejects these locally before any stage
is sent. This is not a substitute for the server's complete score validation.

## Lane B — OTLP spans [slug: sigil-lane-b]

The original two coding plugin scopes are **fixed**, including subagents: `agento11y.claude-code` and
`agento11y.codex`. They are not `agento11y.<display-agent-name>`. Default plugin resource
`service.name=agento11y`, `job=agento11y`; explicit blueprint resource identity remains authoritative.
SDK library scopes deliberately retain `github.com/grafana/sigil-sdk/go/sigil` and
`github.com/grafana/sigil/sdks/python`. General-agent framework envelope scope `agents.base` and
optional provider scope `opentelemetry.instrumentation.openai_v2` remain unchanged.

Coding has a generation CLIENT root plus execute_tool INTERNAL children. General agents add
`agents.base` INTERNAL envelope parents, and OpenAI provider CLIENT children. Delegation spans
share the parent's trace and carry their own agent identity and generation ID, not a custom scope.
The historical provider child may use `gen_ai.system`; the **current SDK generation root does not**.
No synthetic span events are added by this contract refresh.

### Recorded app chats

The [OpenTelemetry path](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/docs/concepts/otel-setup.md#L12-L25)
at SDK `32584d787569931eda181a9381da5016290ea1ba` records an ordinary model
span with `agento11y.record="true"`. Use the reader session as
`gen_ai.conversation.id`, the service name and the declared agent version (defaulting
to the service version) as agent identity,
and the request's trace and the client span's ID for the join. There is
no second generation export. The native coding path stays separate.

In full capture, `gen_ai.input.messages` and `gen_ai.output.messages` are
JSON strings containing the user and assistant arrays from the
[SDK conformance case](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/go/otelgenai/conformance/conformance_test.go#L1105-L1106).
Use the Agent Observability conversation to check the messages. A Tempo
readback can retain the record marker without returning the content.
Metadata-only capture omits both arrays at the source. The
[hook](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/go/agento11y/otelhook/hook.go#L171-L190)
supplies the inclusive token convention. Each side's count uses four
UTF-8 bytes per token rounded up, a simulation assumption. The same
counts and client durations feed the existing cumulative histograms
via remote write in both modes. No scores, experiments or prices are emitted.

For a version comparison, keep the selected `gen_ai.agent.version` on
both chat and tool spans and `gen_ai_agent_version` on their histograms.
Only full capture adds `gen_ai.system_instructions` as a JSON string
containing an array of text parts. Include the instructions in the input
estimate in both modes. The [SDK wire fixture](https://github.com/grafana/agento11y/blob/04e91bc9655aaef9470eca450fd8556057823706/go/agento11y/testdata/otlpwire/openai_sync.span.json)
and Cloud revision `e9f098a428dc8a96bae332b525ed59dd1476e33f`
(`sigil/internal/ingest/otlptrace/genai_attributes.go`, `genai_mapper.go`,
`sigil/internal/agentmeta/agentmeta.go` and
`apps/plugin/src/agents/performanceMetrics.ts`) define these fields.
On 2026-12-14, Cloud generation detail returned distinct system prompts,
and the version scores query and client histograms separated both versions.

With a recorded tool, the first assistant output contains a `tool_call`
and the next input includes its `tool_call_response`. One `execute_tool`
span sits between these model calls. All three spans use the record marker.
The [Go SDK](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/go/agento11y/client.go)
backs the duration histogram and tool span dimensions in
`recordToolExecutionMetrics` and `toolSpanAttributes`. The short calls,
lookup duration and bulletin payloads are fictional.

Backend and plugin `e4c3fdeed97ec573dc66cc1573874d56a3a35a1a` decode
the message parts in `sigil/internal/ingest/otlptrace/genai_mapper.go`
and `mapper.go`. The receiver stores execution facts when enabled in
`grpc.go`. The conversation tool index reads **output** calls in
`sigil/internal/storage/generation_fact.go`. The Tools view uses
`gen_ai_tool_name` for runtime and `tool.name` for conversation search
in `apps/plugin/src/dashboard/toolRuntime.ts`. Metadata-only capture
omits the message arrays and payloads, so use the duration and trace
to check an execution in this mode.

### Coding generation spans [slug: sigil-spans-coding]

Generation-root attributes (optional fields omitted when absent):

```yaml signals
family: sigil_spans_coding
scope: substrate
sink: otlp
span_attributes:
  gen_ai.operation.name: generateText|streamText
  gen_ai.provider.name: anthropic|openai|bedrock|gemini
  gen_ai.request.model: <request model>
  gen_ai.response.model: <actual response model>
  gen_ai.response.id: <provider response id>
  gen_ai.response.finish_reasons: <string array>
  gen_ai.request.max_tokens: <int>
  gen_ai.request.temperature: <float>
  gen_ai.request.top_p: <float>
  gen_ai.agent.name: <declared agent>
  gen_ai.agent.version: <optional version>
  gen_ai.conversation.id: <conversation id>
  gen_ai.usage.input_tokens: <inclusive when marked>
  gen_ai.usage.output_tokens: <includes reasoning>
  gen_ai.usage.cache_read_input_tokens: <input subset>
  gen_ai.usage.cache_write_input_tokens: <input subset>
  gen_ai.usage.reasoning_tokens: <output subset>
  gen_ai.token.semantics: inclusive
  agento11y.generation.id: <generation id>
  agento11y.sdk.name: sdk-go|sdk-python|sdk-js
  agento11y.conversation.title: <optional title>
  agento11y.gen_ai.request.tool_choice: <optional choice>
  agento11y.gen_ai.request.thinking.enabled: <bool>
  agento11y.gen_ai.request.thinking.budget_tokens: <optional int>
  agento11y.generation.parent_generation_ids: <string array>
  agento11y.tag.<k>: <configured client/context tag>
  user.id: <synthetic identity>
  error.type: provider_call_error                        # provider failure only
  error.category: server_error|rate_limit|timeout         # modeled cause classification
resource_attributes:
  service.name: <declared service or agento11y plugin default>
  job: <declared job or agento11y plugin default>
```

### Execute-tool spans [slug: sigil-spans-coding-tool]

Execute-tool spans use gen_ai.operation.name=execute_tool, gen_ai.tool.name/type/call.id,
optional gen_ai.tool.description, gen_ai.agent.name/version, conversation/provider/request-model
identity, agento11y.sdk.name and configured client tags. `gen_ai.tool.call.arguments` and
`gen_ai.tool.call.result` require full capture. Generation roots remain metadata-only in the
existing synthetic trace path. The full tool span joins the call ID to its
result in the following input, or the final input for the last call. The
[Go client](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/go/agento11y/client.go#L1531-L1538)
sets these attributes when content is enabled. Receiver-side retention can
differ from the emitted OTLP payload.

### Coding skill loads

SDK [32584d78 host support](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/plugins/agento11y/README.md#L167-L171)
and [execution kinds](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/go/otelgenai/tool_execution_kinds.go#L39-L72)
define the supported subset. Claude Code calls `Skill`, [OpenCode](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/plugins/opencode/README.md#L98-L105)
calls `skill` with a versioned input, and [Pi](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/plugins/pi/src/skills.ts#L120-L149)
reads a known catalogue path. The pilot models the Pi 1.4.0 test baseline
in `plugins/pi/package.json`. The fixed `code-review` example and one load
on the first tool-using turn are simulation choices. No filesystem lookup runs.

On that tool span append the skill to the span name and set `gen_ai.skill.name`.
Only the matching operation-duration histogram adds both `gen_ai.skill.name`
and `agento11y.tool.execution.kind=load_skill`. The Skills view at plugin
`ff4251a9bf3600b44b7843fd88205918d3ac46d6`, `apps/plugin/src/skills/queries.ts`,
selects `gen_ai_client_operation_duration_seconds_count` and its buckets for
`execute_tool` with a non-empty skill name and kind matching
`load_skill|read_skill_resource|command`. Ordinary calls have neither dimension.
Skill names remain visible in metadata-only capture.

### General framework envelopes [slug: sigil-spans-general-envelope]

General full-capture envelope attributes remain agent.available_tools, agent.peer_agents,
agent.system, agent.user_prompt. General resources retain declared service/namespace/environment/
k8s/cloud identity.

### General SDK calls [slug: sigil-spans-general-llm]

General SDK generation spans use the same current identity/usage vocabulary above, with
agent-specific library scope selection and array-valued parent-generation links. They do not
receive a fabricated per-agent instrumentation scope.

## Lane C — metrics [slug: sigil-lane-c]

### SDK metrics [slug: sigil-gen-ai-metrics]

Prometheus translation replaces dots with underscores. Current agent labels are
`gen_ai_agent_name` and optional `gen_ai_agent_version`. Shared identity is gen_ai_provider_name,
gen_ai_request_model. Only configured client/context tags become `agento11y_tag_<translated-key>`
labels; arbitrary generation-only tags are never promoted. Values must remain bounded.
Admission rejects client-tag key collisions per declared agent after the SDK's whitespace trim
and actual Prometheus translation, including `team.name` versus `team_name` and whitespace aliases.
Safe distinct dotted native keys remain distinct; lossy keys are never allowed to swap values.

| Histogram | Additional dimensions |
|---|---|
| `gen_ai_client_token_usage` | gen_ai_operation_name, gen_ai_token_type=input/output/cache_read/cache_write/reasoning; gen_ai_token_semantics=inclusive only when usage is positively marked |
| `gen_ai_client_operation_duration_seconds` | gen_ai_operation_name; execute_tool adds gen_ai_tool_name; failure adds error_type/error_category |
| `gen_ai_client_tool_calls_per_operation_count` | Identity + configured tags only; **no operation label** |
| `gen_ai_client_time_to_first_token_seconds` | Identity + configured tags only; streaming observations only |

Provider-call failures use SDK `error.type=provider_call_error` and the modeled cause's SDK
category: `server_error` for 5xx, `rate_limit` for 429, `timeout` for deadline/cancellation.
These are sourced from SDK 75a1c548 Go generationErrorType/classifyErrorCategory (Python agrees).
Provider raw JSON names such as overloaded_error or api_error are not SDK error.type values.
The same classifications reach generation spans, promrw and native OTLP duration metrics.

Duration/TTFT bounds: 0.01, 0.02, 0.04, 0.08, 0.16, 0.32, 0.64, 1.28, 2.56, 5.12, 10.24,
20.48, 40.96, 81.92. Token bounds are powers of four from 1 to 67,108,864. The retained synthetic
tool-count bounds (0,1,2,4,8,16,32,64) remain **assumed**, not a source-confirmed SDK view.
The optional native OTLP lane carries the token and operation-duration instruments with dotted
names, SDK agent/tag/error dimensions and extended token categories. It uses no OTel SDK.

```yaml signals
family: gen_ai_client
scope: substrate
sink: promrw
labels:
  gen_ai_agent_name: <declared agent>
  gen_ai_agent_version: <optional version>
  gen_ai_operation_name: generateText|streamText|execute_tool
  gen_ai_provider_name: <provider>
  gen_ai_request_model: <model>
  gen_ai_token_type: input|output|cache_read|cache_write|reasoning
  gen_ai_token_semantics: inclusive
  gen_ai_tool_name: <tool>
  error_type: provider_call_error
  error_category: server_error|rate_limit|timeout
  agento11y_tag_<k>: <configured client/context tag>
metrics:
  - {root: gen_ai_client_token_usage, type: histogram, unit: token, v: ok}
  - {root: gen_ai_client_operation_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: gen_ai_client_tool_calls_per_operation_count, type: histogram, unit: count, v: ok}
  - {root: gen_ai_client_time_to_first_token_seconds, type: histogram, unit: seconds, v: ok}
```

## Legacy synthetic evaluation metrics [slug: sigil-eval-metrics]

Allowed only when real rules do not score the same agents. Source shapes below are tenant push
shapes; tenant_id is routing, not an emitted synthetic label. Resource identity and agent_version
are absent from eval families. Empty dimensions are omitted, not sent as empty sentinels.

Define **I** = evaluator, evaluator_kind, rule, gen_ai_agent_name, gen_ai_request_model,
gen_ai_request_provider. For llm_judge only, **I** also includes eval_ai_request_model and
**eval_ai_request_provider**, describing the **configured judge target**, never the scored model.
For non-judge evaluators both eval_ai labels are absent. **T** = explicitly allowlisted
`filterable_tag_keys`, emitted as `agento11y_eval_tag_<sanitized-key>` on score/execution/duration
families only. SDK tag prefixes are stripped, punctuation/underscore runs collapse, trailing
underscores trim; values truncate at 128 Unicode characters. No allowlist means no eval tag labels.
Absent tags are omitted under synthkit's no-empty-dimension invariant.

| Emitted family | Labels | Kind / bounds |
|---|---|---|
| `agento11y_eval_scores_total` | I + T + evaluator_role + score_key + passed | counter; passed=true/false/unknown |
| `agento11y_eval_executions_total` | I + T + status | counter; execution success differs from score pass |
| `agento11y_eval_duration_seconds` | I + T | histogram; 0.01 doubling through **327.68** |
| `agento11y_eval_enqueue_total` | evaluator_kind, rule | counter |
| `agento11y_eval_rule_action_fires_total` | rule, result | counter; no_actions when unconfigured; upstream empty action_type omitted |
| `agento11y_eval_judge_duration_seconds` | model, provider | histogram; 0.01 doubling through **81.92** |
| `agento11y_eval_judge_requests_total` | model, provider, status | counter |
| `agento11y_eval_judge_errors_total` | model, provider, error_type | counter |
| `agento11y_eval_judge_cost_usd_total` | evaluator, evaluator_kind, rule, model, provider, gen_ai_agent_name, gen_ai_request_model, gen_ai_request_provider | synthetic legacy estimate only for a known model price |

```yaml signals
family: agento11y_eval
scope: substrate
sink: promrw
labels:
  evaluator: <evaluator id>
  evaluator_kind: llm_judge|heuristic|json_schema
  rule: <rule id>
  gen_ai_agent_name: <scored agent>
  gen_ai_request_model: <scored model>
  gen_ai_request_provider: <scored provider>
  eval_ai_request_model: <judge target, judge only>
  eval_ai_request_provider: <judge target provider, judge only>
  evaluator_role: gate|outcome
  score_key: <score key>
  passed: true|false|unknown
  status: success|failed
  model: <judge response model>
  provider: <judge response provider>
  error_type: <judge error>
  result: no_actions
  agento11y_eval_tag_<k>: <allowlisted tag>
metrics:
  - {root: agento11y_eval_scores_total, type: counter, unit: count, v: ok}
  - {root: agento11y_eval_executions_total, type: counter, unit: count, v: ok}
  - {root: agento11y_eval_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: agento11y_eval_enqueue_total, type: counter, unit: count, v: ok}
  - {root: agento11y_eval_rule_action_fires_total, type: counter, unit: count, v: ok}
  - {root: agento11y_eval_judge_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: agento11y_eval_judge_requests_total, type: counter, unit: count, v: ok}
  - {root: agento11y_eval_judge_errors_total, type: counter, unit: count, v: assumed, note: source-confirmed name and keys; no new live error sample}
  - {root: agento11y_eval_judge_cost_usd_total, type: counter, unit: USD, v: ok}
```

`evaluator_role=gate` is **positional**: non-final evaluators of a sequential rule. The terminal
sequential evaluator and all parallel/ruleless evaluators are `outcome`. Admission rejects a
missing nonterminal evaluator or a gate without a supported explicit verdict: the legacy model
supports its numeric-threshold and bool-detection policies, but no string pass_value/pass_match
condition. Runtime advances only on the emitted score's HasPassed && Passed; absent/false verdicts
stop subsequent evaluations, and a missing gate is never skipped. Omitted execution_mode preserves
the existing parallel behavior. Synthetic sampling remains generation/evaluator-based for parallel
rules and generation/rule-based for sequential rules, not exact backend conversation/rule sampling.
This is legacy synthetic evaluator scheduling, not backend hook/pipeline implementation.

Judge model/provider on request/duration/error rows describes the judge response identity; the
existing JudgeModel/JudgeProvider declaration supplies both target and response identity. A
separate profile-to-response resolution is not modeled. Eval cost remains an explicitly synthetic
estimate from the legacy event's modeled token counts, not an invoice or real judge-token capture.

**Not emitted:** `agento11y_eval_score_values_total` (backend score ingest derives it),
`agento11y_eval_judge_tokens_total` (scrape-only in pinned inference source; absent in W0 tenant
lookbacks), backend-global queue_depth, generation cost/model price, experiment and hook families.
No substitute token metric name is invented. `eval_ai_request_*` are judge-identity **labels**, not
replacement token-count instruments.

## Archetypes, failures and boundaries [slug: sigil-archetypes]

The coding fleet in [Grot International](../blueprints/grot-coding.yaml) uses the
following default identities. The blueprint supplies the final name, including
overrides. The scope follows the adapter even when an operator renames an agent.
The Go paths below are under `plugins/agento11y/internal/agents` at v0.58.0
unless specified. The SDK codec (`go/agento11y/codec/codec.go` at the December
main pin) hashes a trimmed explicit effective version with SHA-256. The clear
agent version remains a separate field. Omit an unavailable version.

The [Grok Build hook](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/plugins/cursor/README.md)
defaults to `grok-build` and still permits the `cursor` override. The
[headless fixture](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/plugins/agento11y/internal/entry/testdata/golden/grok-build-headless/export.golden.json)
and `internal/agents/cursor/tags/tags.go` in the same plugin establish
`entrypoint=grok-build`. These are two names for the same hook. The Cloud
coding filter at `e4c3fdeed97ec573dc66cc1573874d56a3a35a1a` in
`apps/plugin/src/coding-agents/constants.ts` includes both names. Its `outcomes.ts` and `useOutcomePullRequests.ts`
require repository and branch lookup through a GitHub data source.
The provider and model are fictional workload choices. The hook accepts
Anthropic models too, as covered in `cursor/hook/afterresponse_test.go`.

| Archetype | Name and scope | Source and limits |
|---|---|---|
| coding_cursor | cursor, agento11y.cursor | cursor/mapper and cursor/hook use the session version, Read and Shell. Main defaults to grok-build and accepts a cursor override. |
| coding_antigravity | agy, agento11y.agy | December main only, agy/hook.go and transcript/step.go. Fresh plus cached input is inclusive. read_file and run_command are hook examples. |
| coding_copilot_cli | copilot, agento11y.copilot | copilot/hook and mapper use the CLI session version, bash and skill. |
| coding_opencode | opencode:build, sigil-opencode | plugins/opencode/v0.28.0 (bdd5f4c934a3766764255c34b89aa512890c3bad), src/hooks.ts, telemetry.ts and v2-mappers.ts. Mode suffix, inclusive input and reasoning within output. |
| coding_pi | pi, sigil-pi | plugins/pi/v0.28.0 (10689e50ac691ecc5c997573fbe8c0e700624e8c), src/config.ts, telemetry.ts and mappers.ts. Total includes separate cache buckets. Both JS adapters use sdk-js. |
| coding_vibe | mistral-vibe, agento11y.vibe | vibe/mapper reports input and output without separate cache or reasoning. |
| coding_hermes | hermes, Python SDK scope | plugins/hermes/v0.11.0 (458eac2703c6c67eff366160f1ff7fe289d19b7a), _hooks.py and python/agento11y/client.py. The hook builds TokenUsage directly with unspecified input semantics. It bypasses the Python provider normalisers. |
| coding_kiro_cli | kiro, agento11y.kiro | kiro/export.go uses provider kiro, model unknown and point tool spans. Metadata records kiro.capture_source, kiro.assistant_text_available, kiro.usage_available, kiro.model_reported, kiro.tool_timing_available and kiro.tool_count. No assistant text or usage. |

The [launcher auto-tags](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/plugins/agento11y/internal/autotag/autotag.go#L28-L36)
are `user`, `repo` and `git.branch`. At plugin
`ff4251a9bf3600b44b7843fd88205918d3ac46d6`, `coding-agents/constants.ts`
selects `span.agento11y.tag.git.branch` and `agento11y_tag_git_branch`.
It recognises launcher variants with slash, underscore or hyphen suffixes.
The pilot uses [OpenCode without a mode](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/plugins/opencode/src/hooks.ts#L273-L279)
because the colon in a mode suffix falls outside that selector. The
Antigravity launcher is absent from the list. Preserve its SDK identity.

The fixtures model a coding pilot. Session rates and turn distributions are
assumptions based on the existing coding captures. Version examples are fixture
values. No editor, inference service or local project is consulted.

Other admitted archetypes include coding_claude_code, coding_codex, general_orchestration,
general_autonomous_loop, general_multiturn, general_single_shot and regulated_document_authoring.
The last key selects the embedded fictional regulated-document corpus; it adds no domain-specific
catalog behavior. Coding uses large cached prompts; general agents have modest input/output.
Orchestration/coding subagents retain parent-generation links; general orchestration/autonomous
loops emit application workflow steps. Tool-result carry-forward is unchanged by the wire refresh.
Generic `ai_agent` corpus sampling does not preserve ordered attacks. The separate bound-app
executor explicitly constructs model-visible tool input at its execution barrier; neither path
infers trusted sequencing from corpus order.

### Failed coding tools

The [Claude Code launcher](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/plugins/agento11y/internal/agents/claudecode/tools.go#L708-L714)
and [Go SDK](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/go/agento11y/client.go#L2423-L2445)
at `32584d787569931eda181a9381da5016290ea1ba` classify a failed tool result
as `error.type=tool_execution_error` with `error.category=sdk_error`.
See the same client's error classification at lines 2123-2153 and
[tool span](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/go/agento11y/client.go#L1551-L1571).
The result carries `is_error`, the span has error status and the native
Claude Code tool event has `success=false`. Capture policy still controls
the message and tool content. The Cloud tool error and error-rate queries
at plugin `ff4251a9bf3600b44b7843fd88205918d3ac46d6` in
`dashboard/queries.ts` select `execute_tool` duration counts with a non-empty
`error_type` grouped by tool name. Guard proposals have no execution duration.
A provider failure suppresses tool observations for that generation.

### Failure modes [slug: sigil-failure-modes]

`provider_call_error` makes a deterministic fraction of calls fail across native generation,
root span status and duration labels; failed generations are not scored. `eval_quality_regression`
biases synthetic scores downward. Observe scores_total{passed="false"}, not the retired synthetic
score-values family, for that incident. Real backend rules must own their own outcomes.

### Cardinality [slug: sigil-cardinality]

Conversation/generation/trace/span/tool-call/user identifiers are ingest fields or span attributes,
never Mimir labels or Loki stream labels. Agent/model/evaluator/rule sets and all tag values must
be bounded by declarations. Client events use OTLP logs with no direct Loki writer.

### Stage boundary

Per-generation stage types live in internal/sigil: BeforeToolResult runs before model-visible
carry-forward and permits explicit allow/deny/content replacement; AfterGeneration receives the
completed generation before publication/delegation. The interfaces alone are **types only**, not installed hooks,
whole-conversation callbacks, or a new pipeline. The separately configured bound-app consumer
above requires injected collaborators; ordinary CLI construction remains closed. Callers own cancellation/fail-open policy. Backend
guard telemetry must come from the actual backend response/work, never these interfaces themselves.

### Hook and rating transports [slug: sigil-hooks-ratings]

`internal/sink/sigil` holds two request/response clients, neither installed by the CLI or runner yet.
Both authenticate like the ingest sink (HTTP Basic plus `X-Scope-OrgID`), never follow a redirect, and
route through the HA delivery gate.

`Hooks` implements `GenerationStages` over `POST /api/v1/hooks:evaluate`: preflight only, one call per
produced tool result, attributed to the planner. The body is `phase: "preflight"`, `context`
(`agent_name`, `agent_version`, `model{provider,name}`, `conversation_id`, `trace_id`, `span_id`, all
from the stage) and `input.messages` holding one `role: "tool"` message with a `tool_result` part. The
stage carries no tags, tool definitions or system prompt, so none are sent. Request tool payloads
(`tool_call.input_json`, `tool_result.content_json`) are embedded JSON and an unparsable payload travels
as a JSON string; response payloads are base64; `tools[].input_schema_json` is base64 in both. The
shape is byte-checked against SDK 75a1c548 `conformance/hooks/request-preflight.json` and
`responses.json`, vendored under `internal/sink/sigil/testdata/hooks/` with provenance. The postflight
fixture is not vendored: `AfterGeneration` is a no-op and no postflight call exists.

| Server answer | Result |
|---|---|
| `allow`, no `transformed_input` | allowed |
| `allow` with a `transformed_input` holding exactly one `tool_result` whose call id and name match | allowed, content replaced |
| `deny`; an empty or unknown action; a transform with no single matching tool result | zero decision, no error: fail closed, `fail_open` cannot reopen it |
| transport error, any status but 200, undecodable or over-4 MiB body, context expiry | error: the caller's hook-local `fail_open` applies |

An empty action is `allow` in the SDK and a zero decision here, because loop51 D19 requires zero
decisions to fail closed. `X-Agento11y-Hook-Timeout-Ms` carries the caller's remaining budget (default
15000, clamped to the server's 1..119999). A verdict is never retried. Original content appears only in
the request body; errors and observer events carry no content.

`Ratings` implements `ConversationRatingWriter` over `POST /api/v1/conversations/{id}/ratings`
(idempotent on `rating_id`: the same payload replays as 200, a different one is 409) and reads back with
`GET` on the same path (`limit`, `cursor`; `{items, next_cursor}`, newest first), per backend bc963fb09.
Validation limits match SDK `rating.go` at 75a1c548. The SDK ships no rating fixture. A 200 is a rating
acceptance receipt, not generation delivery or readback.

Both clients expose a `pushhook.Observer` (`Sink` names `sigil_hooks` and `sigil_ratings`): status,
duration and a closed error code only, with no acknowledgement and no content. synthkit never emits
`agento11y_hook_*`, guard workflow steps or online-rule scores; the backend emits them from the real
call, and tests assert the clients touch only these routes.

The e2e receiver serves the same routes deterministically (decision from content alone: a deny marker
wins, a subject-id pattern is redacted and echoed as `transformed_input`). For hooks it records
identities and decisions, never request content; its rating routes store and return the posted
comment and metadata so ratings can be read back. It emits no telemetry.

### Fictional reader feedback

The [Go SDK rating client](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/go/agento11y/rating.go)
pins the rating ID, generation ID, rater, source and good/bad enum values.
Cloud backend and plugin `b76004cd7667f10d181e811bd45b59a53a108d48`,
`sigil/internal/feedback/service.go`, `sigil/internal/query/service.go` and
`apps/plugin/src/conversation/api.ts` define storage and readback.
The authenticated setup action uses the rating transport above and GET
`query/conversations/{id}` and `query/conversations/{id}/ratings`.
On 2026-12-14 Agent Observability 1.39.0 returned the matching
`generation_id` for each sign and a `rating_summary` on both conversations.

The demo chooses one positive response followed by one negative response
to demonstrate the filters. It makes no claim about actual satisfaction.
Use `grot-fictional-reader` and `synthkit-demo` for attribution. Omit comments
and metadata. Only full-content turns from this process qualify. The
server reads the stored answer before submission. No rating is an evaluator
score, an agent assessment or a human review.

### Online reader card evaluation

Cloud plugin and backend `e4c3fdeed97ec573dc66cc1573874d56a3a35a1a`,
checked against Agent Observability 1.39.0 on 2026-12-14. See
`apps/plugin/src/evaluation/{api,types}.ts` and
`sigil/internal/eval/{control/service,rulematch/selector,evaluators/regex,score_response}.go`.
Use the plugin resource routes under `eval/` for `evaluators`, `rules` and
`rules/{rule_id}/scores`. Only the explicit setup action can create objects.

Both demo objects use `grot_desk_brief`. Version `1` checks
`(?s)^.{1,220}$` with `reject=false` and the boolean output
`fits_reader_card`. The length is a fictional editorial limit. The rule
selects `user_visible_turn` for `grot-orchestrator` and `chat` with sample
rate 1. Tool proposals and turns without assistant text are ineligible.
Accept only backend `passed` values for this agent, rule, evaluator, version
and key. The live read returned both verdicts, including a passing
177-character answer and a failing 282-character answer. The demo emits
no evaluation scores or cost metrics.

### Manual reader card experiment

The opt-in schedule uses Cloud revision `e9f098a428dc8a96bae332b525ed59dd1476e33f`.
Under `sigil/internal`, `storage/mysql/models.go` and
`storage/mysql/experiment.go` enforce a unique tenant and experiment ID.
`eval/ingest/experiment_runs.go` returns `created` only to the creator.
`eval/experiment.go` defines the run status and plan. Only a newly
created running experiment with the selected tenant, daily ID, two planned
trials and online evaluations off admits a scheduled pair.
`eval/control/experiment_service.go` also supports deleting a run, which
removes this reservation. The daily ID and cadence are local demo choices.

The [SDK request fixtures](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/conformance/experiments/requests.json)
and [Go trial checks](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/go/agento11y/experiments/conformance_test.go)
pin the experiment protocol. Cloud plugin and backend
`e4c3fdeed97ec573dc66cc1573874d56a3a35a1a` supply
`apps/plugin/src/evaluation/api.ts` and the following files under
`sigil/internal/eval/`.

- `ingest/experiment_runs.go` and `control/trial_evaluation_service.go`
  accept `/api/v1/experiment-runs:upsert`, trial creation, conversation
  attachment, trial evaluation, status reads and finalisation. Disable
  online evaluation for this run. Export one fictional `grot-card-preview`
  generation per trial with `experiment_id` and `task_id` tags, no invented
  usage. Verify the stored question and answer before attaching the conversation.
- `worker/{conversation,service}.go` and
  `evaluators/{regex,json_schema,heuristic,llm_judge,llm_judge_render}.go`
  define the input, versioned evaluator settings and prompt variables.
  Role `diagnostic` covers the three deterministic checks. The Bedrock
  judge is the sole `primary_verdict` and renders `latest_user_message`
  and `assistant_response`. Verify the model in `eval/judge/models`.
- `control/report.go` and `resultworker/service.go` own the aggregate and
  `agento11y_experiment_trials`. Read the experiment report, validate each
  trial and its four verdicts, and display the Cloud pass count and denominator.
  Never submit scores, cost or experiment metrics from synthkit.

On 2026-12-14, Agent Observability 1.39.0 listed
`eu.anthropic.claude-haiku-4-5-20251001-v1:0`. Both trials completed and
one passed. The report returned eight scores and the backend exported
completed, failed and cancelled trial series. This observation is not a
fixed pass rate for future runs.

### Demo guard and destination checks

The [postflight tool proposal](https://github.com/grafana/agento11y/blob/32584d787569931eda181a9381da5016290ea1ba/conformance/hooks/request-postflight-guard.json)
uses SDK `32584d787569931eda181a9381da5016290ea1ba`. The guard is a separate
probe. It sends an assistant tool call to `POST /api/v1/hooks:evaluate` and
executes nothing. A successful probe requires an explicit allow without rule
evaluations for Read, then a deny naming `grot_guard_demo` with exactly one
failed `tool_filter` evaluation for Edit. Never synthesise a decision or emit
a score. The rule selector is `all` with an exact `agent_name` match for
`grot-guard-demo`. The exercise refuses other potentially applicable rules
or an incomplete first page of 500 rules.

Agent Observability plugin and backend `ff4251a9bf3600b44b7843fd88205918d3ac46d6`
supply the plugin settings (`app.go`), matcher (`rulematch/matcher.go`),
rule creation (`eval_guards.go`) and guard history (`evaluation/api.ts`).
The plugin route is `eval/hook-rules`. Read the denial via
`eval/hook-rules/grot_guard_demo/decisions?action=deny&window=24h`.
The allow is visible in the hook response. The settings expose the declared
tenant and endpoints. An encrypted backend credential is opaque to the caller.
Also check the returned rule tenant. The inventory check uses `query/agents`
and reads only the orchestrator name and generation count into the report.

### Match ticket redaction

Cloud revision `e9f098a428dc8a96bae332b525ed59dd1476e33f` (2026-12-14)
defines postflight redaction under `sigil/internal/eval/hooks`
(`http.go`, `service.go`, `transform.go`), `eval/types.go` and
`gen/sigil/v1/generation_ingest.pb.go`. The [SDK hook codec](https://github.com/grafana/agento11y/blob/04e91bc9655aaef9470eca450fd8556057823706/go/agento11y/hooks.go)
sends raw JSON arguments. The response can encode them as base64.
Check for `allow`, the exact matching rule and a single transformed
tool call in `transformed_input.output`. Only the fictional ticket value
may change. Never forward the proposal or supply a local fallback.

In `apps/plugin/src`, `evaluation/guardTypes.ts`, `guardTemplates.ts`
and `guardMetrics.ts` define the policy and Cloud counter
`agento11y_hook_rule_redactions_total` by `rule_id`. Use the last sample
for a new series and increase for an existing one. `constants.ts`,
`pages/EvaluationPage.tsx` and `pages/GuardViewPage.tsx` define the rule
detail link. Synthkit emits no guard counter.

### Match desk service mapping

The [original demo](https://github.com/rknightion/grafana-cloud-agento11y-demo/blob/b36f0ea56710a6cdbfd9197090f83959c98e5f51/terraform/grafana-kg.tf),
[Knowledge Graph API](https://github.com/grafana/grafana-asserts-public-clients/blob/4852062f2e6bd6ba2a93805082589b1df57ed9ec/go/gcom/api_prom_rules_config_controller.go)
and [Tempo service graphs](https://github.com/grafana/tempo/blob/2f850d1ed8538de93a2db5bf4fe7282dd6b6e5f8/docs/sources/tempo/metrics-from-traces/service_graphs/_index.md)
define the recording rule and graph input. Knowledge Graph `631dfab7719b5c51961fe6c14aa66c31db98d5a4`
(`relationships_feo11y.yml`) joins the web app by its name and environment
when `asserts_source=app_o11y_servicegraph`. Limit that marker to the
frontend edge. Use the two endpoints' prefixed names and namespaces on
`traces_service_graph_request_total`, since an unprefixed service can denote
the server. The match desk has a single production environment. Apply that
value at both ends only within its cluster, namespace and service prefix.
The resulting `asserts:relation:calls` rule joins one frontend and five backend
edges. Cloud graph queries verified all six directions.

[Cloud metrics generation](https://grafana.com/docs/grafana-cloud/platform/knowledge-graph/configure/traces-metrics-generation/)
uses the v1 `TempoMetricsGeneratorConfig` resource. Source pins are Application
Observability `d33664cdf8432bc654648760a359e7821ec19d3b` (`OverridesService.ts`,
`types.spec.gen.ts`), Knowledge Graph `64c265c31710055dbc1c457c0ee147459b8b71f2`
(`resources.go`, `authz.go`) and Grafana `9502e146` (`ofrep/http_routes.go`).
A confirmed update requires the versioned writer alone, a matching revision
and the activation permission. A Cloud readback found both parent processors
enabled. The update path is covered by local HTTPS fixtures.

### Grot view checks

Cloud plugin and backend `b76004cd7667f10d181e811bd45b59a53a108d48`,
checked on 2026-12-14 against Agent Observability 1.39.0.
The ingest change since the experiment pin adds logging for unpriced models.
A missing rate still leaves cost unavailable. The relevant view sources
under `apps/plugin/src/` are unchanged.

- `coding-agents/{constants,tabs}.ts` define the eleven launcher names
  and the conditional Estimated spend tab. The pilot covers ten names.
  `agy` remains outside this filter. The SDK at
  `32584d787569931eda181a9381da5016290ea1ba` has no verified
  `oh-my-pi` adapter. All thirteen pilot profiles appeared in the
  general agent catalogue and a 24-hour Performance query.
- `agents/api.ts` and `components/agents/QualityTab.tsx` consume
  `query/agents/version-scores`. The match desk returned both pass and
  fail counts for one orchestrator version. The separate experiment report
  is the place to verify trial verdicts.
- `humanReview/api.ts`, `pages/ReviewQueuesPage.tsx` and
  `components/human-review/ReviewQueueFormModal.tsx` define the optional
  human review workflow. No human reviews are generated.

### Grot human review setup

Cloud revision `e9f098a428dc8a96bae332b525ed59dd1476e33f` (2026-12-14)
uses `apps/plugin/src/humanReview/{api,newQuestion,types,format}.ts`,
`components/human-review/NewQuestionForm.tsx`, `evaluation/api.ts`,
`constants.ts` and `pages/EvaluationPage.tsx` for the review queue
route, a boolean question and saved telemetry conversations. Under
`apps/plugin/pkg`, `rbac/rbac.go` and `plugin/resources.go` define the
data read, conversation read and evaluation write permissions.

Under `sigil/internal/eval/control`, `collection_service.go`,
`saved_conversation_service.go`, `human_review_queues.go`, `service.go`
and the collection, saved conversation and human review HTTP handlers
define the setup contract. Check `eval/collections`, `eval/evaluators`,
`eval/saved-conversations` and `eval/review-queues?view=configs`.
The question version is fixed. The collection ID identifies the queue.
Read back both distinct saved members, the rubric and the pending count
via `eval/review-queues/{collection_id}`. Keep ratings separate from
human scores. A setup action submits neither.
