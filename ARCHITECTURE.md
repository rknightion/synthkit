# synthkit — architecture (frozen seams)

synthkit is a general-purpose, composable synthetic-telemetry generator: a **catalog** of
accurately-shaped construct + workload modules (each emits the REAL metric/label/field names of the
technology it models) and a **composition layer** where a declarative YAML **blueprint** assembles
them with config. Zero coupling between constructs; zero coupling from any construct back to any
blueprint. A newcomer authors a new blueprint in one YAML file touching no construct code; deleting
that file affects nothing else.

Repository guidance is canonical in [`AGENTS.md`](./AGENTS.md); [`CLAUDE.md`](./CLAUDE.md) is the
Claude Code import adapter. Keep operational instructions there, separate from this architecture
contract.

Provenance: mechanics and signal shapes are lifted from a proven private generator (the "predecessor");
every construct's signal contract is reproduced byte-exact in the [`signals/`](./signals/) catalogue (indexed by [SIGNALS.md](./SIGNALS.md)) with
citations. The predecessor's coupling anti-patterns (scenario policy matrix, env fold layer, positional
nonces, global self-registration) are deliberately inverted here — see Invariants.

## 1. The three tiers

```
BLUEPRINT (YAML)            the recipe AND the wiring layer: a bill-of-materials of construct +
   │                        workload INSTANCES with config. The ONLY place blueprint-specific
   │ load → validate →      config lives. Resolves shared identity ONCE (EC2↔EKS node, DB↔cloud).
   │ resolve fixtures
   ▼
COMPOSITION ROOT (runner)   instantiates the BoM via the explicit registry, builds the
   │                        per-blueprint ledger + scoped sink writers, runs the two-cadence
   │ Build(cfg, fixtures)   scheduler, routes signals to sinks.
   ▼
CONSTRUCTS ⊥ WORKLOADS      isolated modules. Constructs render infra telemetry from config +
                            fixtures. Workloads mint/project correlated request telemetry via the
                            ledger. Neither knows blueprints or each other exist.
```

## 2. Frozen seams (selected interfaces — `internal/core`, `internal/ledger`, `internal/fixture`)

### Construct

```go
type Construct interface {
    Kind() string                  // registry key, snake_case ("coredns", "rds")
    Signals() []SignalClass        // Metrics | Traces | Logs | RUM | PyroscopeProfiles | OTLPMetrics | OTLPLogs | Sigil — framework only asks for these
    Interval() time.Duration       // default cadence; metric lanes use the 60s floor unless high_dpm opts in
    Tick(ctx context.Context, now time.Time, w *World) error
}

type ConstructReg struct {
    Kind      string
    Doc       string
    Scope     Scope                              // ScopeBlueprint | ScopeSubstrate (see §5)
    NewConfig func() any                         // pointer to the kind's YAML config struct
    Build     func(cfg any, fx *fixture.Set) (Construct, error)
}
```

### Workload

```go
type Workload interface {
    Kind() string
    Name() string                  // instance name from the blueprint ("acme-api")
    Signals() []SignalClass
    Interval() time.Duration
    Minter() ledger.Minter         // contributes request volume to the blueprint's ledger
    Tick(ctx context.Context, now time.Time, w *World) error                       // metric lane
    ProjectBatch(ctx context.Context, now time.Time, w *World, batch []*ledger.Request) error // trace/log/RUM lane
}

type WorkloadReg struct {
    Kind      string
    Doc       string
    NewConfig func() any
    Build     func(cfg any, b Binding) (Workload, error)   // Binding = resolved cluster + call targets + optional RUM sink
}
```

### Agent declaration and rating vocabulary

`core.WorkloadReg.AgentDeclarations(cfg, Binding)` is a pure structural callback over
fully decoded/defaulted config and resolved per-instance wiring after fanout. It returns
fresh, deterministic `core.AgentDeclaration` claims: actual service identity, producer mode,
producer-owned hook policy, request-model pairs and effective projected child names. It must
ignore runtime collaborators and never build, mint, sample, perform I/O or mutate state.
These claims contain no destination, credentials, receipts or wire YAML schema; discovery and
runtime admission/injection remain separate composition-root work.

The composition root's `registrationAgentDeclarations` collects these canonical callbacks over
the full selected post-fanout set, without activity, producer-mode or sink filtering. Inactive legacy
agents retain their effective native child names; workloads without agents provide explicit empty
coverage. Discovery and Build share `structuralWorkloadBinding`; Build adds runtime collaborators
separately. Collection preserves declaration origins and child structure, copies returned slices
and returns no usable partial result on error. It establishes neither runtime custody nor admission.

`core.Binding.GenerationStages` consumes the frozen `sigil.GenerationStages` interface;
`core.Binding.Ratings` consumes `sigil.ConversationRatingWriter`. The latter accepts a
conversation ID separately from the SDK-shaped `ConversationRatingInput` body (good/bad enum,
rating ID, optional comment, metadata, generation ID, rater ID and source). Concrete adapters
own validation, bounded authenticated transport and acceptance checks. These declarations
install no callbacks, transport, lifecycle or executor, and rating acceptance proves neither
generation delivery/readback nor durable custody.

**Workload kinds — when to use which:**
- **`web_service`** — a SINGLE service: a browser→backend→DB hop tree with the gen_ai / RUM / Beyla
  lanes. The simple, common case.
- **`app`** — a blueprint-declared service GRAPH of typed nodes (`services:`), each emitting its OWN
  custom telemetry via the DSL. ONE request-flow workload mints at the entry node and projects ONE
  trace across the whole graph (the runner dispatches by the single `req.Workload`, so a graph node
  is NOT its own `Workload`). Reach for `app` when you need multiple distinct backend services each
  with their own (possibly custom) metrics/logs/spans, per-service incident targeting, or per-service
  scaling; use `web_service` otherwise. The two kinds may COEXIST in one blueprint (the core
  correlated flow as an `app`; simpler/peripheral services as standalone `web_service`).
- **`ai_agent`** — correlated coding-agent sessions, turns, model calls and evaluations, with
  optional Sigil generation ingest. See [workloads](docs/workloads.md).

The single-process `-agent-otlp` option accepts only OTLP metrics, logs, traces and
native Agent Observability ingest. The runner checks declared signal classes on
load. An `ai_agent` fleet with `otel.only` omits remote write and requires native
metrics and no legacy evaluations. Optional client logs and counters use the same
turns as the launcher, with separate cumulative client state.

The `app` service-node + the custom-telemetry DSL are mechanic-lib seams (`internal/telemetryspec`,
a peer of `internal/cw`/`internal/genai`; NO OTel SDK — metrics via promrw final names, spans via
the hand-encoded OTLP seam):
- `ServiceNode{Name, Type, Runtime, Entry, Replicas, Profiles, CustomMetrics, Metrics, Logs, Spans, Calls}` — a
  typed graph node. `Type` selects span semantics from a registry with a DEFAULT FALLBACK
  (frontend/web/grpc/worker/job/stream/gateway/db/cache/llm/agent/tool/workflow/retrieval). Node
  names are UNIQUE within a graph; the node identity is AUTO-STAMPED on every series/stream/span
  before author labels (so two nodes sharing a profile never collide).
