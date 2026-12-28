export interface FailureSetting { enabled: boolean; intensity: number; scope: string }
export interface State {
  volume_multiplier: number;
  chat_metadata_only?: boolean;
  disabled_blueprints: string[];
  failures: Record<string, FailureSetting>;
  active_scenarios: string[];
  scaling: Record<string, number>;
  disabled_constructs: string[];
  disabled_kinds: string[];
  span_metrics_blueprints: string[];
  runtime_incidents: RuntimeIncident[];
  blueprint_sources: SourceView[];
  live_blueprints?: LiveBlueprint[];
}

// Persisted live record returned by GET /control/state, including records skipped on restore.
export interface LiveBlueprint {
  name: string;
  namespace: string;
  yaml: string;
  owner: string;
}

export interface LiveApplyResponse {
  status: "applied";
  blueprint: string;
  owner?: string;
}

// One built capability from GET /control/graph2otel/areas, also returned by a POST.
export interface Graph2otelAreaStatus {
  blueprint: string;
  area: string;
  requested_enabled: boolean;
  effective_enabled: boolean;
  pending: boolean;
  blocked_by: "" | "not_leader" | "blueprint_disabled" | "kind_disabled" | "construct_disabled";
}

// ── GET /control/incidents (control.RuntimeIncident) ──────────────────────────
// One operator-created scheduled incident (control-plane analogue of a blueprint
// `incidents:` entry), persisted into State.runtime_incidents. The POST /control/incidents
// body is this shape (ID is server-minted on create; the DELETE key). Source:
// internal/control/control.go (RuntimeIncident). At uses shape's schedule grammar.
export interface RuntimeIncident {
  id: string;          // server-minted; stable key for DELETE
  blueprint: string;   // owning blueprint (incidents are blueprint-scoped)
  mode: string;        // failure mode
  target: string;      // "" = blueprint-wide | target name | "<axis>:*"
  at: string;
  for: string;
  intensity: number;
}

// ── GET /control/inventory (control.InventoryReport) ──────────────────────────
// Live emission + cardinality inventory: per-blueprint rollups + per-construct
// detail + grand totals. Source: internal/control/inventory_types.go.
export interface ConstructInventory {
  kind: string;
  name: string;
  identity?: QueryIdentity;
  distinct_series?: number;
  capped?: boolean;
  metric_names?: string[];
  metric_label_keys?: string[];
  log_sources?: string[];
  log_label_keys?: string[];
  span_services?: string[];
  span_names?: string[];
  span_attr_keys?: string[];
}
export interface QueryIdentity {
  scope: "blueprint" | "substrate";
  labels: Record<string, string>;
}
export interface BlueprintInventory {
  blueprint: string;
  distinct_series: number;   // summed across constructs (metrics)
  metric_names: number;      // distinct union
  label_keys: number;        // distinct union
  constructs: ConstructInventory[];
}
export interface InventoryTotals {
  distinct_series: number;
  constructs: number;
  blueprints: number;
}
export interface InventoryReport {
  blueprints: BlueprintInventory[];
  totals: InventoryTotals;
}

// ── GET /control/status (control.StatusReport) ────────────────────────────────
// Sink readiness + per-blueprint emission rollup + persist health + dry-run flag.
// Source: internal/control/http.go (StatusReport), internal/pushstatus (SinkStat,
// BlueprintEmission), internal/control/control.go (PersistHealth).
export interface SinkStat {
  sink: string;
  last_success_ms: number;
  last_error_ms: number;
  last_error: string;
  last_error_code?: string;
  pushes: number;
  failures: number;
  last_items: number;
  last_status: number;
  total_items: number;
  rate_per_min: number;
  spark: number[];
  dry_run: boolean;
}
export interface QueueStat {
  sink: string;
  depth: number;
  blocked_enqueues: number;
  dropped_items: number;
  last_loss_ms: number;
  last_recovery_ms: number;
  current_loss: boolean;
  affected_shards: number;
  last_error_code: string;
}
export interface BlueprintEmission {
  blueprint: string;
  total_items: number;
  rate_per_min: number;       // rolling items/min (0 when <2 samples)
  spark: number[];            // recent per-push item counts, oldest→newest
}
export interface PersistHealth {
  last_ok_ms: number;
  last_error_ms: number;
  last_error: string;
}
// FM lifecycle health aggregate — mirrors internal/fleetstatus.FleetStat (json tags verbatim).
export type FleetReceiptState = "received" | "stale" | "unavailable" | "error";
export interface FleetCollectorStat {
  id: string;
  registered: boolean;
  heartbeat_healthy: boolean;
  last_heartbeat_ok_ms: number;
  receipt_state: FleetReceiptState;
  last_receipt_observed_ms: number;
  last_config_receipt_ms: number;
  config_digest?: string;
}
export interface FleetStat {
  collectors?: FleetCollectorStat[];
  registered: number;    // collectors currently registered
  heartbeat_healthy?: number; // registered collectors whose latest heartbeat succeeded
  heartbeats: number;    // total heartbeat attempts
  failures: number;      // failed ops (register/heartbeat/unregister)
  last_ok_ms: number;    // last successful op (epoch ms)
  last_heartbeat_ok_ms?: number; // last successful heartbeat (epoch ms)
  last_error_ms: number; // last failed op (epoch ms)
  last_error: string;
  last_error_code: string;
  dry_run: boolean;
}
export interface OptionalLaneDisposition {
  lane: string;
  requested: boolean;
  state: "enabled" | "partial" | "disabled" | "unsupported";
  reason: string;
  declaration: string;
  emitter: string;
  verification: "not_required" | "not_attempted" | "verified" | "failed";
  missing_fields: string[];
}
export interface StatusReport {
  sinks: SinkStat[];
  queues?: QueueStat[];
  by_blueprint?: Record<string, BlueprintEmission>;
  fleet?: FleetStat;          // fleetstatus.FleetStat — FM lifecycle health
  optional_lanes?: OptionalLaneDisposition[];
  persist: PersistHealth;
  dry_run: boolean;
  readiness?: ReadinessReport;
}

