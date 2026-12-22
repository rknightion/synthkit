---
title: Control Plane
description: Reference for the synthkit operator UI and HTTP control plane — endpoints, auth, and live runtime operations.
---

# Control Plane

synthkit embeds an operator control plane served on port **8088** (configured via `JSON_HTTP_ADDR`). It has two surfaces:

- **Operator UI** at `/control/ui` — a browser dashboard for live runtime management.
- **HTTP API** — a JSON API used by the UI, the Grafana Infinity datasource, and curl/automation.

With `CONTROL_TOKEN` set, every control route except sanitized `GET /control/readiness` and
minimal `GET /control/startup` requires
HTTP Basic auth. The sibling Infinity JSON host keeps only `/healthz` public. Loopback may remain
token-free; non-loopback exposure has an additional fail-closed acknowledgement gate.

## State vocabulary

These terms describe different points in the blueprint lifecycle:

- **Loaded** means the blueprint passed startup loading and is part of the running process.
- **Enabled** means a loaded blueprint is not in the control state's disabled list. It can be
  disabled or enabled live; this is not a YAML `enabled:` field.
- **Emitting** means the running blueprint has produced telemetry observed by the sink-status
  report. It is a runtime outcome, not a promise made by loading. The opt-in public probe field
  `blueprint_emitting` (see [Per-blueprint flags on the public probe](#per-blueprint-flags-on-the-public-probe))
  is a different, state-derived signal: enabled and scheduled to tick, not observed delivery.
- **Staged** means a custom upload or fetched git blueprint has been written to the staging area
  for a future restart.
- **Pending** means staged custom/git content differs from the startup manifest, so a restart will
  add, remove, or update loaded content.
- **Active** describes a runtime incident scenario currently applied to its qualified
  `blueprint/scenario` ID.

Use `GET /control/status` for sink readiness and per-blueprint emission, `GET /control/inventory`
for the live emission/cardinality inventory and safe query identity, `GET /control/health` for per-construct tick and
process health, `GET /control/diagnostics` for startup/load problems, and
`GET /control/blueprints/pending` for staged-versus-running changes. `GET /control/blueprints/staged`
lists staged custom/git blueprints.

---

## Operator UI

Open `http://127.0.0.1:8088/control/ui` (or the host's address if exposed).

### Managed console features

`CONTROL_MANAGED_FEATURES` optionally contains a JSON object such as
`{"blueprint_sources":"Managed by operator","custom_uploads":"Use the approved blueprint process","reset":"Contact the operator to reset"}`.
The only admitted keys are `blueprint_sources`, `custom_uploads`, and `reset`;
each value must be a nonempty reason. Unknown keys and malformed objects fail startup.
An empty variable or `{}` preserves the existing index response bytes.

The console disables remote-source add/fetch/delete controls, custom-upload
validate/save/delete controls, and reset respectively, and displays the configured
reason as text. Runtime metadata beside the base-path tags is HTML-escaped before
injection. Built assets are shared unchanged across configurations. This is
**presentation only**, not authorization: direct API reads and mutations remain
available under the existing authentication/exposure policy. Do not use these locks
as a security boundary. Compose passes the variable through its selected env file.

### Reverse-proxy prefix

Set `CONTROL_BASE_PATH=/x/y` for the external console URL `/x/y/control/ui/`.
The same UI build works at any configured prefix: the server inserts a trusted
`<base href="/x/y/control/ui/">` and API prefix `/x/y/control/` into the page.
Navigation, assets, deep links and the trailing-slash redirect use that prefix.
Empty (the default) keeps the existing `/control/ui/` and `/control/` URLs.

The prefix is a canonical absolute path, without a trailing slash, encoding,
empty segments, `.`/`..` segments, query or fragment. Only ASCII letters, digits,
`.`, `_`, `~` and `-` within segments are accepted. Invalid configuration fails
loading. `X-Forwarded-Prefix` and other request headers are never trusted; the
operator must configure the actual public prefix. This setting does not replace
the token/exposure requirements above.

A proxy can strip `/x/y` before forwarding `/control/` to synthkit, or preserve
the prefix when the host router mounts the control handler at `/x/y/control/`.
The handler strips a preserved prefix before dispatch, while injecting external
URLs for either proxy mode. Both ordinary and HA modes configure the base path
before serving and mount the handler at `CONTROL_BASE_PATH + "/control/"` as well
as `/control/` for stripping proxies. With an empty prefix, `/control/` is mounted
once. Do not apply `http.StripPrefix` a second time. The prefix is not a new
API wrapper: Infinity GET payloads and existing root-host routes are unchanged.

The UI provides:

- **Overview** — per-blueprint emission status, sink readiness strip, dry-run indicator.
- **Scenarios** — activate and deactivate named incident scenarios defined in blueprints.
- **Scaling** — set live workload pod counts within blueprint-declared bounds.
- **Failures** — ad-hoc failure injection (any mode, any target, any intensity).
- **Load** — master volume multiplier (scales the shape-driven synthetic volume across blueprints; the `ai_agent` workload is paused by `0` but not scaled by other values, see [Pausing volume with 0](#pausing-volume-with-0)).
- **Blueprints** — enable/disable blueprints; manage custom and git-sourced blueprints.
- **Constructs / Kinds** — toggle individual construct instances or all constructs of a kind.
- **Diagnostics** — load-time problems (skipped blueprints, dropped config entries).
- **Config** — redacted runtime config view.

The schema driving the UI (available modes, targets, scenarios, scalable workloads) is derived from the currently loaded blueprints at startup — it is never hardcoded.

With no `BLUEPRINT_NAMES` selection, the UI remains available in a distinct **Setup required**
state and states that no synthetic telemetry is emitted. The public readiness probe remains healthy
so the container does not restart-loop, while `live_ready` stays `false` until a selected blueprint
has completed its intended delivery lanes.

---

## Authentication

When `CONTROL_TOKEN` is set:

- All control reads except sanitized `/control/readiness` and minimal `/control/startup`, all Infinity data routes except
  `/healthz`, and every mutation require **HTTP Basic auth**: username `control`, password =
  `CONTROL_TOKEN`.
- A browser hitting a guarded route for the first time triggers Chrome/Firefox's native credential dialog.
- The Grafana Infinity datasource stores the password in `secureJsonData` and authenticates its
  server-side reads and `infinity` actions. Browser-direct (`fetch`) dashboard action buttons do not
  inherit datasource credentials; they use the browser's separate Basic challenge and therefore
  require a trusted HTTPS endpoint.

### Browser origins

Browsers may read and change `/control/` routes from the control plane's own origin. Another site
must be listed in `CONTROL_ALLOWED_ORIGINS` (comma-separated exact origins, for example
`https://my-stack.grafana.net`); otherwise it gets no CORS headers and its changes are refused
with `403`. This applies with or without `CONTROL_TOKEN`. It is needed for `fetch`-mode dashboard
action buttons that point at synthkit with `-write-base-url`. Command-line clients, the Infinity
datasource and `infinity`-mode actions send no browser origin and are not affected.

Enter each origin as `http://host[:port]` or `https://host[:port]`, without a path, credentials,
query, fragment or wildcard. A trailing slash is accepted. Invalid entries prevent startup. The
list defaults to empty; add only sites you trust to use the control plane. For Helm, set the
variable through `extraEnv`. The public readiness and startup probes have a separate
[browser reach](#per-blueprint-flags-on-the-public-probe). Demo setup routes have a separate
same-origin restriction.

When upgrading, add each site that makes cross-origin browser requests before restarting synthkit.
Otherwise its browser reads and actions will stop working. Listing an origin does not replace
`CONTROL_TOKEN` authentication or the exposure requirements.

If a reverse proxy rewrites the `Host` header and the console is served over plain HTTP, list the
console's public origin too.

For the mutation examples below, run this once in Bash or Zsh. When `CONTROL_TOKEN` is set it uses a
mode-0600 temporary netrc file, keeping the token out of process arguments. When the token is unset,
requests remain unauthenticated:

```bash
control_auth=()
control_netrc=
if [ -n "${CONTROL_TOKEN:-}" ]; then
  control_netrc="$(mktemp)"
  chmod 600 "$control_netrc"
  printf 'machine 127.0.0.1 login control password %s\n' "$CONTROL_TOKEN" > "$control_netrc"
  control_auth=(--netrc-file "$control_netrc")
  trap 'test -z "$control_netrc" || rm -f "$control_netrc"' EXIT
fi
```

!!! warning "Non-loopback startup is explicit"
    Direct runs evaluate `JSON_HTTP_ADDR`; Compose evaluates the exact interpolated
    `SYNTHKIT_BIND`. A non-loopback bind fails startup unless `CONTROL_TOKEN` is non-empty and
    `CONTROL_EXPOSURE_ACK` is exactly `trusted-network` or `tls-proxy`. Never send Basic
    credentials over untrusted plaintext HTTP.

```bash
# Example: uses the temporary netrc when CONTROL_TOKEN is set
curl -fsS "${control_auth[@]}" -X POST http://127.0.0.1:8088/control/load \
  -H "Content-Type: application/json" \
  -d '{"volume_multiplier": 2.0}'
```

---

## Check and configure a Grot demo stack

Use **Global controls > Grot demo setup** on a single live container.
Keep the console on loopback or behind an authenticated TLS proxy that
preserves the host. Anyone with the control password can request the setup
actions available to the server. Leave the following settings out on shared
consoles where that would be inappropriate.

- Set `CONTROL_TOKEN` to a private control password. Sign in as `control`.
- Set `GC_DEMO_GRAFANA_URL` to the stack's HTTPS origin and
  `GC_DEMO_GRAFANA_TOKEN` to a Grafana service account token for that stack.
  Keep it separate from ingestion credentials. Use only the permissions
  needed for the actions below. The token stays on the server.
- Configure OTLP and Agent Observability delivery for that same tenant.
  Use normal live mode with HA off. For browser events also configure Faro
  as described in the [match desk walkthrough](quickstart.md#grot-international-match-desk).

Choose **Check demo setup**. This reads the plugin tenant and endpoints,
guard inventory, Knowledge Graph onboarding and mapping, Cloud processor
settings and recent span and service graph series. It also looks for browser
events over 15 minutes and orchestrator generations among the first 100
agents. These checks need plugin and datasource read access. The queries
use the standard Cloud Prometheus and Loki datasource UIDs. An unavailable
read can mean insufficient access. A previous generation can remain visible
after emission stops. Use the walkthrough to check a fresh conversation.

| Action | Scope and verification |
| --- | --- |
| **Create guard** | Requires guard rule write access. Creates a postflight tool filter for `grot-guard-demo` only. Conflicting or overlapping policies block the action. |
| **Exercise guard** | Sends a fictional Read and Edit proposal to Cloud. Expect Read allowed and Edit denied. Open the rule's denied decisions for the last 24 hours in Agent Observability. No file, tool or model runs. |
| **Review redaction rule** | [Create a scoped redaction rule](#test-ticket-redaction) to mask a fictional match ticket. |
| **Test ticket redaction** | Submit one fictional lookup proposal. The probe checks the transformed arguments and never runs the tool. |
| **Apply mapping** | Requires an onboarded Knowledge Graph and recording rule write access. Creates `grot-matchdesk` for the `grot` namespace on `grot-sports`. Leave other writers idle during setup. The API has no conditional create. Check again after the graph refreshes. |
| **Prepare human review** | [Create a review queue](#prepare-human-review) for two fictional conversations. A presenter supplies the answers. |
| **Review reader feedback** | Requires two recent full-content match desk conversations. [Send one pair](#send-fictional-reader-feedback) of persistent fictional ratings. |
| **Review evaluation setup** | Check the destination and scope, then choose **Create evaluation**. Requires evaluator and rule write access. Creates only the missing parts of the match desk evaluation. |
| Cloud metrics generation | Review the stack name, current processors, additions and any collection restart. Confirm only if you intend to change the entire stack. Collection can increase usage and charges across all services. |

### Send fictional reader feedback

Leave this action off to send no feedback. With full fictional content
enabled, let the match desk serve a few requests. Choose **Check demo
setup**. Once two recent turns are available, choose **Review reader
feedback**, then **Send feedback**. This submits one thumbs up and one
thumbs down on different conversations. Both are synthetic user reactions.
They use no model, evaluator or human review queue.

The container remembers up to 32 sets of correlation IDs from successful
match desk exports. It can use turns from 15 seconds to 15 minutes old.
Switching to metadata only stops new candidates. Previously captured turns
remain eligible until they expire or the container restarts. The browser
cannot supply a target or a comment.

The Grafana account needs conversation and rating read access. The
delivery credential must allow conversation ratings. Before writing,
synthkit checks each stored orchestrator generation against the local
conversation, trace and span, confirms captured text and requires no
existing feedback. A delay in Cloud indexing can prevent confirmation.
It reads each rating back. An interrupted action can leave one or both
ratings in Cloud. Check **Conversations** before trying again. The next
action uses fresh candidates. Ratings persist after shutdown.

### Prepare human review

Enable full fictional content for the match desk. Wait until the setup
check finds two recent reader conversations from this process. Select
**Prepare human review**, check the destination and choose **Create review
queue**. The Grafana account needs Agent Observability data and conversation
read access and evaluation write access. Leave other setup writers idle.

Synthkit verifies both orchestrator generations, creates the human question
`grot_desk_review`, creates **Grot match desk review**, saves the two
conversations and adds them to the collection. It links the question to
that collection and checks for two pending reviews. Choose **Open human
review** to inspect them. Only a person should answer the question.

These resources persist. A later check recognises an existing queue,
including after a presenter has reviewed an answer. An incomplete inventory,
a conflicting name or an interrupted setup blocks creation. Check the
question, collection, saved conversations and queue in Grafana before
taking further action. Synthkit never resumes a partial setup or removes
existing items.

### Check answer length

The fictional desk allows 220 characters on a reader card. Cloud checks
every eligible user-visible chat answer from `grot-orchestrator` with the
`grot_desk_brief` regular expression. No model runs. Keep fictional content
enabled for this demo. Metadata alone cannot supply an answer to score.

Leave other writers idle during creation. The evaluator and rule are separate
writes. A partial setup can resume with a matching evaluator. A conflicting
definition, another rule referencing that evaluator, or an incomplete inventory
blocks creation. The check reads up to 500 evaluators and 500 rules.

Choose **Check demo setup** after new traffic arrives. The counts cover
up to 100 recent scores from this rule. An unavailable sample can mean
missing read access. Open the rule in Agent Observability to inspect the
answers. Both objects persist after shutdown. Disable the rule in Grafana
to stop scoring.

### Test ticket redaction

Choose **Review redaction rule** and check the destination before selecting
**Create redaction rule**. The rule `grot_redaction_demo` applies only to
`grot-redaction-demo`. It persists in Cloud. Conflicting rules or incomplete
inventories block setup.

Choose **Test ticket redaction**, then **Send ticket probe**. Cloud should
allow the fictional lookup after masking its ticket number. The console
reports **verified** only when Cloud replaces the number with `[REDACTED]`
and preserves the rest of the proposal. Open the rule in **Guards** and
check its redaction count. Allow time for metrics to arrive. The ten-minute
guard schedule continues to send only Read and Edit proposals.

### Keep guard decisions visible

For an unattended demo, check the stack, then choose **Start guard schedule**.
The first pair runs after ten minutes. Each pair checks the destination and
rule again before submitting the same fictional Read and Edit proposals.
The next interval starts after the pair completes. A busy interval is skipped.
Use **Check demo setup** to refresh the number of verified pairs. This count
excludes manual exercises.

A changed policy, timeout or unexpected decision stops the schedule. Check
the rule before restarting. **Stop guard schedule** works even if the Cloud
checks fail. It cancels an in-flight request but cannot retract a proposal
already delivered. Closing the browser leaves the schedule running. Restarting
the container turns it off. It is independent of the blueprint volume knob.

### Review Cloud settings

Prefer the [Cloud generator](https://grafana.com/docs/grafana-cloud/platform/knowledge-graph/configure/traces-metrics-generation/).
Keep local span metrics off when Cloud produces them. After confirmation,
synthkit checks the activation permission and writer flags, then updates
the existing versioned resource only if it still matches the preview.
It requires update access to that resource. With missing, mixed or unknown
writers, use the linked Grafana settings. Recheck after any failed action
before retrying. Stack changes survive container shutdown. To undo them,
review the scoped rule and mapping in Grafana and restore any processor
changes from your original settings.

The authenticated endpoints are `GET /control/demo-setup` and
`POST /control/demo-setup/{guard,exercise,redaction,exercise-redaction,start,stop,graph,evaluation,feedback,review,generator}`. Send an empty
JSON object for every action except `generator`. The generator action takes only
the `revision` string returned by the preview. Checks perform no writes.
The confirmed generator action alone can use a read-only POST to resolve
the active writer before updating. No action accepts a destination or
arbitrary rule body from the browser.

## Customer control dashboard

`synthkit-control-dash` generates the customer dashboard with `-action-mode fetch|infinity` and
`-ds-uid`. `fetch` is the default and preserves browser-direct POST actions. `infinity` sends each
POST server-side through the named Infinity datasource and requires both `-ds-uid` and
`-write-base-url`. Grafana's `vizActionsAuth` feature toggle must be enabled for Infinity actions;
see [Grafana's feature note](https://grafana.com/whats-new/2025-09-03-actions-authentication-with-the-infinity-data-source/).

In Infinity mode the control-plane credential is stored in the Infinity datasource, and
`-write-base-url` must be an absolute HTTP or HTTPS URL without credentials, a query or a fragment
that the datasource reaches. It must not end in `/control`; generated actions append `/control/...`.
Without `-write-base-url` in fetch mode, buttons POST to relative `/control/...` paths on Grafana's
own origin and work only when a reverse proxy on that origin routes `/control/` to the synthkit
control plane. Otherwise pass a browser-reachable `-write-base-url` and list the Grafana origin in
`CONTROL_ALLOWED_ORIGINS` ([browser origins](#browser-origins)). In `infinity` mode, plain HTTP
is acceptable only for the hop from Grafana through Private Data Source Connect (PDC), or from inside
the cluster, to a `ClusterIP` control-plane Service. Never expose the control plane over plain HTTP
across the public internet; use HTTPS elsewhere. Anyone who
can query the Infinity datasource can issue authenticated control POSTs and change load or scenarios, even without
viewing this dashboard or using its action buttons. Restrict datasource query access and dashboard
visibility to operators. Grafana's Viewer restriction on dashboard actions does not protect the
datasource from direct queries. The upstream contributor reported a Grafana 13.3 click-test through
PDC; synthkit's offline generation checks do not verify live action execution.

For an instructor console, pass `-layout control-plane -action-mode infinity` with `-ds-uid`,
`-prom-uid` and `-loki-uid`. The generated dashboard has status tiles, one Start/Stop card per
scenario, emitted-family impact charts for eligible target services, collapsed fleet controls and
a three-hour default range. `-folder` annotates its destination folder. Impact charts are omitted
when the target node has no matching emitted metric or log family.

## Endpoint reference

### Read-only (GET; authenticated when `CONTROL_TOKEN` is set, except startup/readiness)

| Endpoint | Description |
|---|---|
| `GET /control/ui/` | Embedded operator UI (SPA). Redirect from `/control/ui`. |
| `GET /control/startup` | Public boot-completion probe with only `started`; HTTP 200 when boot is complete, otherwise 503. No delivery or admission claim. See [Startup versus delivery readiness](#startup-versus-delivery-readiness). |
| `GET /control/readiness` | Public sanitized readiness probe: process, HTTP, blueprint counts, and state-writable boolean only. With `READINESS_BLUEPRINT_FLAGS=true` it also carries `blueprint_emitting`, one boolean per loaded blueprint name; see [Per-blueprint flags on the public probe](#per-blueprint-flags-on-the-public-probe). |
| `GET /control/schema` | Blueprint-derived schema: all modes, addressable targets, scenarios, scalable workloads, construct instances, declared causal resources with their bound consumers (`resources`, omitted when no blueprint declares one), and startup cost projections for explicit high-DPM blueprints. Add `?audience=customer` for a reduced view without operator-internal fields. |
| `GET /control/state` | Current control snapshot (volume multiplier, active scenarios, failures, scaling, disabled blueprints/constructs/kinds). |
| `GET /control/graph2otel/areas` | List the [controllable Graph2otel areas](#pause-a-graph2otel-area) for the loaded blueprints and their effective state. |
| `GET /control/status` | Sink readiness strip: `last_success_ms`, failure counts, dry-run flag, per-blueprint emission, Fleet Management health, persist health. |
| `GET /control/health` | Per-construct tick health and process metrics. |
| `GET /control/config` | Redacted runtime configuration (secrets replaced with `[redacted]`). |
| `GET /control/inventory` | Live emission and cardinality inventory per blueprint and construct. Each construct may expose a low-cardinality query identity: its explicit scope plus only the declared selectors needed to query it. Blueprint-scoped output has its `blueprint` selector; substrate output instead names its declared substrate identity and never gains a blueprint selector. A blueprint applied with `POST /control/blueprints/live` also carries `"live": true` and its `owner` label when one was given; other entries omit both fields. |
| `GET /control/diagnostics` | Load-time problems: skipped blueprints, dropped config entries, warnings. Errors first. |
| `GET /control/incidents` | Declared and runtime incidents with authoritative `active_now` flags. |
| `GET /control/blueprint?blueprint=NAME` | Raw YAML of a named blueprint (text/plain). |
| `GET /control/blueprint-schema` | Complete blueprint authoring schema derived from live Go types. |
| `GET /control/blueprints/staged` | Blueprints staged for the next restart. |
| `GET /control/blueprints/sources` | Configured git blueprint sources (token values are never included). |
| `GET /control/blueprints/pending` | Staged-vs-manifest diff driving the "restart to apply" banner. |

The root path `/` serves the Infinity JSON host. Every Infinity data route requires the same Basic
auth when `CONTROL_TOKEN` is set; only `/healthz` remains public.

### Mutations (POST / DELETE — guarded by CONTROL_TOKEN when set)

| Endpoint | Body | Description |
|---|---|---|
| `POST /control/load` | `{"volume_multiplier": 1.5}` | Set the master volume multiplier (0 to 100). Scales the shape-driven synthetic volume of every workload except `ai_agent`, which runs on its own `sessions_per_min` and only honours `0`. An explicit `0` pauses request-shaped volume, including `ai_agent` sessions; see [Pausing volume with 0](#pausing-volume-with-0). |
| `POST /control/scenarios` | `{"active_scenarios": ["bp/name", ...]}` | Full replacement of the active scenario list. Kept for backward compatibility; use the item operations for ordinary UI/client toggles. Each id must match a `blueprint/scenario-name` pair in the derived schema. |
| `POST /control/scenarios/activate` | `{"scenario": "bp/name"}` | Add one active scenario. Idempotent; validates the scenario against the derived schema. |
| `POST /control/scenarios/deactivate` | `{"scenario": "bp/name"}` | Remove one active scenario. Idempotent; validates the scenario against the derived schema. |
| `POST /control/scaling` | `{"blueprint/workload": 4, ...}` | Set live workload pod counts (merge into existing scaling map). Each target must be live-scalable within its blueprint-declared bounds. Node count cascades automatically via `fixture.DeriveNodes`. |
| `POST /control/failures` | `{"mode": {"enabled": true, "intensity": 0.8, "scope": "target"}, ...}` | Ad-hoc failure injection (merge). Unknown modes are warned but accepted — an intentional escape hatch for exercising modes not yet in the schema. |
| `POST /control/blueprints` | `{"disabled_blueprints": ["name", ...]}` | Full replacement of the disabled blueprint list. Kept for backward compatibility; use the item operations for ordinary UI/client toggles. |
| `POST /control/blueprints/disable` | `{"blueprint": "name"}` | Add one blueprint to the disabled list. Idempotent. |
| `POST /control/blueprints/enable` | `{"blueprint": "name"}` | Remove one blueprint from the disabled list. Idempotent. |
| `POST /control/graph2otel/areas` | `{"blueprint":"name","area":"exchange-config","enabled":false}` | [Pause or resume](#pause-a-graph2otel-area) one supported area on one loaded blueprint. |
| `POST /control/constructs` | `{"disabled_constructs": ["bp/kind:name", ...]}` | Replace the disabled construct instance list. IDs validated against the derived schema. |
| `POST /control/kinds` | `{"disabled_kinds": ["cloudflare", ...]}` | Replace the disabled construct-kind list. All instances of these kinds go dark. |
| `POST /control/chat-capture` | `{"metadata_only":true}` | Suppress recorded app messages in new batches. Pass `false` to restore each blueprint's setting. The switch survives a control reset and leaves coding fleets unchanged. |
| `POST /control/spanmetrics` | `{"span_metrics_blueprints": ["name", ...]}` | Full replacement of the opt-in list for synthkit's own span-metrics emission. Default OFF (defer to Grafana Cloud metrics-generator or Beyla). |
| `POST /control/incidents` | `{"blueprint": "...", "mode": "...", "target": "...", "at": "...", "for": "...", "intensity": 0.8}` | Create a runtime incident (server mints the ID). |
| `DELETE /control/incidents/{id}` | — | Remove a runtime incident by ID. |
| `POST /control/blueprints/custom` | `{"namespace": "...", "name": "...", "yaml": "..."}` | Validate the exact upload against the prospective bundled/custom/git set, reject identity collisions, and stage it for the next restart. The response names its effective namespaced runtime identity. See [custom-blueprints.md](custom-blueprints.md). |
| `DELETE /control/blueprints/custom?name=ns/name` | — | Remove a staged custom blueprint. |
| `POST /control/blueprints/live` | `{"namespace": "...", "name": "...", "yaml": "...", "owner": "..."}` | Apply one namespaced blueprint to the running process without a restart. `owner` is optional and opaque (at most 128 bytes, no control characters). The blueprint is validated against the running set and only then persisted and started; `200 {"status":"applied","blueprint":"ns/name","owner":"..."}`, `400` for invalid YAML, name or owner or an invalid Synthetic Monitoring check (or an SM construct with no checks), `409` naming the colliding claim (a running `ns/name`, including a re-apply, a substrate identity, or a Synthetic Monitoring probe declared with another region or coordinates) or `live blueprint limit reached (64)`, `404` when blueprint admin is not configured. Lanes emit within one construct interval. Synthetic Monitoring goes through the boot handoff: the apply publishes the running set's snapshot by compare-and-swap (`503` `sm_state_busy` while an `sm-provision` mutation is pending, `503` `sm_state_unavailable` when SM state cannot be read), and SM emits only when the stored registration covers this blueprint's exact checks and probes ([per-blueprint activation](synthetic-monitoring.md#per-blueprint-activation)), otherwise its construct is stripped until a provisioner apply and restart; other running blueprints are unaffected. See [custom-blueprints.md](custom-blueprints.md#apply-live-without-a-restart). |
| `DELETE /control/blueprints/live?name=ns/name` | — | Remove a live-applied blueprint and every lane and cumulative counter it owned, and forget its per-name control state (disable, scaling, runtime incidents and similar) in the same write; its Fleet Management collectors are unregistered on the next reconcile, while status and health rows remain until restart. Any name in the persisted live set is removable. For a skipped record whose name is now a running boot blueprint, DELETE drops only the live record and keeps that boot blueprint running with its settings. Removing a blueprint that declares Synthetic Monitoring does not republish the SM snapshot; the next restart (or HA leader failover) publishes one without its checks, and every other blueprint whose checks are unchanged keeps its registered SM ([per-blueprint activation](synthetic-monitoring.md#per-blueprint-activation)). `200 {"status":"removed","blueprint":"ns/name"}`, or `404` when the name was not live-applied (boot blueprints are not removable live). |
| `POST /control/blueprints/sources` | SourceView JSON | Upsert a git blueprint source. Token value never echoed in the response. |
| `DELETE /control/blueprints/sources?id=<id>` | — | Remove a git blueprint source. |
| `POST /control/blueprints/sources/fetch?id=<id>` | — | Trigger an immediate git fetch for a source. |
| `POST /control/blueprints/validate` | `{"yaml": "..."}` | Validate blueprint YAML in isolation for automation compatibility. Cross-blueprint collisions are checked by `POST /control/blueprints/custom` when Save stages the exact content. |
| `POST /control/reset` | — | Reset control knobs while preserving the recorded chat override. Live-applied blueprints keep running and stay persisted; remove them with `DELETE /control/blueprints/live`. Graph2otel area overrides are separate. |

Array-bearing mutation routes are replacements, not additive patches: submitting an array omits every
existing item not included in that request. For routine one-at-a-time scenario and blueprint
changes, use `/control/scenarios/{activate,deactivate}` and
`/control/blueprints/{disable,enable}` instead. The item routes are idempotent and avoid replacing
another operator's change.

---

### Startup versus delivery readiness

`/app/synthkit -startupcheck` makes a credential-free GET to `/control/startup` and succeeds
only on HTTP 200. The JSON body contains only `{"started":true}` or `{"started":false}`.
An unwired/incomplete boot predicate returns 503; an unstarted process or fatal initialization
failure cannot serve a successful probe. The endpoint is available at the root control mount
and the configured `CONTROL_BASE_PATH` mount, like readiness. POST is not supported.

In ordinary mode, startup means the existing fatal boot checks and runner/control construction
finished and HTTP is serving. In lease mode, the existing config/build/credential preflight
boundary must also have completed before the view is published. It does **not** require election,
a writable state volume, every selected source loading successfully, or a first event/ACK.
Existing fail-closed configuration and source-admission rules are not bypassed or redefined.
A degraded process that the existing startup rules allow to run can pass this check.

Both CLI probes use `JSON_HTTP_ADDR` directly (default `127.0.0.1:8088`, unspecified binds mapped
to loopback), without reading `-env` or starting telemetry. Both retain a five-second context
and four-second HTTP-client timeout. `-startupcheck` cannot be combined with another operating
mode or `-one-shot-deadline`.

Startup success is **not** ongoing liveness, delivery readiness, backend readback, state
writability, HA leadership/fencing authority, or source/custody admission. A selected
`DRY_RUN=true` process can finish boot while `-healthcheck` still exits nonzero and
`/control/readiness` reports `ready=false`, `live_ready=false`. A sparse live request lane has
no guaranteed first-event deadline: missing delivery must still hold readiness red. Do not raise
traffic rates, synthesize an event, disable a probe, or relax readiness to finish boot.

Older images do not recognize `-startupcheck`. Chart defaults retain the existing `-healthcheck`
for startup and readiness for compatibility with their pinned image. Only opt into a startup-only
command after verifying the exact compatible image; do not change readiness to this command or
claim that a successful startup probe makes a selected dry-run deployment live-ready.

### Delivery lanes in readiness

Readiness requires every `expected` lane of the
[delivery manifest](self-observability.md#delivery-manifest) to be live-ready. Each lane in
`readiness.lanes` of authenticated `GET /control/status` carries the manifest's freshness class as
`request_driven`, and the class decides what live-ready means:

| Lane class | Live-ready when | Fails readiness with |
|---|---|---|
| Scheduled (`request_driven: false`): constructs, workload metric and profile lanes | The last push succeeded and is no older than the slowest declared interval plus `SEND_BATCH_DEADLINE`, except where a binding declares a specific due operation | `delivery_not_attempted` without first delivery evidence, `delivery_error` on a current error, `delivery_stale` past the bound |
| Request-driven (`request_driven: true`): workload trace, log, Sigil and RUM lanes | The last push succeeded, however long ago | `delivery_not_attempted` before the first push, `delivery_error` on a current error; never `delivery_stale` |

A request-driven lane pushes only when requests were minted, so at a real low-traffic rate a
quiet period after a success is not evidence of a fault and keeps readiness green. Its first push
is still required: a request-driven lane that has never pushed holds readiness red, as above.
A lane fed by both a scheduled and a request-driven contributor is scheduled.
For legacy scheduled lanes, an explicit `SEND_BATCH_DEADLINE=0s` in ordinary mode
adds no readiness allowance. It does not disable the queue's partial-batch timer.

For the Teams network native log schedule, readiness requires the whole write containing the
Global IP phone policy from each enabled binding. Between polls it stays ready unless an actual
write fails. After the scheduled opportunity plus `SEND_BATCH_DEADLINE`, an absent or pending
write is stale. Startup or other logs cannot satisfy the policy, and a later complete policy
write from the same binding can recover it. A mixed lane must also meet the legacy freshness
bound using only the other bindings' delivery. Per-push fields remain diagnostic: a recent
push or HTTP 204 does not prove a required write completed or that a receiver accepted it.

### Per-blueprint flags on the public probe

`GET /control/readiness` is public so Docker can call it without credentials, and by default it
names no blueprint: it carries aggregate `blueprints.loaded`, `skipped` and `active` counts only.
When `CONTROL_TOKEN` is configured, an operator that does not hold it therefore cannot see per-blueprint
scheduling state.
`READINESS_BLUEPRINT_FLAGS=true` (default `false`) adds it to the public probe itself: whether
each loaded blueprint is enabled and scheduled to tick, not whether telemetry was delivered.

- **Off (default).** The response is byte-identical to the probe without this setting; a golden test
  pins the exact bytes. The setting is read once at startup.
- **On.** One field is appended after the existing ones:
  `"blueprint_emitting":{"alpha":true,"beta":false}`. The key is the blueprint's plain name and the
  value is a bare boolean, so nothing else can ride along per blueprint: no reason, error, path,
  lane, source or secret. The object is `{}` when nothing is loaded and keys are sorted. The HTTP
  status, `ready` and `reason_codes` are unchanged by the flags. `GET /control/status` is unchanged.
- **What `true` means.** The blueprint is loaded (skipped blueprints are not loaded, so they are
  absent, not `false`) and is not in the control state's disabled list; at least one of its schema
  constructs is enabled, meaning its kind is not in the disabled kinds and its `blueprint/kind:name`
  key is not in the disabled constructs; and the process is in a state that runs ticks: running, serving HTTP, not in setup mode, leading when HA is enabled (a
  standby reports all `false`), and with no HA bootstrap or transition outstanding. It is a
  statement about control state, not an observation of delivery. Sink health stays in `ready`,
  `live_ready` and `reason_codes`, and a blueprint in `DRY_RUN` reads `true` while `live_ready` is
  `false`. For observed push history use authenticated `GET /control/status`.
- **Naming decision: plain name.** Options were the plain name, an opaque or hashed id, or not
  exposing blueprints. A blueprint name is topology and can carry operator meaning, so listing it
  weakens the sanitized-probe contract on purpose, and only when the operator opts in. An unsalted
  hash of a short, guessable name hides nothing, while a keyed id needs a new secret and gives the
  consumer a mapping to maintain, which defeats the purpose of reading the probe without
  credentials. The operator chose the names and is the one enabling the setting, so the plain name is
  the honest option: enabling it publishes the names of loaded blueprints to anyone who can reach the
  port. Expose the port accordingly, for example only on a trusted network or behind a proxy that
  limits `/control/readiness`. A test pins that keys are plain loaded names and that names in the
  disabled list but not loaded never appear.
- **Browser reach.** `/control/readiness` and `/control/startup` echo any request `Origin`. With
  the setting on, a web page opened in a browser that can reach the port can therefore read the
  blueprint names cross-origin, not only a process on that network. A trusted-network exposure must
  account for that, for example by keeping the port off networks that run untrusted browsers or by
  limiting `/control/readiness` at a proxy. CORS behaviour is unchanged by this setting.
- **Limits of the construct test.** It reads the control schema's construct list, which has no
  workloads: workloads are not enabled or disabled per instance and keep ticking while the
  blueprint is enabled. A blueprint that declares workloads and whose constructs are all disabled
  therefore reads `false` although its workloads still run. A loaded blueprint with no schema
  constructs at all keeps its blueprint-level state, since the construct test cannot judge it. With
  no schema source configured the construct test is skipped for every blueprint and only the
  blueprint-level conditions apply. Use authenticated `GET /control/inventory` for what a
  blueprint actually produces.

## Common operations

### Verify a selected blueprint without container shell access

Use the control surfaces in this order: `/control/readiness`, authenticated `/control/status`,
`/control/diagnostics`, `/control/inventory`, and `/control/health`. The status payload names a
blocked delivery lane; diagnostics names a rejected blueprint or load problem; health names a
failing construct tick. The X-ray view renders the same inventory, including each construct's
scope and safe query identity, so a blueprint-scoped family can be queried with its declared
`blueprint` selector while a substrate family is queried by declared substrate identity.

After readiness, wait two declared emission intervals plus the delivery deadline before treating a
missing declared signal class as evidence. Use the inventory's exact metric names and query identity
instead of inventing a hand-maintained mapping. Logs and traces are checked by their listed source or
service identity in the same bounded window. A `200` from a mutation only proves that control state
changed; the before/after emitted-data observation remains a separate acceptance check.

### Pause a Graph2otel area

In the console, open the loaded blueprint and use its Graph2otel area switch. The console and
API use the same authenticated operation. `GET /control/graph2otel/areas` lists the supported
blueprint and area pairs. `POST` to the same path with one exact pair and an explicit `enabled`
boolean. The response describes that pair only. Repeat the same desired value after a lost response,
or read it back; do not use the request as a toggle. If a live blueprint is removed and re-added,
refresh the list before changing it again: names address the binding loaded at request time.

An area controls publication for part of one synthetic tenant. Use the list from the running
process as the source of truth: an area is selectable only if the loaded blueprint actually
builds an emitting projection for it. The switch does not enable families that were left off.

- `teams-calls-voice` groups the configured call records, call metrics, PSTN and Direct Routing
  reports, and auto attendant and call queue analytics and Admin inventory. It also supports a
  blueprint that emits only call metrics. It does not include Teams Phone inventory.
- The other controls are `entra-signin` (Entra sign-ins and Graph activity), `exchange-config`
  (Exchange configuration), `teams-phone` (Teams Phone inventory) and `m365-teams` (Teams census
  and usage). These are independent of the calls and voice control. Teams Network and its
  readiness witness, M365 service health and the process-wide exporter writer are outside these
  area controls. Collector telemetry shared with a still-enabled area can continue.

`requested_enabled` is the accepted intent. `pending` means the exporter has not yet applied
that intent at an eligible tick. `effective_enabled` also accounts for existing blueprint,
kind, construct and leadership gates; `blocked_by` explains an applicable gate. The switch uses
normal exporter admission and cadence; the request does not trigger an export. Neither the API
response nor the console state confirms that a sink received data or a dashboard updated.

- **Off:** From the next eligible exporter tick, the area sends no new records or points, even
  for late rows or rows that were already due. The simulated source keeps running; pausing does
  not count as a source failure. Ticks already admitted and writes already queued or in flight
  follow the existing delivery policy. Off does not delete history or mark old samples stale, so
  lookback, range queries and tiles can still show earlier data.
- **On:** When the exporter applies a change from off to on, it can publish current, usable values
  such as Direct Routing effectiveness and call queue answer and abandon shares without waiting
  for another report poll. That tick allows one bounded set of fresh synthetic rows and current
  inventory observations, using only eligible input from the configured families. Repeating an on
  request does not create another set. Missing input or an empty route can yield no rows. Fresh
  summaries use the rows actually accepted for them, not a stale ratio or an invented denominator.
  Cumulative counters and histograms retain their start times and increase only for observations
  accepted for publication while on, including eligible fresh rows.

The override is temporary. Restart, HA promotion or removal and re-add starts from the blueprint
again. Change the blueprint declaration when the area must remain off across those boundaries.

#### Source times on switch-on

For demos, switching on the Teams calls and voice area or the Entra sign-in area can generate
just-completed synthetic calls, voice activity, sign-ins or Graph activity. Their source event times
fall within the five minutes before the model time of the exporter dispatch that applies the
off-to-on change, not the time of the switch request. A call and its related streams, phone
reports and voice legs keep consistent times and joins. New queue rows describe a separate observation, not activity replayed
from the running queue. If no activity qualifies, there may be nothing new to show.

Only this new activity bypasses the usual publication lag and poll timing rules. It does not
complete an ordinary poll or change ordinary rates, schedules or which sources feed each metric.
Ordinary rows that become due on the same tick can still be published with their original source
times. Switching on does not replay or restamp old or suppressed rows. The five-minute window
describes modelled event time, not observation time, ingestion latency or when a dashboard tile
updates.

Exchange configuration and Teams Phone inventory are current observations, not new source events.
Their object dates are unchanged. M365 Teams can publish a current census, but usage rows still
carry their
[source report date](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-m365-teams.md#usage-report-clocks-and-gaps).
If that date has already been collected, even while off, switching on does not send those rows
again. A report with a new refresh date is still source-dated and can fall outside a recent
dashboard window.

### Activate a scenario

```bash
curl -fsS "${control_auth[@]}" -X POST http://127.0.0.1:8088/control/scenarios/activate \
  -H "Content-Type: application/json" \
  -d '{"scenario": "mine/db-pressure"}'
```

Scenarios are identified as `blueprint-name/scenario-name`. Item activation/deactivation is safe when
another client may be changing a different scenario at the same time. To intentionally replace the
whole list (including deactivating all scenarios), use `POST /control/scenarios` with
`{"active_scenarios": []}`.

### Scale a workload live

```bash
curl -fsS "${control_auth[@]}" -X POST http://127.0.0.1:8088/control/scaling \
  -H "Content-Type: application/json" \
  -d '{"mine/mine-api": 8}'
```

Node count cascades: the k8s cluster and EC2 construct both re-derive their node counts via `fixture.DeriveNodes` so the substrate stays consistent. Scale-down retires old pod and node series automatically (`state.DropWhere`).

### Inject a failure ad-hoc

```bash
curl -fsS "${control_auth[@]}" -X POST http://127.0.0.1:8088/control/failures \
  -H "Content-Type: application/json" \
  -d '{"connection_saturation": {"enabled": true, "intensity": 0.7, "scope": "mine-db"}}'
```

### Check sink readiness

```bash
curl -fsS "${control_auth[@]}" http://127.0.0.1:8088/control/status | jq '.sinks[] | {sink, last_success_ms, failures, last_acknowledgement}'
```

`dry_run: true` in the response means no live push is happening regardless of sink health — re-check `DRY_RUN` in your `.env`.

`last_acknowledgement` distinguishes protocol acceptance, partial rejection and unverified or
deferred outcomes. HTTP transport success alone is not a durable checkpoint receipt or backend
readback. For a split [native OTLP log write](https://github.com/rknightion/synthkit/blob/main/ARCHITECTURE.md#native-otlp-log-request-limits),
readiness can report `delivery_error` even while `last_acknowledgement` says `accepted`: the
receipt can belong to an earlier part and the rest may not have been sent. Check the lane error
and queue loss as well as the request receipt. Queue loss counts source envelopes removed after
a failed write, not rejected log records. See [checkpoint foundations](checkpoint-foundations.md)
for acknowledgement units and current limits.

### Boost volume temporarily

```bash
curl -fsS "${control_auth[@]}" -X POST http://127.0.0.1:8088/control/load \
  -H "Content-Type: application/json" \
  -d '{"volume_multiplier": 3.0}'
```

### Pausing volume with 0

`volume_multiplier` accepts 0 to 100. An explicit `0` is applied as a multiplier of zero: it is
never read as unset (full volume) and never rejected with a `400`:

- **Scaling.** The multiplier multiplies the shape factor (diurnal, weekly and environment
  weight) that volume-shaped series draw on, so at `0` that factor is exactly `0`, below the
  deepest overnight trough, and series computed as a multiple of it read zero. The `web_service`
  and `app` workloads treat exactly `0` as a pause instead of settling at their `off_peak_rps`
  floor or the one-call keep-alive of a prod trough, and the `ai_agent` workload mints no
  conversations at `0` (see below):
    - no requests are minted, so no correlated traces, logs or RUM events are produced, and the
      derived span, RED and service-graph call counts, including the Beyla lane's, add nothing;
    - no Pyroscope profile samples are pushed;
    - an `app` node's spec metrics (inline or from a profile) change as follows. Counters and
      histograms observe nothing and stay flat at their last value. A gauge whose value is a
      shape value reads `0`. A gauge with any other value (const, normal or a range) describes
      the process itself and keeps emitting, which today means `go_goroutines`,
      `node_process_resident_memory_bytes`, `node_eventloop_lag_seconds` and
      `nodejs_eventloop_lag_seconds` from the catalog profiles plus any such gauge a blueprint
      declares. Constant `target_info` identity series also keep emitting.

  Any non-zero value, such as `0.01`, scales exactly as before. The `ai_agent` workload is driven
  by its own `sessions_per_min` and no non-zero value scales it; at `0` it mints no conversations, so
  no sessions, generations, workflow steps, scores or spans are written and its `gen_ai` metrics
  hold their last cumulative value on both the Prometheus and native OTLP lanes. The
  `k8s_profiling` construct pushes no cluster profiles at `0`. Constructs
  whose series are not scaled by volume, such as inventory gauges, keep emitting. It is a volume
  pause, not a process or blueprint stop.
- **Unset is different from 0.** A control snapshot that has no `volume_multiplier` key means `1.0`,
  as does a fresh store. A persisted `0` reloads as `0` after a restart; a negative persisted value
  is treated as corrupt and falls back to `1.0`. `POST /control/reset` returns to `1.0`.
- **Upgrade note.** Before this behaviour, a persisted `0` (in the file store or an HA state
  backend) was read back as the unset default and ran at full volume. After upgrading, such a
  persisted `0` pauses volume on the next start. Check `volume_multiplier` in
  `GET /control/state` if an old snapshot may hold a `0` you did not mean as a pause, and post
  `{"volume_multiplier": 1}` to restore it.
- **Readiness.** `GET /control/readiness` is unchanged at `0`: volume is not an input to `ready`,
  `live_ready` or `reason_codes`. `blueprint_emitting` is also unchanged: it reports scheduling
  state (see [Per-blueprint flags on the public probe](#per-blueprint-flags-on-the-public-probe)),
  so a loaded, enabled blueprint stays `true` at `0` because it still ticks. Read the live
  multiplier from `GET /control/state` (`volume_multiplier`) or the `synthkit_volume_multiplier`
  self-observability gauge, and restore volume with `{"volume_multiplier": 1}`.

---

## Disabling kinds at startup

`POST /control/kinds` needs a running process, so the first tick has already gone out by the time it
is called. To keep a kind dark from the first tick, set `STARTUP_DISABLED_KINDS` to a comma-separated
list of bare construct kinds (see [configuration.md](configuration.md)):

```bash
STARTUP_DISABLED_KINDS=synthetic_monitoring,fleet_management
```

The setting is generic: any construct kind the catalog registers is valid, whether or not a selected
blueprint declares it, so setup mode and a partial boot set accept the same value. A kind the catalog
does not register (a typo) fails startup with an error naming it, using the same kind check as
`POST /control/kinds`.

**Precedence.** The effective `disabled_kinds` at boot is the list persisted in the snapshot at
`CONFIG_SNAPSHOT_PATH` (or the Kubernetes control document) **unioned** with the startup list. The
union is written back through the ordinary state mutation path and applied before the first tick, so
`GET /control/state` reports the effective list from the first request. With HA enabled, only the
leader writes it, during activation.

- `POST /control/kinds` still **replaces** the whole list and persists the replacement. A replacement
  that omits a startup kind re-enables it for the rest of the run, except `synthetic_monitoring`: its
  lane was removed from the process at startup, so omitting it does not restore the lane (see below).
- On the next restart the startup kinds are added again on top of whatever was persisted, so removing
  a kind from the live list never outlives a restart while the variable still names it.
- Removing a kind from `STARTUP_DISABLED_KINDS` does not re-enable it while the snapshot still
  lists it: replace the list with `POST /control/kinds` first.
- `POST /control/reset` clears the list along with the rest of the state for the rest of the run; the
  next restart adds the startup kinds again.

Disabling a kind stops its construct ticks, so no series of that kind is pushed. Two kinds also have
a side effect outside the tick:

- `fleet_management`: while the kind is disabled, at startup or through `POST /control/kinds`, the
  Fleet Management controller is suspended. It makes no request of any kind: no registration, no
  heartbeat and no unregistration. Collectors an earlier run or earlier heartbeats registered stay
  registered (they simply stop heartbeating), and enabling the kind again resumes heartbeats.
  Disabling the kind never unregisters anything (ordinary roster shrinkage while the kind is enabled
  still does; teardown is the explicit `-fleet-unregister` path, and `-fleet-unregister-owned`
  removes everything the ownership ledger records). See
  [fleet-management.md](fleet-management.md#disabling-fleet-management-from-the-first-tick).
- `synthetic_monitoring`: the lane is removed before the provisioning handoff, as an unregistered lane
  is, so the provisioner's snapshot is removed (an empty lane set invalidates any prior one) and
  `sm-provision` refuses to run with "private snapshot is unavailable or invalid"; nothing is registered
  with the Synthetic Monitoring API. The kind stays valid in `POST /control/kinds` and listed in `/control/schema` kinds,
  so re-posting the list `GET /control/state` returned works. Because the lane no longer exists in the
  process, a replacement that omits `synthetic_monitoring` does **not** bring it back: it stays absent
  until the variable is removed and the process restarts.

---

## State persistence

Control state (volume multiplier, active scenarios, scaling, disabled blueprints/constructs/kinds, and the live-applied blueprint set with its owner labels) persists across restarts in the snapshot file at `CONFIG_SNAPSHOT_PATH`. The file is written lazily on the first mutation — it is normal for it not to exist on a fresh deploy.

State is **not** written on a clean shutdown (it is already in the file from the last persisted mutation). A [Graph2otel runtime area override](#pause-a-graph2otel-area) never writes the snapshot.

!!! note "Security note for shared-use deployments"
    The owner-only control-state snapshot persists operational state and a private git source's
    `token_env_var` name only. The resolved PAT is read from the process environment at fetch time
    and never serialized. Exclude the snapshot from untrusted backups because its operational
    metadata can still be sensitive.

---

## See also

- [incidents.md](incidents.md) — declaring and triggering incident scenarios in blueprints
- [custom-blueprints.md](custom-blueprints.md) — uploading and managing custom blueprints
- [configuration.md](configuration.md) — `CONTROL_TOKEN`, `CONTROL_EXPOSURE_ACK`, binds, and state paths