- `telemetryspec.{MetricSpec,LogSpec,SpanSpec}` built from `ValueModel` one-of value generators
  (`const`/`const_str`/`enum`/`int_range`/`float_range`/`normal`/`bool`/`shape`/`ref`). `shape` is
  driven by the incident engine (incident-responsive values); its optional metric-only
  `incident_value` endpoint preserves the legacy calculation when omitted. See the
  [canonical value-model guide](docs/workloads.md#telemetry-dsl) for interpolation, scope,
  pause and scheduled-intensity caveats. `ref` pulls a correlation field (the request-correlation glue). A load-time CAPABILITY MATRIX enforces: a high-card `ref` is legal ONLY in a
  log body / span attribute (never a label/stream-label); a label source must be
  `const`/`const_str`/`enum` with a stable, total domain (I32 determinism, I40). The canonical
  high-card key set lives in `internal/highcard`, shared by the loki + promrw sinks AND the DSL — so
  they agree by construction.
- `Profile` — a named bundle of specs; the catalog ships generic, real-named templates
  (`internal/telemetryspec/profiles`), composed onto a node by name and/or extended inline.
- `app` service-node `custom_metrics` is the narrow sourced, blueprint-owned metric-name surface,
  distinct from catalog profiles and legacy inline `metrics`. Each declaration requires a nonblank
  configuration-only `source` citation for its name, unit and label dimensions; presence validation
  does not authenticate that citation. Source text never reaches the wire. Labels remain bounded
  and low-cardinality, with high-cardinality keys and node-identity overrides rejected. At workload
  Build, each custom declaration must own its instrument name and full Prometheus family per node
  (a histogram also reserves `_bucket`, `_sum`, `_count`); conflicts with profiles, legacy metrics or
  other custom declarations reject even with different labels, units or bounds. Legacy-only
  admission is unchanged. See [the canonical custom-metric guide](docs/workloads.md#blueprint-owned-custom-metrics)
  for value models, cumulative semantics and additive native OTLP mirroring.
- spanmetrics/service-graph stay metrics-generator-DERIVED; `app` honors the per-blueprint
  `EmitSpanMetrics` opt-in IDENTICALLY to `web_service` (synthesizing them from its own graph only
  when a tenant's metrics-generator is off).

### World (handed to every Tick/ProjectBatch)

```go
type World struct {
    Shape   *shape.Engine    // diurnal plateau × weekly × noise × incidents
    Metrics MetricWriter     // pre-scoped: stamps the blueprint label iff ScopeBlueprint (clone-before-stamp)
    Logs    LogWriter        // Loki 3-tuple; sink ASSERTS no high-card stream label
    Traces  TraceWriter      // OTLP ResourceSpans
    OTLPMetrics OTLPMetricWriter // optional native ResourceMetrics
    OTLPLogs OTLPLogWriter       // optional native ResourceLogs
    Sigil SigilWriter           // optional AI generation ingest
    Pyroscope PyroscopeWriter // Pyroscope profile series (hand-built pprof); span profiles via ActiveFor (workload-lane only)
    Ledger  *ledger.Ledger   // workloads only; constructs receive nil and never read it
}
```

Writers are nil for classes the instance did not declare in `Signals()`.

### Ledger (request-correlation spine; `internal/ledger`)

```go
type Minter interface {
    Workload() string
    Mint(now time.Time, tickSec float64, eng *shape.Engine) []*Request  // volume × tickSec/30 (cadence-invariant)
}

func (l *Ledger) Mint(now time.Time) []*Request                     // master clock only; RETURNS the batch
func (l *Ledger) Active(now time.Time, window time.Duration) []*Request
func (l *Ledger) ActiveFor(workload string, now, window) []*Request
```

`Request` carries `Correlation{CorrelationID, TraceID, SpanID, BrowserSpanID, SessionID, RequestID}`
plus identity dims (Workload/Env/Cluster/Route), timing (`Start` = windowing key,
`RenderStart() = Start − Duration − RenderOffset` = span-timing base — traces are BACKDATED to
completion so they END at ~Start ≈ now, matching real spans that export on completion), and facts
(Outcome/StatusCode/Calls/BrowserOrigin). **Only the ledger mints request-scoped IDs.**

Each `ai_agent` minter gets a fresh ledger run ID. It scopes request correlation
so restarting a container cannot replay earlier conversations. Model selection,
turn counts, token use, delegation, failure draws and evaluation sampling use
the separate stable session and generation seeds. Neither seed is exported.

`ledger.NewEventGUID()` is the sanctioned route for a construct that needs a fresh,
GUID-shaped ID for a synthetic event. It returns a lowercase UUIDv4 without a workload,
cluster, seed or `World.Ledger`. Mint once per logical ID when creating the event, then
reuse it wherever that event is projected. Use these IDs in fields or attributes only,
not Mimir labels or Loki stream labels (I14). Stable inventory IDs remain separate.

This helper does not replace workload correlation. The `app` minter keeps trace,
session, request and cross-system join keys fresh even when rebuilt with the same
binding and tick. Only its trace-local root span ID keeps the existing seeded frame.

### Fixtures (`internal/fixture`) — the shared-identity vocabulary

`Env`, `Cloud{AccountID, Region, VpcID, NATGatewayIDs}`, `Cluster{Name, Nodes, Workloads,
K8sMonitoring}`, `Node{InstanceID, Hostname, PrivateIP, InstanceType}` (THE EC2↔EKS identity),
`DB{Name, ServerID, InstanceKey, Queries}` (THE dbo11y↔cloud identity), `Cache`, `CallTarget`,
`Set` (the bundle handed to Build). All identity is deterministic via `fixture.Sum/HexID/...`
helpers seeded from `"<blueprint>:<path>"` strings — same blueprint, same identities, every run.
This package is frozen like an interface; changes are a wiring event.

`gpu_compute` adds canonical physical GPU pools, racks/trays, NIC attachments,
storage clients and scheduler worker plans to this vocabulary. Bare-metal nodes
carry declared `Node.Capacity`; bound `GPUNode.Node` points to the final cluster
node element. Static inventories do not scale with workload replicas. Physical
identity derives from seed and named declaration/ordinal, never collector choice.

`GPUAllocationPlan` and `GPUOperatingPoints` are the shared pure ownership and
configurable synthetic-physics seams. Snapshots carry private topology origin;
matching keys or deserialization cannot establish provenance. Released allocations
lose pod/memory attribution but powered GPUs retain idle watts. Consumers must not
choose independent utilization or GPU/node/rack power formulas. Shared fault
coverage is mode-specific graph reachability; enabled consumer-local collection
failures use exact selected-entity membership and never change shared physics.

`GPUConstraintPoints` is a separate additive pure projection: it validates through
`GPUOperatingPoints` without changing that snapshot, then applies explicit synthetic
clock requests and per-cause caps. The H100 SXM/595.91.07 profile supplies captured
bounds only; no vendor response curve is inferred. Thermal activation requires a
strict crossing of the 89 C slowdown threshold and a reducing cap. Power activation
requires unconstrained demand above the configured budget and a reducing cap.
Both causes may coexist; unsupported profiles and unavailable GPUs omit achieved
clocks. See [GPU clock constraints](docs/ai-factory/gpu-constraints.md).

Optional pool operating constraints are shared physical-model inputs, not per-collector
hardware toggles. `GPUConstraintDemands` projects allocation demand and the additive
GPU/node power incident; the legacy mode inventory and physics remain unchanged.
`RequireGPUFaultProfile` admits exact-driver HGX fault scenarios below shutdown while
preserving the ordinary thermal capability. The DCGM consumer separately tracks sampled
field windows, rising event edges and elapsed violation durations.


The fixture emits no telemetry. The additive `hgx` shape is exactly eight H100
SXM GPUs in an ordinary operator-declared server, with four node-local switches
and the 144 access edges of Fabric Manager `595.91.07-1ubuntu1`'s
`dgxh100_hgxh100_topology` member. Fixture slots/minors bind synthetically to module
IDs by default; `hgx_module_id` permits a permutation without changing physical
wiring or allocation slots. Domains/partitions and switch selection are node-local;
logical partitions do not claim activated firmware partitions. No Grace or tray
inventory and no exporter entity IDs are inferred.

Only the accepted H100 SXM / driver `595.91.07` core-temperature envelope is known
(87/89/95 C maximum-operating/slowdown/shutdown). Per-GPU usable framebuffer still
requires an explicit sourced declaration, never advertised GB. Other products'
thermal facts, HBM ceilings and unsupported mappings remain nullable/fail-closed.
Synthetic operating equations and category-free shared faults are not vendor
transfer curves. Consumer profile admission, NVSwitch exposition, runtime tick
capture and log/KSM/network adapters retain separate ownership and acceptance.
See [GPU fixture](docs/ai-factory/fixture.md) for joins and remaining barriers.

### Causal resource model (`internal/causal`)

```go
type Set struct{ Envs []Declaration; Loads []Load }         // one blueprint's resources + retrying edges
type Consumer interface{ UseResources(Set) }                // Config: resolver injects the Set
type LoadDeclarer interface{ CausalLoads(s Set, env string) ([]Load, error) } // workload Config, per instance env
type Advancer interface{ AdvanceCausal(now time.Time, c Clock) } // built instance: runner, every master tick
func Compile(s Set) (*Model, error)
func (m *Model) Advance(now time.Time, c Clock)             // 5 s epoch grid; warm start from floor(now) - 24 h
func (m *Model) State(name string, at time.Time) (State, bool)
func (m *Model) Window(name string, from, to time.Time) (Window, bool)
func (m *Model) Apply(name string, at time.Time, d Draw) Effect      // one arrival (producer side)
func (m *Model) ApplyConsumer(name string, at time.Time) Effect      // one message taken from a queue
```

A blueprint opts in with `environments[].resources`. The resolver validates the declarations,
collects every `LoadDeclarer`'s retrying edges into the `Set`, checks summed traffic shares, and
injects the same `Set` into every construct and workload Config implementing `Consumer`. Each
consumer compiles its own `Model`; the runner advances every built `Advancer` on each master tick
before mint, so all consumers sample live faults at the same instants. The package owns no
metric, label, log or span name, never reads the wall clock and never draws from the shape
engine's RNG; per-arrival draws hash the minter's seed unit (`UnitDraw`). No `resources:` means no
model, no injection and unchanged output. The request facts it produces live in the additive
`ledger.Request.Causal/Fault` and `ledger.Call` causal fields, all zero on the legacy path.

Database `resource:` binding uses the existing config `BindResource`, `Consumer` and
`BindingDeclarer` seams plus built `Advancer`, without changing the runner scheduler. The resolver
binds both CloudWatch and optional PostgreSQL/MySQL dbo11y configs to the same declaration; the
CloudWatch lane remains required and DocumentDB/Neptune dbo11y remains unsupported. Each adapter
reads `(now-60s, now]`: pool `MeanInUse` supplies connection counts in both lanes, while dependency-only
bindings retain baseline connections. Mean `LatencyFactor` drives cloud latency and dbo11y
statement-seconds increments plus existing synthetic query/wait durations. Metrics and logs share
one reading per dbo11y tick. This amplitude-only synthetic model does not establish server Lock/IO
attribution, SQL errors, MySQL running threads or a new server connection limit. Bound databases are
not database-axis schedule targets and ignore legacy modes even if injected directly; unbound
siblings remain unchanged. Counter totals remain cumulative through recovery. No new wire labels,
metadata or telemetry names are introduced; the [dbo11y contract](signals/dbo11y.md#causal-database-bindings)
owns the projection details.

### Registry

Explicit instance built in the composition root's catalog wiring file (single owner). **No global
registries, no `init()` self-registration.** The YAML loader validates every construct/addon/
workload/feature kind and every config field against it — unknown anything is a loud load error.

### Live admission seam

`runner.Options.LiveAdmit` is the composition-root hook for constructs whose admission the runner
cannot own. The runner calls it for every live apply and every boot restore of the persisted live
set, after the identity, limit and substrate checks and before the candidate is built. The
`cmd/synthkit` roots set it to the Synthetic Monitoring handoff (`smAdmission.Admit`), so a live or
restored SM declaration passes the same fail-closed registration filter as the boot set. That
filter covers the boot set plus the persisted live set. The restore only validates; a live apply
publishes by compare-and-swap. A nil hook keeps live blueprints free of SM: the runner rejects one.

### Agent Observability generation-stage vocabulary

The additive native ingest seam mirrors the pinned current generation/evaluation
protos: Usage.InputSemantics, system/media message parts, deferred tools and score
ReportRole preserve wire presence without enabling new producers. Inclusive input
contains cache read/write; reasoning is an output subset. See [the canonical
signal contract](signals/sigil.md) for source revisions and dashboard impact.

`internal/sigil.GenerationStages` is a type-only per-generation seam:
BeforeToolResult runs before model-visible carry-forward and returns explicit
allow/deny or a transformed result; AfterGeneration receives the completed
record before publication/delegation. IDs come from the existing ledger and
conversation builder. No pipeline or hook implementation is installed by these
types, and they never authorize synthetic backend guard/evaluation records.

The optional bound-app executor consumes the canonical collaborators without importing
transports or sibling workloads. GenerationStages is an unconditional construction
dependency, including disabled-hooks/zero-rating declarations; a nonnil pointer is not
admission/custody proof. Root must install it only after actual boot/live/restore
admission. AfterGeneration runs once before publication/delegation, with no initial
postflight HTTP. Producing-planner preflight decisions precede carried/exported tool
results; disabled hooks or explicit local fail-open may preserve original content.

Native generation export and shared tool spans have distinct SDK capture policies:
default/no_tool_content and full_with_metadata_spans retain native generation content
but omit tool-span content; only explicit full emits accepted tool content in spans.
Metadata-only preserves roles/part structure, tool identities, usage and timing while
removing SDK-defined content. Authored tags/metadata are not generally scrubbed.
Metadata-only thinking keeps its part kind through the native Part's explicit Kind and
encodes as an empty thinking payload; no placeholder content or silent retyping is
permitted, and the sink rejects a thinking kind carrying text or an unknown kind. See the workload guide and canonical signal contract for pinned policy.
This is a bound-app native-content exception, not blanket permission for generic
custom span content or synthetic backend guard/evaluation producers.

The bounded executor uses exact corpus facets and 16-stage/3-revision/32-attempt/1-MiB
limits. It emits two native SDK instruments from completed model executions and refuses
local synthkit-derived spanmetrics. Backend graph derivation, actual runtime adapters,
persistent real-only admission and backend readback remain separate root-owned proofs.
Ordinary CLI boot/live/persisted restore cannot inject the collaborator and remain closed;
public fixture/KSM/component encoder proofs are not whole-CLI readiness. The app's existing
blueprint scope is unchanged, distinct from substrate-scoped `ai_agent`.

### Agent Observability custody state capacity

`internal/agento11yprovision` selects a 3,342,336-byte state-only ceiling for the exact
`Binding.ContractRevision` value `agento11yprovision-state-3264k-v2`. Other valid revisions
retain 786,432 bytes; invalid bindings refuse. Expected and embedded bindings both constrain
state access. Plan/Preview remain bounded at 786,432 bytes and authored specs/approvals at
65,536 bytes; counts, evidence, history and dispatch/result reservations are unchanged.
There is no schema change, migration, relabeling, pruning or new user configuration. Older
binaries may read small v2 states but fail closed on oversized states without resetting them:
operators must pin compatible readers/writers and must not downgrade a v2 authority. This
library capacity contract does not establish typed lifecycle, CLI or runtime admission.

### Internal typed Agent Observability lifecycle (not runtime-enabled)

The private engine in `internal/agento11yprovision` requires both that exact ContractRevision
and SourceRevision `sigil-bc963fb09-engine-inventory404-v1` before network or authority. It
preserves authored approval bytes, journals intent before one typed mutation, and requires whole
observed configuration/checkpoint closure for an apply receipt. Typed exact-ID 404 plus healthy,
complete authenticated scoped inventory can establish current absence only, under the approved
destination/exclusivity assumptions; selective proxy 404 remains indistinguishable. This is not
noncommit, pending-clearance, drain, fencing or adoption evidence. Recovery needs independent
exact-attempt attribution and fresh approval, preserves the original mode and never replays an
attempted mutation. Cleanup checks the whole historical owned-consumer closure before deletion;
unsupported resources and unknown-use dependencies remain retained with an incomplete teardown.

Apply (including no-op re-apply), deactivate and their suffix-recovery Starts also reserve capacity
for one canonical full teardown of the resulting custody history. Preview forecasts this before
management requests; Bootstrap and Start enforce it again before publishing authority. The forecast
uses maximum encoded backend/approval values, the canonical Start's checksum material and a combined
generation reserve, without changing the codec or custody limits. It reserves one recovery per
unsettled step, not arbitrary split teardowns or unlimited no-progress suffix Starts. Resource counts
alone do not prove admission; the actual declaration and accumulated history must fit. See the
[manual provisioning guide](docs/agent-observability-provisioning.md#capacity-refusal) for operator
handling. The source-built manual command does not enable runtime admission, runner wiring or
live-backend conformance. Existing workload guidance and blueprint-authoring restrictions remain
unchanged.

## 3. The blueprint YAML

```yaml
name: acme                      # unique; also the determinism seed root
label: acme                     # sink-stamped selector value (defaults to name); stable, NEVER positional
shape: business_hours_plateau   # default shape profile for everything in this blueprint
timezone: Europe/Zurich         # optional; business-hours anchor

environments:                   # each env = its own account + VPC (+ optional cluster)
  - name: prod
    weight: 1.0
    production: true            # default: true iff name == "prod"
    cloud:    { provider: aws, account_id: "111122223333", region: us-east-1,
                vpc_id: vpc-0acme01, nat_gateways: 2 }
    cluster:
      type: eks
      name: acme-prod-use1      # must be globally unique across enabled blueprints (load check)
      node_groups: [{ name: general, instance_type: m6i.xlarge, desired: 4 }]
      k8s_monitoring: { enabled: true, chart_version: "4.1.4", alloy: true, opencost: true, kepler: true }
      addons:                   # registry kinds; scalar or {name:…, <config>} map form
        - load_balancer_controller
        - core_dns
        - { name: cluster_autoscaler, min_nodes: 3, max_nodes: 10 }
    databases:
      - { engine: postgres, version: "16.2", name: acme-app-db,
          observability: { cloudwatch: true, dbo11y: true, digests: 40 } }  # emission switch — see below
    caches:
      - { engine: redis, version: "7.1", name: acme-sessions }

workloads:
  - type: web_service
    name: acme-api
    runs_on: acme-prod-use1     # WIRING: workload → cluster (resolved or load error)
    tracing: true
    rum: true                   # needs GC_FARO_* creds; absent → disabled with a load warning
    traffic: { shape: diurnal, off_peak_rps: 20, peak_rps: 120 }   # overrides blueprint shape for this workload
    calls: [{ db: acme-app-db }, { cache: acme-sessions }]         # resolved or load error
    endpoints:
      - { route: "GET /v1/items",  error_rate: 0.01, p95_ms: 120 }

features:                       # Grafana Cloud products you enable in your stack
  synthetic_monitoring: { enabled: true, checks: [acme-api-health] }
  fleet_management:     { enabled: true, collectors_per_os: { linux: 6, darwin: 2 } }

integrations:                   # external systems Grafana Cloud ingests/observes
  cloudflare: { enabled: true, zone: acme.example.com }
  csp_azure:  { enabled: true, sub_signals: [compute, databases] }

incidents:
  - { kind: latency_spike, target: acme-api, at: "2026-06-19T14:00", for: 20m, intensity: 0.8 }
```

**Two decode paths** (both end in the construct's own typed config struct):

1. **Direct-config constructs** (cluster add-ons, plus the two top-level sections —
   `features:` for Grafana Cloud products and `integrations:` for external sources GC ingests):
   the YAML node decodes straight into `ConstructReg.NewConfig()`'s struct via strict `yaml.v4`
   decoding (unknown field = error). `features:` and `integrations:` share one decode path; the
   construct's declared `Group` (feature|integration) must match the section, so a mis-bucketed
   declaration (a GC product under `integrations:`, an external source under `features:`, or a
   topology/add-on kind under either) fails loudly at load. The split is by what the thing IS —
   it does NOT track `Scope` (Cloudflare is ScopeBlueprint, the CSPs and SM/Fleet are substrate).
2. **Resolved-topology declarations** (`cloud`, `cluster`, `databases`, `caches`, `workloads`):
   owned by the blueprint schema because one declaration fans into MULTIPLE construct instances +
   shared fixtures (a `databases:` entry becomes an `rds` instance AND a `dbo11y_postgres` instance
   sharing one `fixture.DB`). The loader's **topology resolver** runs after full parse:
   - node count: explicit `desired` wins; else `NodesNeeded = max(3, ceil(pods/8))`,
     pods = Σ replicas of workloads bound to the cluster;
   - builds `fixture.Node` identities (instance IDs, hostnames, IPs) ONCE — handed to BOTH the
     k8s construct and the EC2-CloudWatch construct;
   - builds `fixture.DB`/`fixture.Cache` ONCE — handed to BOTH the cloud and dbo11y constructs;
   - resolves every string reference (`runs_on`, `calls[].db/cache`, `incidents[].target`) or
     fails loudly listing the available names;
   - rejects identity collisions ACROSS enabled blueprints (cluster name, account_id, DB/cache name).

Blueprints can equally be built programmatically — YAML decodes into the same structs.

**Per-environment fan-out (`for_each_env` / `envs`).** A top-level `workloads[]` entry OR an
`integrations:` declaration may carry the reserved `for_each_env: true` (and optional `envs: [subset]`)
key, fanning it into ONE instance per target environment. The resolver threads each env's
`fixture.Set{Env, Cloud}` into the instance: a fanned **workload** binds to that env's cluster, is
named `"<name>-<env>"`, and is its own ledger/correlation domain (so traces correlate *within* each
env); a fanned **integration** stamps the low-cardinality `env` label on **every** series it emits
(self-telemetry included — each per-env instance is a distinct process) and weight-scales its
magnitudes by `Shape.Factor(now, env.Weight, env.NonProd)`. A fanned construct that left ANY family
env-less would push byte-identical series from every instance (Mimir duplicate-sample rejection),
so the "env on every series" rule is enforced by `integration.TestNoDuplicateSeries` (no two emitted
series share an identical name + label set across the whole estate). A construct with no `fixture.Env`
(aggregate, the default for non-fanned declarations) keeps its prior behaviour byte-for-byte —
`BusinessFactor(now)` and no `env` label (an absent dimension is omitted, never `""` — I13). The
magnitude path **branches** on whether `Env` is set; it never blanket-swaps `BusinessFactor`→`Factor`
(they differ on weekends: 0.3 vs 0.2). A fanned workload may declare only AI/`service:` calls — a
`db:`/`cache:` call (a globally-unique physical resource) is rejected at load. This is how one
declaration models a dev/test/prod estate with per-env scale + within-env trace correlation.

### 3.1 Construct boundaries (read before adding constructs)

The catalog grows by adding constructs/workloads with sourced signal contracts, never by inventing
catalog metrics in YAML (fidelity is the product). The narrow exception is sourced blueprint-owned
`app` service-node `custom_metrics` (§2), which does not add names to the catalog. Draw a construct
boundary at the **smallest unit that is independently declarable in a blueprint AND carries a
distinct shared identity / cross-construct join** — *not* at the delivery
pipeline. "It all arrives via the CloudWatch metric stream" is a transport fact, not a boundary:

- **Distinct fixture + distinct declaration + distinct join → separate construct**, sharing a mechanic
  library. `ec2` (`fixture.Node`, joins EKS via `provider_id`/`InstanceId`), `rds` (`fixture.DB`, joins
  dbo11y via `db_instance_identifier`), and `elasticache` (`fixture.Cache`) are separate for this
  reason — and all delegate stat expansion to `internal/cw`. Rolling `rds` into a CloudWatch monolith
  would forfeit the per-DB fixture and the RDS↔dbo11y join, then have to re-introduce both inside the
  monolith — cost with no benefit.
- **Same pipeline + same identity + declared together → ONE construct with config-gated sub-families.**
  `cwinfra` bundles ALB/NLB/EBS/NAT/EKS/S3/Firehose off one cloud identity, each family gated by a
  per-family switch in the `cloud.cloudwatch` block (`nlb: false`, `ebs: false`, `nat_gateway: false`,
  `eks: false`, `firehose: false`; `albs`/`s3_buckets` are count knobs where an explicit `0` disables
  the family — omitted ⇒ default 1 ALB / 2 buckets, full toggle parity with the `*bool` families);
  `k8s_cluster` gates
  OpenCost/Kepler/Alloy off `k8s_monitoring`; `cspazure`/`cspgcp` gate their per-service families off
  `sub_signals: [...]` (azure: compute/databases/storage/networking/messaging/logs; gcp adds
  loadbalancing/pubsub/cloudrun/bigtable). Empty/omitted ⇒ all families emit.
- **Engine/type variants of one resource → a config discriminator, not a new kind.** RDS Postgres vs
  Aurora Postgres share the `databases:` declaration, the `rds` construct, and the dbo11y lane (dbo11y
  is the Postgres wire protocol either way); the engine/type selects the CloudWatch family variant and
  is gated by the same emission switch below.

### Captured CloudWatch consumer admission

`cloud.lambda`, `cloud.sqs`, `cloud.dynamodb`, `cloud.redshift` and `cloud.cloudwatch_logs` are
optional strict-decoded topology configs resolved through the explicit registry into independent
ScopeBlueprint constructs. Their resource identity lives in
`functions`/`queues`/`tables`/`clusters`/`log_groups`; cloud account/region come only from the resolved
fixture. They implement only remote-write and fail Build on native OTLP export. AWS native source
forms remain a separate contract, not aliases or permission to fall back.

For these five kinds, admit at most one declaration per blueprint/account/region/kind, including
across environments with disjoint resources. One instance owns the full resource list and any
once-only account snapshots, without inventing shared discovery types. Different kinds and
blueprint scopes remain distinct. The scoped writer alone stamps blueprint after cloning.
This conservative ceiling remains until broader pure identity claims are separately designed.
The [canonical emitted subset](signals/cw.md#initial-captured-service-emitters-slug-cw-captured-emitted)
is 51 stat bases (35 original plus ten Redshift, two Logs intake and four optional Logs delivery; plus three opt-in DynamoDB throttle bases);
positive source tables are not emission allowlists. Redshift snapshots/queue stocks and sparse
fixed-second I/O latency, Logs uncompressed per-event intake and independent Lambda
subscription-delivery period observations are explicit operator assumptions. Optional filters are declared under the owning group, with P21
vendor dimensions and literal Lambda only; each of four required whole nonnegative values observes
once per synthetic active minute (four value statistics=x, sample_count=1). Bytes are already
compressed; no intake relationship, compression, retries/loss or function identity is inferred.
Integer active-time progress is independent of intake, including zero-intake groups, with at most
one observation per tick; positive master amplitude never scales authored values. The consumers
preserve exact fractional carry, cap only new accrual at 60 seconds and use the real master-zero
pause/silent-resume fence; no hidden inventory/rate defaults, captured numerical or native fidelity.
No pipeline adapters, ESM/fair/info, user-query/NodeID/by-data-source/managed-storage,
other delivery selectors/profiles or native-runtime admission is implied. SELECT is observed only
as a literal in P13; its numerical population/timing/statistic semantics remain held. See
[authoring and assumptions](docs/blueprints.md#captured-cloudwatch-consumers).

### 3.2 Incident model: definition vs activation

The incident model separates WHAT CAN happen (vocabulary) from WHEN it happens (activation):

**Construct vocabulary.** Every construct/workload registration declares the failure modes it
responds to — a `[]failuremode.Mode{Name, Axis, Help}` list (e.g. k8s_cluster declares `oom_kill`,
`pod_crashloop`, `node_not_ready` on `AxisCluster`; dbo11y_postgres declares `connection_saturation`,
`replication_lag`, `lock_contention`, `slow_query_storm` on `AxisDatabase`). The construct itself
owns the physics: on each tick it calls `shape.Eval(mode, ownIdentity)` for the modes it implements.
Axes include `workload | cluster | database | cache | cloud | service | pipeline_stage | resource`.
The shared `internal/pipelinerun` mechanic owns deterministic run-window facts, not signal names;
Glue and MWAA consume the same environment-scoped seed and declaration without importing each
other. Terminal windows expose matching outcome counts, duration sums and extrema; count establishes
presence, and MWAA consumes these facts without retaining observations in empty windows. The
[MWAA outcome contract](signals/cw.md) owns sourced signal names, units, dimensions and
sparse export semantics for both transports. Pipeline names are blueprint-wide unique and stage targets are `<pipeline>.<stage>`;
`pipeline_stage:*` covers every environment's stages. See [declared pipelines](docs/constructs.md#declared-pipelines)
and the [canonical stage incident contract](docs/incidents.md#pipeline_stage-axis) for grammar,
activation and the limited emitting-adapter scope. This seam adds no log contract.

The shared `internal/causal` mechanic owns the **`resource` axis**: declared request resources
(pool, concurrency, queue, quota, dependency, credential, rule) and eight modes on them
(`pool_exhausted`, `concurrency_reduced`, `quota_reduced`, `consumer_slowdown`, `dependency_slow`,
`dependency_unavailable`, `credential_expired`, `rule_regression`). Resource names are
blueprint-wide unique targets, registered with the construct-declared targets, so a name shared
with a service node or database resolves by mode; a name `<base>-<lower(env)>` is also reached by
the target `<base>` in every environment (the model reads both scopes). `resource:*` schedules
cover the declared names, not the base aliases. Activation is unchanged: scheduled, scenario and
live faults all arrive through `shape.Engine.Eval`. Consumers map model state onto their own
sourced names; the mechanic adds no telemetry or log contract.

The **`service` axis** (`AxisService`) targets an individual NODE of an `app` service graph.
The `app` workload declares its modes (`error_spike`/`latency_storm`/`throughput_drop`/`fallback_storm`/
`retry_storm`) on `AxisService`; the resolver enumerates the graph's node names as addressable targets
by peeking the raw `services:` YAML (no `internal/workload/app` import in the loader). An incident on a
node shifts BOTH that node's aggregate metrics (its `shape`-driven DSL values) AND its correlated
sample (its trace hop slows / fails) while sibling nodes are unaffected — a localized blast radius.

**Blueprint scenarios.** A blueprint composes modes into named, reusable `scenarios:` bundles
(`[]EffectDecl{Mode, Target, Intensity}`). An effect target is a declared instance name,
`<axis>:*` (every instance of that axis), or empty (mode's sole axis only — rejected at load for a
multi-axis mode). The resolver validates every effect against the construct vocabulary + the
addressable-target inventory and rejects unknown modes, targets, and axis mismatches.

An `incidents:` entry can reference a scenario by `scenario: name` (fires the whole bundle on the
declared schedule) OR declare a single `kind`/`target`/`intensity` directly. A scenario-ref and a
single-mode entry are mutually exclusive in one `IncidentDecl`.

**Control-plane activation.** Live activation is additive on top of the scheduled windows:
- `POST /control/scenarios` activates any set of scenarios by `blueprint/name` (validated against
  the derived schema). The runner's per-blueprint `shape.Engine.Live` hook unions all active
  scenarios' effects with any ad-hoc `POST /control/failures` knobs; `<axis>:*` targets are
  expanded at activation time against the blueprint's target inventory.
- `POST /control/failures` (legacy/escape-hatch): ad-hoc `{mode → enabled/intensity/scope}` map.
  Unknown modes/scopes are WARNED (logged), never rejected, so operators can exercise modes outside
  the inventory — hard bounds (intensity range, cardinality cap) still apply.
- `GET /control/schema` returns the schema DERIVED from the loaded blueprints and construct
  vocabulary (modes, targets with live scaling state, scenarios) — replacing the former hardcoded
  descriptor list. Satisfies `control.SchemaSource` via `*Runner.ControlSchema()`.

### 3.3 Live k8s pod scaling with node cascade

`POST /control/scaling` sets live workload pod counts by target name. Each workload target has
`ScaleBounds{Dimension:"replicas", Min:1, Max:50, Default:<declared>}` (validated at load).

On each tick, `k8scluster` calls `liveCluster(w)`, which produces a **per-tick shallow copy** of
the cluster fixture with live replica counts read from `w.Scaling` (a `*scale.Source`). The node
count **cascades**: both k8scluster and ec2 call the shared pure function
`fixture.DeriveNodes(seed, cluster, nodeGroups, region, totalPods)` each tick, so they agree
byte-for-byte without shared mutable state. Determinism IS the cross-construct contract (I12-
compatible): identities are seed+ordinal, only the loop bound is live. At default scaling (no
override) `liveCluster` reproduces the resolver-built fixture byte-for-byte, so `-once -dump`
output and existing tests are unaffected.

Scale-DOWN retires series via `state.DropWhere(pred)` against the high-water pod/node inventory
(state has no TTL). Only identities the construct KNOWS it minted (workload pod ordinals + derived
node hostnames) are dropped — substrate DaemonSet pods and node-exporter pods are never included.

An **`app`** workload places ONE cluster workload PER service node (each node is its own deployment),
so the per-cluster pod total — and thus the node cascade + the fleet-manager instances that key off
node identity — sums per service NODE. Each `ServiceNode` declares its own replica bounds; a node is
both a failure target and a scaling target on `AxisService`, so `POST /control/scaling` addresses
individual services and the cascade follows automatically (§3.2).

Read-replica and non-k8s scaling are deferred (no telemetry surface in v1).

### 3.4 The emission switch (which constructs a declaration fans into)

A resource declaration may fan into MULTIPLE constructs, and the blueprint gates *which* — without
touching construct code. The reference case is a database's `observability` block:

```yaml
observability: { cloudwatch: true, dbo11y: true, digests: 40 }
```

- `cloudwatch` (default **true**) → emit the `rds` CloudWatch lane (`aws_rds_*`).
- `dbo11y` (default **false**) → emit the `dbo11y_{postgres,mysql}` lane (`database_observability_*`).
- Omitting the block ⇒ CloudWatch only (back-compat). Setting **both false** is valid: the DB still
  exists as a workload call-target (its `db.*` span identity resolves) but emits no infra telemetry —
  the resolver always builds the `fixture.DB`, the switch only gates the construct instances.

This is the canonical answer to "some blueprints emit X, some don't": gate at the declaration, keep
constructs isolated and unconditional. `ValidateSet` claims a DB's substrate identity if it emits the
CloudWatch **or** the dbo11y lane (a CloudWatch-less dbo11y DB still needs cross-blueprint uniqueness),
deduped within a blueprint so a both-lanes DB is not a self-collision.

The same switch pattern is applied across resource declarations (the fixture is always built — it is
the workload call-target identity — and the switch only gates which construct instances emit):

| Declaration | Switch | Gates |
|---|---|---|
| `databases:` | `observability: { cloudwatch, dbo11y, digests }` | `rds` and/or `dbo11y_{pg,mysql}` |
| `caches:` | `observability: { cloudwatch }` | `elasticache` (false ⇒ call-target only) |
| `cluster:` | `observability: { cloudwatch }` | the per-node `ec2` CloudWatch lane (k8s substrate always emits) |
| `cloud:` | `cloudwatch: { nlb, ebs, nat_gateway, eks, firehose, albs, s3_buckets }` | `cw_infra` per-family sub-families |
| `integrations: { csp_azure/csp_gcp }` | `sub_signals: [...]` | per-cloud-service families |

Distinguish the two cluster lanes: `cluster.observability.cloudwatch` gates `aws_ec2_*` (the nodes' own
EC2 namespace, the `ec2` construct), while `cloud.cloudwatch.eks` gates `aws_eks_*` (the EKS control
plane, a `cw_infra` family) — independent toggles for independent families.

## 4. Two-cadence scheduler (per blueprint)

- **Master tick (fast, default 5s):** `Ledger.Mint(now)` returns the batch (volume is
  cadence-invariant: minters scale by `tickSec/30`); the runner immediately calls each workload's
  `ProjectBatch` with exactly its own minted requests → traces/logs/RUM emitted ONCE by
  construction, unfloored.
- **Metric lanes:** every construct/workload `Tick`s on its own `Interval()` with a default 60s DPM
  floor. A blueprint may explicitly set `high_dpm.metric_interval`; the runner applies that cadence
  only to that blueprint's metric-bearing instances, bounded by `MAX_DPM_PER_SERIES` (default 6,
  a 10s minimum interval) and never below `TICK_DEFAULT`.
  workload metric lanes read `Ledger.ActiveFor(name, now, interval)`.
- **Declarable series churn:** `network_topology.series_churn_per_minute` rotates a bounded window
  over the construct's already-declared `network_topology_edge_info` identities. Retired gauges are
  deleted before collection and replacements are other stable edges from the same graph; no changing
  label is added and the active set cannot accumulate. The rate is rejected when the graph is too
  small to remove and replace that many identities truthfully. Kubernetes constructs deliberately do
  not implement this knob: pod/node/volume names, UIDs and seeds are deterministic cross-signal join
  contracts, and reseeding them for load generation would break I12.
- ONE lane = ONE signal class. Span timing uses `r.RenderStart()`; ledger windowing keys on `r.Start`.
- **Per-blueprint goroutines (`Run`):** each blueprint runs its master + budget-reset tickers on its
  OWN goroutine, so a slow or hung sink push on one blueprint cannot delay another's cadence
  (blueprints share nothing but the concurrency-safe sinks; the dry-run inventory maps + the
  `coretest` captures are mutex-guarded). Individual pushes are bounded by each sink's `http.Client`
  timeout (15s) plus bounded retry-with-backoff (`internal/sink/httpretry`, modelled on Alloy's
  remote_write/otlp/loki behaviour — promrw + emit-once lanes; otlp excludes HTTP 500 per the OTLP
  spec); an optional `TICK_TIMEOUT` adds a coarse whole-tick backstop (default OFF). A blueprint that
  overruns the master period is surfaced via the `CycleFunc` dropped-tick metric, never by cancelling
  in-flight work. `RunOnce` (the `-once`/`-dump` verification path) stays SERIAL and deterministic.
- **Retry is at-least-once on the emit-once lanes (known, accepted property).** Retrying loki/otlp/faro
  pushes trades a dropped batch for a possible DUPLICATE: if the server ingested but the response was
  lost, the retry re-sends the same spans/logs. This is deliberately fine for synthetic data — there is
  no source of truth to reconcile against and duplicate synthetic spans/logs are harmless — so we prefer
  delivery over exactly-once. (promrw is naturally idempotent: re-pushing the same cumulative sample at
  the same timestamp is a no-op in Mimir.)

## 5. Scoping: blueprint-scoped vs substrate

Declared per construct kind at registration (`Scope`), enforced by the scoped writers:

- **ScopeBlueprint** — the writer stamps `blueprint=<label>` on every series/stream/span, cloning
  labels first (Collect() output aliases live cumulative state). Constructs NEVER stamp it.
  Applies to: workload signals except substrate-scoped `ai_agent`, CloudWatch families, Cloudflare.
- **ScopeSubstrate** — NO blueprint label, ever (vendor-app conformance: fanning these per
  blueprint breaks `count by(cluster,…)` panels). Identity labels disambiguate (`cluster`,
  `account_id`, dbo11y instance identity) — all blueprint-declared and collision-checked at load.
  Applies to: k8s-monitoring substrate, k8s add-ons, dbo11y, CSP Azure/GCP, SM, Fleet/Alloy,
  and `ai_agent` (declared service/agent identity; see [the current contract](signals/sigil.md)).

Definition-of-done restated accordingly: two concurrent blueprints separate by the `blueprint`
label on blueprint-scoped families and by declared identity on substrate families. A test asserts
no substrate series ever carries `blueprint`; the catalog-isolation test asserts no construct
source mentions any blueprint name.

**Cross-scope joins survive across concurrent blueprints.** A node's node-exporter/cAdvisor series
(substrate, no `blueprint` label) must join its CloudWatch EC2/EBS network & volume series
(blueprint-scoped) — operators correlate node-level OS metrics against the cloud's view of the same
instance. The join key is shared FIXTURE identity, resolved once: `fixture.Node.InstanceID` is
simultaneously the k8s `provider_id`/`kube_node_info` identity AND the `aws_ec2_*` `dimension_InstanceId`;
`fixture.Node` volume identity is the EBS-CSI attachment AND the `aws_ebs_*` `dimension_VolumeId`. Because
substrate identity is globally unique (cluster/instance names are collision-checked across enabled
blueprints), a given InstanceID/VolumeID belongs to exactly one estate — so its unlabeled substrate
series and its `blueprint`-labelled CloudWatch series join unambiguously no matter how many blueprints
run at once. Two blueprints modelling the *same kind* of infra each get their own unique identities;
two blueprints cannot claim the *same* instance (that collision is rejected at load). The `internal/cw`
refactor preserves these joins by construction: it changes only the stat-value expansion, never the
identity (`dimension_*`) labels. `internal/integration` asserts the EC2↔node and DB↔cloud joins;
EBS↔node is the natural next assertion as that fixture link is exercised.

## 6. Sinks (lifted mechanics)

| Sink | Carries | Key contracts |
|---|---|---|
| `sink/promrw` | Prometheus-shaped metrics (final pre-mangled names) | Prometheus **Remote-Write v2** wire format (`io.prometheus.write.v2.Request`); proto types vendored under `internal/sink/promrw/writev2` (provenance-tracked, regenerated via `just proto`); marshalled with `google.golang.org/protobuf` + snappy block compression; raw `http.Client`; symbols-table string interning (egress reduction); per-series `Metadata` stamped from `Series.Kind`; optional `Exemplars` field on the `Series` seam; per-batch `SERIES_CAP` after sharding; shared blueprint budget in the scoped writer; dry-run inventory |
| `sink/otlp` | traces and explicit native metrics/logs | hand-encoded ResourceSpans, ResourceMetrics and ResourceLogs protobufs (multi-Resource per export, explicit timestamps); never the OTel SDK; never the collector/trace/v1 import |
| `sink/loki` | logs | 3-tuple `[ts, line, {meta}]`; ASSERTS no high-card key in Stream.Labels (per-sink forbidden sets — `model` legal in Mimir, forbidden as Loki stream label) |
| `sink/sigil` | AI generation, workflow-step and evaluation exports | Optional separate `GC_SIGIL_*` credential triplet; stage writes share the enclosing delivery deadline. |
| `sink/faro` | RUM beacons | POST to Faro collector with app key (separate optional credential surface) |
| `sink/pyroscope` | Pyroscope profiles (hand-built pprof) | Pyroscope **push.v1 connect-unary** (`POST /push.v1.PusherService/Push`, `Content-Type: application/proto`, `Connect-Protocol-Version: 1`, basic auth — NO `X-Scope-OrgID`); proto types vendored under `internal/sink/pyroscope/pushv1` + `internal/pyroscope/pprofpb` (provenance-tracked, regen via `just pyroscope-proto`); inner pprof gzipped into `RawSample.raw_profile` (NOT the HTTP body); deterministic-per-tick `RawSample.ID` (retry-dedup); raw `http.Client` + `httpretry.EmitOncePolicy`; dry-run inventory; optional endpoint settings `GC_PROFILES_*` (optional). The `internal/pyroscope` mechanic lib (peer of `state`/`cw`) builds the pprof `Profile` protos + per-runtime flamegraph vocab from `signals/profiles.md` |

Native OTLP log emitters group records that share resource attributes and a scope into one
`otlp.LogResource` per batch. The sink preserves those groups rather than inferring them from
record attributes. An optional `otlp.LogRecord.EventName` uses protobuf `event_name` (field 12),
not a record attribute. Empty event names and unnamed scopes stay absent on the wire.

**Delivery is decoupled from the tick (I41).** Every sink above is fronted by an in-memory delivery
queue (`internal/sink/queue`) wired in `runner.buildWorld`: the scoped writer's `Write` enqueues and
background senders batch (size-or-deadline) before calling the sink's real `Write`. This keeps the
synchronous push off the tick's critical path while capacity remains and collapses
many small per-construct round-trips into a few large batched ones. Per-identity sharding preserves
the cumulative-counter ordering (I3). The `pushhook` outcome seam reports delivery at the sink's
request boundary. See I41 for the full queue contract (no WAL, backpressure, RunOnce flush, self-obs).

Protocol acceptance is explicit in `pushhook.Event.Acknowledgement` and the sanitized
sink-history API. OTLP partial rejection and contradictory RW2 written counts fail without
retrying an already accepted subset. Missing/async evidence remains unverified/deferred;
HTTP success is not a durable delivery watermark. Queue `Flush` reports background failures
since the preceding barrier rather than losing them when the pending batch is empty.
`DrainJoined` remains a quiescence proof only. These changes do not add a queue WAL.

### Native OTLP log request limits

A queue item is a resource envelope, not a request budget. The
[native log encoder](internal/sink/otlp/log_payload.go) caps each `/v1/logs` POST at 3,000 records
across all resource and scope groups, independently of the 32,000,000-byte ceilings for
serialized protobuf and gzip. The record ceiling matches the [Alloy batch processor's default
maximum](https://grafana.com/docs/alloy/latest/reference/components/otelcol/otelcol.processor.batch/);
it does not pace delivery. Large batches split without truncating records or changing resource or scope
identity or record order. All parts must fit before any POST is sent. Each part uses the existing
delivery authority and acknowledgement rules. These bounds are neither a process memory limit
nor a destination guarantee.

Push history and self-observability count each body submitted to the HTTP client once, even
when the same body is retried. Items are log records, bytes are the gzip request-body length,
and duration covers the retry series. These counts do not measure bytes confirmed on the
network. HTTP status and acknowledgement describe the last submitted attempt for that body,
not a refused retry or a later unsent part.

A failed write can leave an accepted prefix. The sink does not replay that prefix. A local
failure with no submitted request for the failing part still makes the lane unready, without
adding a push or replacing the last request receipt. Queue `Flush` fails and loss accounting
still counts removed source envelopes, not the number of records the receiver missed.

**`sink/promrw` — RW2 implementation notes.** Final pre-mangled metric names are unchanged: the name is simply the `__name__` symbol in the RW2 symbols table. The OTel metrics SDK is **banned** on the synthetic-data path — the promrw sink uses `google.golang.org/protobuf` (the protobuf runtime), not the metrics SDK. Per-series `Metadata.Type` is stamped from `Series.Kind`; classic-histogram component series (`_bucket`/`_sum`/`_count`) all carry `METRIC_TYPE_HISTOGRAM` because `state.Collect` stamps them `KindHistogram` — this is **deliberate**: RW2 per-series metadata is advisory and Mimir tolerates it, so do not "fix" it. `just proto-drift-check` detects upstream RW2-proto drift (network; run it before re-vendoring or cutting a release — it is not part of `just check`).

`internal/state` is the sink-correctness layer (per-instance, no sharing, no mutex): cumulative
counters/monotonic gauges (`Add`), instantaneous gauges (`Set`), histogram expansion (`Observe` →
`_bucket{le}/_sum/_count` against pinned bounds with per-family `le` STYLE: `LEBare` minimal
decimals vs `LEDotZero` forced ".0" on integer bounds), `Reset` for synthetic restarts.
`ObserveWeighted` records integer-weighted representatives in the same classic histogram state;
zero weight creates no series. The native HTTP workload uses it to bound sampling cost while
preserving modeled volume. It does not infer exemplars or an exponential histogram.
Its duration sampler owns a private identity-seeded random stream. The workload preserves the
released shared-shape draw budget separately, keeping unrelated metrics and request projections
unchanged when the native duration model evolves.

**Native (exponential) histograms:** `state.ObserveNative` / `ObserveDual` accumulate a cumulative
sparse exponential histogram (`internal/state/nativehist.go`); `Collect` emits it as a
`promrw.Series` with a non-nil `Native`, which the RW2 encoder writes to
`TimeSeries.Histograms`. Used ONLY for the Tempo-metrics-generator-derived span histograms
(`traces_spanmetrics_latency`, `traces_service_graph_request_{server,client}_seconds`),
dual-emitted alongside the classic `_bucket`/`_sum`/`_count` form (`signals/apm.md` SK-28). The
encoding is hand-built into the vendored `writev2.Histogram` — no OTel/client_golang SDK —
preserving the §6.1 SDK ban.

**Metric exemplar production.** Request-correlated histograms and counters carry `trace_id`
exemplars so a Grafana metric panel can click through to a real Tempo trace. The exemplars are
sourced from real `ledger.ActiveFor` requests — the same `*Request` objects that `ProjectBatch`
already shipped as spans — bridged into the metric lane (the two-cadence seam, I10). The
`webservice` workload calls `state.ObserveExemplar` / `state.CounterExemplar` for a small sample
(newest-first, capped at `state.MaxExemplarsPerSeries`/`webservice.maxExemplars` = 5 per series per
tick); `state.Collect` bins each exemplar onto its **landing bucket** (smallest `le` ≥ value —
OpenMetrics single-bucket convention) and drains the slice after every `Collect` (per-emit, not
cumulative). Exemplar label key is `trace_id` (RW2 best practice; matches Tempo metrics-generator +
Grafana exemplar→trace linking). The M4 high-card guard rejects `trace_id` as a **series label**
but does NOT inspect **exemplar** labels — `trace_id` in `Exemplar.Labels` is legal and safe.

Exemplar-carrying families:
- `traces_spanmetrics_latency` (histogram buckets) and `traces_spanmetrics_calls_total` /
  `traces_spanmetrics_size_total` (counters) — route-filtered so each route's latency buckets
  receive exemplars only from requests on that route (no cross-route smear); client-hop counters
  use all samples.
- `traces_service_graph_request_{server,client}_seconds` (histogram buckets) and
  `traces_service_graph_request_total` (counter).
- All `gen_ai_client_*` / `gen_ai_server_*` histograms (operation duration, token usage, TTFC,
  time-per-output-chunk) — every request traverses the AI hops, so all samples apply.

**Rules:** exemplars go on **histograms (buckets) and counters only** — never gauges (OpenMetrics
semantics). Exemplar value = the observation's own synthetic value; only the `trace_id` is real.
Exemplars are intentionally **not** surfaced in the `-dump` series inventory (not part of the
series-inventory / dashgen contract). RUM has no metric exemplars — Faro ships beacons (with their
own `TraceContext`), not Prometheus series.

**Span-metrics per-blueprint opt-in** (`World.EmitSpanMetrics`, **default OFF**): backend
spanmetrics + service-graph emission (`traces_spanmetrics_*` / `traces_service_graph_*` from the
webservice workload) is a **per-blueprint** control-plane opt-in. A blueprint is opted IN only when
its name appears in `State.SpanMetricsBlueprints` (`POST /control/spanmetrics` body
`{"span_metrics_blueprints":[...]}`, live-toggleable in the operator UI under "Span-metrics
emission"). Default empty list = all OFF, deferring to Grafana Cloud metrics-generator / beyla,
which produce the same `source="tempo"` families from the trace stream and own their own exemplars.
`World.EmitSpanMetrics` is set per-tick by the runner from the atomic control snapshot (keyed by
blueprint name); there is no global env var. gen_ai metrics are **never gated** —
metrics-generator/beyla do not produce gen_ai families.

`internal/cw` is the CloudWatch sibling of `state`: a shared mechanic lib (peer, in the construct
import allowlist) that owns the five-stat expansion (`cw.EmitStats` over a `cw.StatSet` →
`_sum/_average/_maximum/_minimum/_sample_count`), the per-period-GAUGE rule (every stat via
`state.Set`, never `Add` — I5), and per-suffix label isolation (I17). It owns NO value policy (each
construct fills the `StatSet` from the metric's real semantics) and deliberately does NOT generate
metric names (that would invent them — names are passed in, sourced from signals/). Every AWS
construct (ec2, rds, elasticache, cwinfra, and future families) delegates here.

### 6.1 Self-observability + profiling (the generator's OWN telemetry)

Distinct from everything above (which is SYNTHETIC data the generator emits), `internal/selfobs`
and `internal/profiling` instrument the synthkit PROCESS itself and ship to a SEPARATE Grafana Cloud
stack over their OWN credential triplets (`GC_SELF_OTLP_*`, `GC_PYROSCOPE_*` — NEVER `GC_TOKEN`).
Both are default-off and decoupled from `DRY_RUN` (profiling the process is unrelated to whether
synthetic data is being pushed). Wired only in the `cmd/synthkit` composition root.
Lease mode binds standard operational logs to the current role-scoped provider; it restores the
previous standard-log writer before retiring that provider and starting the next role. Buffered
events retain their original resource, and disabled self-observability leaves standard logging intact.

> **Do NOT confuse `GC_PYROSCOPE_*` with `GC_PROFILES_*`.** `GC_PYROSCOPE_*` (here) profiles the
> synthkit PROCESS via the pyroscope-go SDK → a SEPARATE staff stack. `GC_PROFILES_*` (§6,
> `sink/pyroscope`) ships SYNTHETIC profiles (hand-built pprof, no SDK) to the configured TARGET
> stack — it is the synthetic-data path, gated by `config.SynthProfilesEnabled()`, and obeys every
> synthetic-path rule (no OTel/pyroscope-go SDK; `archtest.TestSinkRunnerSDKIsolation` enforces it).

- `internal/selfobs` is the **sole sanctioned OTel SDK user** in the repo (the "OTel metrics SDK is
  banned" rule governs the synthetic path; this is its one exception, for the process's own
  telemetry to a different stack). It emits push RED metrics, Go runtime metrics, per-tick traces,
  and the operational log stream over one OTLP endpoint. It builds its OWN Tracer/Meter/Logger
  providers and **never installs them as OTel globals** — so the synthetic `sink/otlp` (which
  hand-encodes proto and bypasses the global API) is wholly unaffected. Disabled/under-configured ⇒
  a no-op handle; the generator behaves byte-for-byte as without it.
  - **gen_ai on the synthetic path (Spec 2b) is NOT an SDK exception.** The synthetic path may now
    carry `gen_ai.*` trace spans and `gen_ai_client_*`/`gen_ai_server_*` metrics, but still via the
    SAME seams as everything else: spans via the hand-encoded `sink/otlp` ResourceSpans, metrics via
    `sink/promrw` final names. `internal/genai` is gen_ai semconv VOCABULARY (constants + builders),
    not an SDK; the OTel metrics SDK ban on the synthetic path is unchanged.
- Three **stdlib-only seams** keep the SDK out of the synthetic-data path entirely:
  - `internal/pushhook` — each sink exposes an `Observe pushhook.Observer` field (nil = unchanged
    push path), set by main for readiness and optional self-observability. The sink reports one
    `pushhook.Event` per push. Native log status-only failures do not count as pushes.
  - `runner.TickFunc` — the runner wraps every instance `Tick`/`ProjectBatch` through an optional
    stdlib callback (`selfobs.ObserveTick`), so it can be span-wrapped + timed without the runner
    importing the SDK. nil ⇒ fn is called directly; error is returned unchanged either way.
  - `runner.CycleFunc` — the runner reports each completed per-blueprint master cycle (blueprint
    name, wall-clock duration, dropped/coalesced-tick count) through an optional stdlib callback
    (`selfobs.ObserveCycle`). nil ⇒ no-op. It surfaces the dropped-tick failure mode — a missed tick
    is a missed `Ledger.Mint`, silently undercounting volume — without the runner linking the SDK.
- The delivery manifest (`runner.DeliveryManifest`) is derived runner-side from the running
  set's declared signal classes, control-plane enablement and configured sinks, never from push
  results. `cmd/synthkit` adapts it into a `selfobs.Gauges` callback, the same plain-callback seam
  as the other observable gauges; selfobs binds its revision to the session identity.
- `internal/profiling` ships continuous Pyroscope profiles (CPU/heap/goroutines, + mutex/block when
  their runtime sampling rate is set). `ApplicationName=synthkit`.

Constructs/workloads must NEVER import the OTel SDK, `selfobs`, `profiling`, or `pushhook` — the
isolation is the same three-tier rule (grep-tested by `archtest`; the self-obs packages are imported
only by `cmd/synthkit/main.go`, the sinks import only `pushhook`). `archtest.TestSinkRunnerSDKIsolation`
additionally asserts that `internal/sink/*` and `internal/runner` import neither the OTel SDK
(`go.opentelemetry.io/otel`), Pyroscope, `selfobs`, nor `profiling` — the OTel *proto* package the
`sink/otlp` hand-encodes with is a distinct module and stays allowed.

### 6.2 Checkpoint storage foundations (not runtime-enabled)

`internal/checkpoint` stores opaque version-bound payloads on an explicitly selected private
filesystem. Immutable payload hashes and a checksummed atomic manifest bind deployment,
destination, configuration, epoch and revision. The actual HA gate authorizes mutations;
a store instance cannot refresh itself into another leader's epoch. Cross-process file locks,
file/directory fsync and explicit byte/file caps are required. There is no automatic pruning,
ConfigMap repurposing, runtime restore/replay wiring or Docker-default change. Actual shared
filesystem semantics still require validation before HA use. See
[checkpoint foundations](docs/checkpoint-foundations.md) for the admitted and missing behavior.

### 6.3 Process startup versus delivery readiness

`GET /control/startup` is a read-only public boot probe with only `{"started":bool}`.
The composition root supplies its predicate; an absent/false predicate returns 503.
Ordinary mode supplies true only after the existing fatal configuration, selection,
validation and runner/control construction steps complete. Reaching the endpoint also
proves that the HTTP listener is serving. Lease mode additionally requires the existing
configuration/build/preflight completion facts installed before view publication, not
election or delivery. A process that exits during fatal initialization cannot serve it.

`-startupcheck` calls this endpoint using `JSON_HTTP_ADDR` directly, with the same
five-second context/four-second client bounds and wildcard-to-loopback resolution as
`-healthcheck`. Neither probe loads configuration or starts an emitter. Startup is not
ongoing liveness, state writability, successful loading of every requested source,
source/custody admission, HA leadership/fencing authority, or receiver/backend evidence.
It may succeed in selected dry-run or before a sparse lane's first event, while the
unchanged `-healthcheck`, `/control/readiness` and `live_ready` remain delivery-unready.
Do not inflate rates or force first events to satisfy a startup budget. Older images lack
this command; chart defaults must retain `-healthcheck` until an operator explicitly opts
into startup-only probing with a verified compatible image.

A construct may declare one guaranteed nonempty native OTLP log operation through
`core.NativeLogScheduler`. The Teams network family uses the real Global IP phone policy row
of its hourly admin poll. Startup and the other log families in that same Graph2otel binding
have no separate nonempty guarantee. Their actual failed writes still count, but their successes
cannot discharge the policy obligation. Other bindings retain their existing readiness class.

The runner projects the producer's own not-before gate onto the binding's phase and the real
master-ticker grid. It arms before tick work and does not move a missed slot when a tick is
skipped or coalesces. The existing `SEND_BATCH_DEADLINE` is an allowance after that opportunity,
not the native queue timer. Only after the first whole required write can a quiet window be
healthy. A terminal failure is current; an unresolved slot is stale strictly after its allowance.
A later genuine complete write from the same active binding can recover it. Disable, replacement
and a new HA leader require fresh evidence but do not force a poll or replay a missed one.

The mark travels off wire through the scoped writer. Its completion covers all queued resources
in the write, across shards and sink requests. A failed coalesced sink call fails all receipts
in that call because an accepted prefix cannot be attributed. The queue and push diagnostics
are otherwise unchanged. HTTP 204 is still unverified and HTTP 202 deferred; a locally complete
write does not prove acceptance, persistence, or backend readback. In a mixed lane the legacy
aggregate is fed only by unconverted bindings and must be healthy in addition to each scheduled
binding. The exported manifest is intent, not a per-binding completion or deadline record.

## 7. Invariants (each enforced by types/asserts/tests — never comments alone)

Metric mechanics
- **I1** Prometheus-shaped metrics use remote_write with final pre-mangled names. Explicit native
  OTLP metric lanes use ResourceMetrics with native instrument names. The OTel metrics SDK is banned
  **on the synthetic-data path** (`internal/selfobs` instruments only the generator itself — I34).
- **I2** Synthetic OTLP traces, metrics and logs use hand-encoded protos and multi-Resource exports;
  enabled signal classes determine which writers are wired. No synthetic lane uses the OTel SDK.
- **I2b** Pyroscope profiles go via `sink/pyroscope` (push.v1 connect-unary, vendored pprof/push protos,
  hand-built — never the pyroscope-go SDK on the synthetic path). Profile↔trace **span profiles** ride the
  I10 `ledger.ActiveFor` bridge and are **workload-lane only** — constructs never tag `span_id` (I9). The
  substrate `k8s_profiling` construct carries no blueprint label (I21); workload SDK-push lanes are
  ScopeBlueprint. Profile-type strings + labels are sourced from `signals/profiles.md` (I33), never invented.
- **I3** Counters/histograms are CUMULATIVE across ticks — push running totals, never deltas.
- **I4** `le` formatting is ingestion-path-dependent (LEBare vs LEDotZero); some span-metric
  families are NATIVE histograms (no `_bucket`/`le`) — honor whichever form the real source emits.
- **I5** CloudWatch `_sum` series are PER-PERIOD GAUGES — never `rate()`; constructs document it.
- **I6** CloudWatch naming convention is law (`aws_<ns>_<metric snake, consecutive-caps kept>_<stat>`;
  `dimension_<Name>` preserving CW casing; traps: `cpuutilization`, `5_xx`, `un_healthy`, `ebsread_bytes`).
- **I7** Each blueprint shares one fixed-minute `series_budget` across remote-write samples and OTLP metric data points. The global `SERIES_CAP` limits each remote-write batch after sharding.
- **I8** RNG is goroutine-safe (`math/rand/v2`) — no shared `*rand.Rand`.

Correlation & identity
- **I9** Request-scoped IDs are minted ONLY by the ledger. Constructs use the standalone
  event helper in §2, not the per-blueprint workload ledger.
- **I10** Two cadences: fast master mint returning the batch; metric ticks read Active() at the
  default ≥60s cadence unless that blueprint explicitly declares a ceiling-bounded `high_dpm`
  interval. Its `SeriesBudget` remains a fixed per-minute allowance regardless of cadence;
  trace/log lanes handed the exact batch, emitted once by construction.
- **I11** Deterministic per-request RenderOffset from TraceID; `Start` stays the windowing key.
- **I12** Deterministic fixtures: sha256 of stable seeds; EC2↔node and DB↔cloud identity resolved
  ONCE by the composition root.
- **I13** No sentinels: an absent dimension is OMITTED — never `""`/`"NA"`.

Cardinality & labels
- **I14** UUID-class keys are NEVER Mimir labels or Loki stream labels — attrs/structured metadata
  only; the Loki sink asserts per push.
- **I15** Per-sink forbidden label sets (legal-in-Mimir ≠ legal-in-Loki-stream).
- **I16** When a real exporter's defaults under-disambiguate (KSM kube_ingress_*), inject `cluster`.
- **I17** The blueprint selector is stamped in exactly ONE place — the scoped writer, which clones
  before stamping (Collect() aliases live label maps).

Composition
- **I18** Constructs contain ZERO blueprint-name references (grep test over the catalog).
- **I19** NOTHING is derived from a blueprint's positional index; determinism seeds are
  name-derived. (The predecessor's trace-ID nonce is retired: per-blueprint ledgers mint independent
  random trace IDs, so cross-blueprint Frankentraces cannot occur.)
- **I20** No fold/strip transform layer exists — blueprints declare topology directly.
- **I21** Scope is explicit per construct kind (§5); substrate families never fan per blueprint.

Conformance & content
- **I22** Vendor-app conformance = exact discovery/join series (build_info with "v"-prefixed Alloy
  version, helm/agent build_info, cluster+job labels on logs, OpenCost/Kepler). Constructs own
  version canonicalization.
- **I23** The generic gen_ai path strips content-bearing fields. The `ai_agent` Sigil/profile
  exception and the distinct bounded-app subset are defined in `signals/sigil.md`, including
  their capture-mode-controlled native/trace content and supported-shape restrictions.
  The Alloy health content counters and zero-valued leak gauge are synthetic modeled signals,
  not independent evidence that arbitrary payloads have been inspected or stripped.

Ops
- **I24** Control-plane JSON round-trips zero/false — NO `omitempty` on knobs; regression test.
- **I25** Docker state mount = DIRECTORY bind, owned by uid 65532.
- **I26** Control CORS echoes request headers for trusted browser origins only (own origin plus
  `CONTROL_ALLOWED_ORIGINS`); GETs side-effect-free. Without a token, `/control/` answers only to
  loopback names and the hosts of those origins (public probes excepted).
- **I27** `.env` parser strips inline `# comments`.
- **I28** Generators write artifacts to explicit `--out` paths, never via stdout redirect.
- **I29** Container restart = counter reset = clean rate() window (no counter state volume);
  the control snapshot persists (/data dir). Graph2otel area overrides belong to the loaded
  runner binding, not the snapshot. A replacement binding starts from the admitted declaration.
- **I30** Self-observability uses its OWN credential triplet behind a seam.

Shape & verification
- **I31** Diurnal is a flat-topped business-hours PLATEAU; weekends down; non-prod →~0 weekends;
  incidents schedulable/staggered/time-boxed with end-to-end request correlation intact.
- **I32** `DRY_RUN` + `-once -dump` prints the FULL inventory of distinct series names + label keys
  for offline diff against signals/.
- **I33** the signals/ catalogue (indexed by SIGNALS.md) is the authoritative contract; per-construct adversarial review of emitted
  data against it at each wiring checkpoint.

Self-observability (the generator's own telemetry — §6.1)
- **I34** `internal/selfobs` is the SOLE OTel SDK user, for the synthkit PROCESS's own telemetry to a
  SEPARATE stack via its own credential triplet (never `GC_TOKEN`); default-off; decoupled from
  `DRY_RUN`; never installs OTel globals. It reaches the synthetic path only through two stdlib-only
  seams — `pushhook.Observer` (sink push outcomes) and `runner.TickFunc` (per-tick spans) — so the
  sinks and runner never link the SDK. nil seam ⇒ byte-for-byte unchanged behaviour. Constructs/
  workloads NEVER import the SDK, `selfobs`, `profiling`, or `pushhook`.

Incident model + live scaling (§3.2–3.3)
- **I35** Incident DEFINITION (construct vocabulary + blueprint scenarios) is completely separate from
  ACTIVATION (control-plane `POST /control/scenarios` or scheduled windows). A construct's physics
  fire only when the runner's `shape.Engine.Live` hook or a scheduled entry names that mode — the
  construct never polls the control plane.
- **I36** `GET /control/schema` is always DERIVED from the loaded blueprints + construct registry
  (modes, targets, scenarios, live scaling state). No hardcoded descriptor list is returned when a
  `SchemaSource` is wired. Scenario POSTs and scaling POSTs are unavailable (400) when no
  `SchemaSource` is configured.
- **I37** Live pod scaling moves ONLY the ordinal loop bound in `liveCluster`; it never mutates
  shared fixture state. Node count cascades from the same pure `fixture.DeriveNodes` call both
  k8scluster and ec2 use — cross-construct agreement is guaranteed by shared determinism, not shared
  state (I12-compatible). Scale-DOWN retires series via `state.DropWhere`; state has no TTL.
- **I38** `internal/failuremode` and `internal/scale` are leaf packages (no synthkit-tier imports)
  and are in the archtest construct/workload import allowlist. Constructs/workloads MUST NOT import
  any other runner/blueprint/control/selfobs package.

Custom-telemetry DSL (`app` workload — §2)
- **I39** The DSL capability matrix is load-enforced: a high-card `ref` (the `internal/highcard`
  canonical set — `trace_id`/`span_id`/`request_id`/`session_id`/`correlation_id`/`run_id`/`plan_id`/
  `user_id`/`portkey_trace_id`) is REJECTED in any metric label or Loki stream-label and allowed ONLY
  in a log body / span attribute. `internal/highcard` is the single source of truth shared by the
  loki + promrw sinks AND the DSL validator — they cannot drift (agreement test). `internal/highcard`
  and `internal/telemetryspec/` are in the archtest allowlist (mechanic libs, like cw/genai).
- **I40** A DSL value model feeding a metric/stream LABEL must be `const`/`const_str`/`enum` with a
  total, non-empty domain (enum labels expand to the FULL cross-product every tick); `int_range`/
  `normal`/`ref`/etc. are rejected as label sources — so the `-once -dump` name+label-key inventory
  is run-stable (I32). Numeric metric values and log/span values follow the
  [canonical capability matrix](docs/workloads.md#telemetry-dsl); `shape.incident_value` is metric-only.
  The `app` workload auto-stamps node identity on every series/stream/span before author labels, so
  two nodes sharing a profile never produce duplicate series.
- **I41** Sink DELIVERY is decoupled from EMISSION. Each signal's scoped writer feeds a bounded
  in-memory queue (`internal/sink/queue`, a `core.{Metric,Log,Trace,Pyroscope}Writer` decorator):
  a construct's `Write` enqueues (non-blocking under capacity) and background senders batch by
  size-or-deadline before calling the real sink. Slow delivery is absorbed only while queue
  capacity remains; a full shard applies backpressure to its producers. Items are sharded by IDENTITY
  (metric name+labels, stream labels, profile labels; traces round-robin since Tempo is order-free),
  so successive snapshots of one series always reach the same ordered sender — preserving the
  timestamp order cumulative counters (I3) require. There is NO disk WAL (synthetic data regenerates
  on restart). Backpressure on a full queue blocks the tick (never drops) and is surfaced via a
  rate-limited WARN log + the `synthkit.queue.enqueue_blocked` self-obs counter. `RunOnce` `Flush`es
  synchronously before returning (so `-once` delivery is complete and surfaces push errors); the
  `-once -dump` inventory is recorded pre-queue and is unaffected. The queue is stdlib-only and never
  links the OTel SDK (preserving the §6 ban); self-obs reads it via the stdlib `queue.Observer` seam
  and the runner's `QueueDepths()` provider (`synthkit.queue.depth`).
- **I42** Causal request state agrees across consumers by shared determinism, not shared state:
  every consumer compiles its own `causal.Model` from the one resolver-injected `Set` and the
  runner advances every `causal.Advancer` on each master tick, so states are equal at every 5 s
  grid point (exact for scheduled faults; live faults sampled per master tick). `internal/causal`
  imports only the standard library and `internal/failuremode`, never reads the wall clock or the
  shape engine's RNG, and is in the archtest construct/workload import allowlist. A blueprint
  without `resources:` builds no model and its output is unchanged.

## 8. Module layout

```
synthkit/
├── cmd/synthkit/            main: config → load blueprints → registry → runner loop
├── cmd/sm-provision/        one-shot Synthetic Monitoring provisioner (offline probe + checks)
├── blueprints/              example blueprints (k8s-minimal.yaml, k8s-full-stack.yaml, acme-ai-platform.yaml, …) — committed
├── ARCHITECTURE.md  SIGNALS.md (index)  signals/ (per-area contract)  AGENTS.md  CLAUDE.md  README.md  cantfind.md
├── docs/superpowers/        gitignored scratch (plans/specs — never committed)
└── internal/
    ├── core/                frozen seams: SignalClass, Scope, World, Construct, Workload, registry
    ├── config/              .env + process-env loader (DRY_RUN default true, inline-# strip; self-obs/profiling triplets)
    ├── fixture/             shared-identity vocabulary + deterministic seed helpers
    ├── ledger/              request-correlation master clock (Minter, Request, ring)
    ├── shape/               diurnal plateau + weekly + noise + schedulable incidents
    ├── state/               sink-correctness layer (cumulative counters, histogram expansion, le styles)
    ├── cw/                  shared CloudWatch stat-expansion mechanic (StatSet/EmitStats; peer of state)
    ├── pipelinerun/         shared deterministic declared-pipeline timeline; no telemetry names
    ├── causal/              shared deterministic request-resource model (resource axis, per-arrival effects); no telemetry names
    ├── failuremode/         failure-mode vocabulary types (Mode/Axis/MultiAxis); leaf — no synthkit-tier imports
    ├── scale/               live scaling overrides (atomic snapshot; lock-free tick hot path); leaf
    ├── sink/{promrw,otlp,loki,faro}   each carries an optional pushhook.Observe field (self-obs seam; nil = unchanged)
    ├── pushhook/            stdlib-only sink↔self-obs seam (push outcomes; no SDK, no cross-imports)
    ├── selfobs/             self-observability: OTel SDK → SEPARATE stack (sole SDK user; §6.1)
    ├── profiling/           continuous Pyroscope profiles → SEPARATE stack (§6.1)
    ├── blueprint/           YAML schema + strict loader + topology resolver + ValidateSet (wiring layer)
    ├── runner/              composition root: catalog wiring, scoped writers, two-cadence scheduler
    ├── construct/<kind>/    the catalog — one package per construct, zero cross-imports
    ├── workload/webservice/ the v1 workload (RED + traces + logs + optional RUM)
    ├── control/             schema-driven control plane + embedded operator UI    (Phase 6)
    ├── jsondata/            in-process Infinity JSON host                          (Phase 6)
    ├── fleet/               fake Fleet Management collector registration          (Phase 6)
    │                        (runner→fleet→construct/fleetmgmt is the one sanctioned edge: roster reuse)
    ├── archtest/            isolation + catalog-isolation + import-allowlist tests
    └── integration/         cross-construct identity-join + scoping DoD gate
```

AI/LLM is IN scope (Spec 2b ban lifted): tech-native AI metric constructs (bedrock, agentcore,
portkey_gateway/poller, langsmith_platform/eval, snowflake) plus a workload-AI lane that attaches
gen_ai trace hops + `gen_ai_client_*`/`gen_ai_server_*` metrics + correlated AI logs via the
Workload seam + the ledger (exactly as predicted). The gen_ai vocabulary lives in `internal/genai`
(a mechanic lib, peer to `internal/cw`). The OTel-metrics-SDK ban still holds on the synthetic path
(gen_ai metrics go via promrw final names; spans via the hand-encoded OTLP seam — §6.1). All
customer identity stays blueprint-only.

## 9. Verification

1. `just check` is the final pre-commit gate; use focused package checks during development.
2. `DRY_RUN=true synthkit -once -dump` → series/label inventory diffed against signals/.
3. De-Rochification gate: grep test (no customer names / customer-specific strings in the catalog) + substrate
   no-blueprint-label test + construct-imports test (no construct imports another construct).
4. Independently review changed signal shapes against signals/ and follow the contributor review gate.
5. For authorized live verification, record the exact source/image and backend readback separately
   from local proof. Historical smoke tests do not certify a current deployment.
   Runbook: [docs/RUNBOOK.md](./docs/RUNBOOK.md).