export interface LaneStatus {
  name: string;
  configured: boolean;
  disabled: boolean;
  disabled_reason: string;
  attempted: boolean;
  last_attempt_ms: number;
  last_success_ms: number;
  last_error_ms: number;
  last_error: string;
  last_error_code?: string;
  current_error: boolean;
  stale: boolean;
  state: "unconfigured" | "disabled" | "not_attempted" | "error" | "stale_success" | "success";
  live_ready: boolean;
}
export interface ReadinessReport {
  running: boolean;
  http_ready: boolean;
  ready: boolean;
  live_ready: boolean;
  setup_required: boolean;
  blueprints: { loaded: number; skipped: number; active: number };
  persisted_state: { writable: boolean; error: string };
  lanes: LaneStatus[];
  reasons: string[];
  reason_codes?: string[];
}

// ── GET /control/diagnostics (control.Diagnostic) ─────────────────────────────
// Load-time diagnostics, errors first. Source: internal/control/diagnostics.go.
export interface Diagnostic {
  level: string;     // "error", "warning" or "info"
  source: string;    // blueprint name or source file path
  category: string;  // loader stage, such as "load", "resolve", "incident" or "selection"
  message: string;
  time: string;      // RFC3339 (UTC)
}

// ── GET /control/schema (control.Schema) ──────────────────────────────────────
// The rich, blueprint-derived knob catalogue (operator-audience). Source:
// internal/control/control.go (Schema + Descriptor/ModeInfo/TargetInfo/ScenarioInfo/
// ConstructInfo/BlueprintMetaInfo). The default (no schema source) path serves the bare
// Descriptor[] catalogue instead, and the ?audience=customer variant trims fields — the
// views request the operator schema, so this types the full shape.
export interface Descriptor {
  key: string;
  type: string;
  help: string;
  default: unknown;
  min: number;
  max: number;
}
export interface ModeInfo {
  name: string;
  axis: string;
  help: string;
}
export interface ScalableInfo {
  dimension: string;
  min: number;
  max: number;
  default: number;
  current: number;
}
export interface TargetInfo {
  blueprint: string;
  name: string;
  axis: string;
  scalable: ScalableInfo | null;   // non-null ⇒ live-scalable
}
export interface EffectInfo {
  mode: string;
  target: string;
  intensity: number;
}
export interface ScenarioInfo {
  blueprint: string;
  name: string;
  title: string;
  summary: string;
  effects: EffectInfo[];
  active: boolean;
}
export interface ConstructInfo {
  blueprint: string;
  kind: string;
  name: string;
  enabled: boolean;
}
// MetaFields is flattened (embedded) onto BlueprintMetaInfo/EnvMetaInfo — all omitempty.
export interface MetaFields {
  description?: string;
  tags?: string[];
  owner?: string;
  links?: Record<string, string>;
  category?: string;
}
export interface EnvMetaInfo extends MetaFields {
  name: string;
}
export interface BlueprintMetaInfo extends MetaFields {
  name: string;
  environments?: EnvMetaInfo[];
  cost_projection?: BlueprintCostProjection;
}
export interface BlueprintCostProjection {
  metric_instances: number;
  metric_interval: string;
  dpm_per_series: number;
  projected_series?: number;
  projected_dpm?: number;
  unbounded?: boolean;
}
export interface Schema {
  volume_multiplier: Descriptor;
  recorded_chats?: { blueprint: string; workload: string; capture_mode: "full" | "metadata_only" }[];
  blueprints: string[];
  blueprint_meta?: BlueprintMetaInfo[];   // optional, parallel to blueprints
  modes: ModeInfo[];
  targets: TargetInfo[];
  scenarios: ScenarioInfo[];
  constructs: ConstructInfo[];
  kinds: string[];
}

// ── GET /control/config (control.ConfigView) ──────────────────────────────────
// Redacted runtime config: secret field values are NEVER included — only a `configured`
// bool. 404 when no config view is wired. Source: internal/control/configview.go.
export interface ConfigField {
  key: string;          // env var name, e.g. "GC_PROM_RW"
  value: string;        // literal for non-secrets; "" for secrets
  secret: boolean;      // true ⇒ value redacted
  configured: boolean;  // for secrets: whether a value is set
}
export interface ConfigGroup {
  title: string;
  fields: ConfigField[];
}
export interface ConfigView {
  groups: ConfigGroup[];
}

// ── GET /control/health (healthPayload from cmd/synthkit/main.go) ─────────────
// Process metrics from Go runtime (processMetrics struct in main.go).
export interface ProcessStats {
  goroutines: number;   // runtime.NumGoroutine()
  heap_bytes: number;   // ms.HeapAlloc
  gc_count: number;     // ms.NumGC
}
// Per-construct tick health (healthstatus.ConstructHealth).
export interface ConstructHealth {
  blueprint: string;
  kind: string;
  name: string;
  ticks: number;
  errors: number;
  last_outcome: string;   // "ok" | "error"
  last_error: string;
  last_tick_ms: number;
  last_dur_ms: number;
  p95_dur_ms: number;
  spark: number[];        // recent dur in ms, oldest→newest
}
// Per-blueprint cycle health (healthstatus.BlueprintHealth).
export interface BlueprintHealth {
  blueprint: string;
  cycles: number;
  dropped_ticks: number;
  last_cycle_ms: number;
  cycle_spark: number[];  // recent cycle durations in ms, oldest→newest
}
// Full /control/health payload (healthPayload in main.go).
export interface HealthReport {
  constructs: ConstructHealth[];
  blueprints: BlueprintHealth[];
  process: ProcessStats;
}

// ── GET /control/incidents (control.IncidentInfo[]) ───────────────────────────
// Declared (blueprint `incidents:`) + runtime (operator-created) incidents merged, with
// authoritative active_now computed in Go. 404 when no incident source is wired. NOTE: the
// route returns a bare array of these, not a wrapper object. Source: internal/control/control.go.
export interface IncidentInfo {
  source: string;         // "declared" | "runtime"
  id: string;             // runtime only ("" for declared)
  blueprint: string;
  mode: string;
  target: string;
  at: string;             // "" for declared (parse schedule_spec UI-side)
  for: string;            // "" for declared
  schedule_spec: string;
  intensity: number;
  active_now: boolean;
}

// ── GET /control/blueprint-schema (blueprintschema.Doc) ───────────────────────
// The live-derived blueprint authoring schema (sections → fields). Fetched lazily
// on mount by the Schema view — NOT part of the polled store snapshot. 404s when
// the schema generator is not wired. Source: internal/blueprintschema/schema.go.
export interface BpSchemaField {
  key: string;
  type: string;
  doc?: string;
  optional?: boolean;
  repeated?: boolean;
  enum?: string[];
  fields?: BpSchemaField[];
}
export interface BpSchemaSection {
  title: string;
  path?: string;
  doc?: string;
  kind?: string;
  group?: string;
  fields: BpSchemaField[];
}
export interface BpSchemaDoc {
  sections: BpSchemaSection[];
}

// ── GET /control/blueprints/{pending,staged,sources} (control blueprint DTOs) ──
// External/custom blueprint management. Each route 404s when blueprint admin is not wired.
// These DTOs have NO raw-token field by design (SourceView carries only the env-var NAME).
// Source: internal/control/blueprints.go.
export interface PendingChanges {
  added: string[];     // namespaced names staged but not in boot manifest
  removed: string[];   // in boot manifest but no longer staged
  changed: string[];   // git sources whose latest SHA != applied SHA
  restart: boolean;    // any of the above non-empty
}
export interface StagedBlueprint {
  name: string;
  provenance: string;
  source_id: string;
}
export interface SourceView {
  declared?: boolean;     // externally owned; console edits/deletes are refused
  id: string;             // stable slug, also the on-disk dir name
  name: string;           // human label
  namespace: string;      // prefix applied to its blueprints
  url: string;            // https://… (no SSH)
  ref: string;            // e.g. "refs/heads/main"
  subpath: string;        // dir within repo holding *.yaml ("" = root)
  token_env_var: string;  // NAME of env var holding the token ("" = public)
  fetched_sha: string;
  fetched_file_count: number;
  effective_names: string[] | null;
  observed_sha: string;
  last_fetch_ms: number;
  last_err: string;
  loaded_sha: string;
  pending_restart: boolean;
  loaded_names: string[] | null;
  skipped: string[] | null;
}
// ValidationResult — POST /control/blueprints/validate outcome (not polled; typed for the
// view's mutation path). Source: internal/control/blueprints.go.
export interface ValidationResult {
  ok: boolean;
  name: string;          // bare name from YAML (pre-namespace)
  cardinality: number;   // projected distinct series (-1 if estimate unavailable)
  estimated: boolean;    // true = multiplier fallback, not exact projection
  diagnostics: string[]; // load errors / warnings
}
