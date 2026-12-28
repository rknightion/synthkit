// SPDX-License-Identifier: AGPL-3.0-only

// Package app implements the v1 "app" workload (Spec 5): a blueprint-declared service GRAPH of
// first-class, typed service nodes, each emitting its own request-correlated spans + logs and its
// own scraped metrics via the custom-telemetry DSL (internal/telemetryspec). ONE request-flow
// workload mints invocations at the entry node and projects ONE trace across the whole graph (the
// single-trace-many-hops mechanism, preserved — a node is NOT its own core.Workload; the runner
// dispatches by the single string req.Workload).
//
// Kind: "app"  (coexists with — does NOT replace — "web_service": the simple single-service kind).
// Signals: Metrics + Traces + Logs.
// Interval: 60s by default; an explicit, ceiling-bounded blueprint high_dpm interval may override it (I10).
//
// Realism lives in the NAMES (real metric/label/field names, sourced from signals/, via the DSL);
// genericity lives in the ARCHITECTURE (all service identity/topology/shapes are blueprint-declared,
// zero customer tokens here). NO OTel SDK: metrics via promrw final names, spans via the
// hand-encoded OTLP seam, logs via Loki — the same hard rule as web_service.
package app

import (
	"fmt"
	"math"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/rknightion/synthkit/internal/causal"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/failuremode"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/pyroscope"
	"github.com/rknightion/synthkit/internal/state"
	"github.com/rknightion/synthkit/internal/telemetryspec"
)

const (
	kind     = "app"
	interval = 60 * time.Second

	// serviceVersion is the default semver stamped on service.version when a node declares no override.
	serviceVersion = "1.0.0"
)

// versionOr returns the node's declared version override, or the serviceVersion default when empty.
func versionOr(v string) string {
	if v == "" {
		return serviceVersion
	}
	return v
}

// Config is the YAML config for the app workload: a service graph + an entry traffic envelope.
// Unknown fields are rejected by strict yaml.v3 decoding at blueprint load.
type Config struct {
	AgentPipeline *AgentPipeline `yaml:"agent_pipeline"`
	// RecordedChats shares fictional questions and capture mode across recorded_chat services.
	RecordedChats *RecordedChats `yaml:"recorded_chats"`
	// Automation optionally emits a bounded sequential approval/task/HTTP-attempt recipe.
	Automation *AutomationFlow `yaml:"automation"`
	// Services are the graph's nodes (typed services + their call edges).
	Services []ServiceNode `yaml:"services"`
	// Traffic shapes the entry node's invocation volume (the correlated narrative sample).
	Traffic Traffic `yaml:"traffic"`
	// OTel enables the native OTLP metrics lane for inline service-node DSL instruments.
	// Absent (nil) or Metrics=false leaves the established promrw path unchanged. Catalog
	// profiles remain on promrw; they are not re-spelled into the native envelope.
	OTel *OTelObs `yaml:"otel"`

	// Models is the set of valid (model, provider) routings this app's requests draw from. The minter
	// picks ONE pair per request and stamps it into the correlation, so the gen_ai spans + gateway
	// export logs of every gen_ai-composed node carry the REAL model AND provider (the names-are-law
	// value behind the gen_ai_client / gateway_export_log profiles). Pairing them (vs two independent
	// lists) prevents impossible combinations like a Claude model on the Azure-OpenAI provider. Empty
	// ⇒ a non-AI app. These feed body/attr FIELDS only (never labels), so the per-request draw does
	// not affect the -dump inventory (I32). Values are blueprint-declared (customer model lists stay
	// out of the catalog).
	Models []ModelChoice `yaml:"models"`

	// ShapeProfile optionally gives this workload its own daily load curve (timezone, business
	// hours, weekend factor) instead of the blueprint's shared curve. It drives entry request
	// volume and every shape-scaled metric of the workload. Omitted keeps the blueprint curve.
	ShapeProfile *ShapeProfile `yaml:"shape_profile"`

	// resources is the blueprint's declared causal resources, injected by the resolver
	// (UseResources) when the blueprint declares any; empty otherwise.
	resources causal.Set
}

// ShapeProfile is a per-workload diurnal load curve: a floor before ramp_up_start_hour, a smooth
// ramp to the 1.0 plateau at plateau_start_hour, the plateau until plateau_end_hour, a smooth
// ramp back to the floor at ramp_down_end_hour. Hours are local wall-clock hours in [0,24] and
// must be non-decreasing in that order. Each omitted field keeps the blueprint curve's default
// (floor 0.1, 6/10/16/20). The blueprint's master volume, pause and incidents still apply.
type ShapeProfile struct {
	// Timezone is the IANA zone the hours are read in. Empty uses the blueprint timezone (the
	// first region's when the blueprint declares regions).
	Timezone string `yaml:"timezone"`
	// Floor is the overnight load fraction of the plateau, in [0,1]. Default 0.1.
	Floor *float64 `yaml:"floor"`
	// RampUpStartHour is the local hour the morning ramp starts. Default 6.
	RampUpStartHour *float64 `yaml:"ramp_up_start_hour"`
	// PlateauStartHour is the local hour full load is reached. Default 10.
	PlateauStartHour *float64 `yaml:"plateau_start_hour"`
	// PlateauEndHour is the local hour the evening ramp starts. Default 16.
	PlateauEndHour *float64 `yaml:"plateau_end_hour"`
	// RampDownEndHour is the local hour the floor is reached again. Default 20.
	RampDownEndHour *float64 `yaml:"ramp_down_end_hour"`
	// WeekendFactor multiplies Saturday and Sunday load (>= 0). Omitted keeps the blueprint
	// defaults: 0.3 for metrics, 0.2 (production) or 0.02 (non-production) for request volume.
	WeekendFactor *float64 `yaml:"weekend_factor"`
}

// OTelObs is the per-workload native-OTLP metrics switch. Metrics gates emission;
// false (the zero value) means no native metrics lane is declared.
type OTelObs struct {
	Metrics bool `yaml:"metrics"`
}

func (c *Config) otelMetricsEnabled() bool { return c.OTel != nil && c.OTel.Metrics }

// ModelChoice is one valid (model, provider) routing — paired so a request never draws an impossible
// combination. The app minter draws one ModelChoice per request → ledger.Request.Model/Provider.
type ModelChoice struct {
	Model    string `yaml:"model"`    // gen_ai.request.model (e.g. gpt-4o, claude-3.5-sonnet)
	Provider string `yaml:"provider"` // gen_ai.provider.name (e.g. azure-openai, bedrock)
}

// AgenticFlow declares the in-process LangChain/LangGraph orchestration shape a node runs per request.
// When set on a node, the app workload emits a NESTED gen_ai-semconv span subtree INSIDE that node's
// SERVER span (same service.name — orchestration is in-process, not separate services): one
// invoke_workflow span → one invoke_agent span (an agent drawn from Agents per request) → a
// deterministic subset of that agent's execute_tool spans → a chat <model> leaf (the LLM call), UNLESS
// OmitChat is set. The matching traces_spanmetrics_* + service-graph series can be generated by a
// Grafana Cloud metrics-generator FROM these emitted spans (span_name/span_kind dimensions) when a
// blueprint is not opted into synthkit's own span-metric emission — so span-name-scoped dashboards
// populate without synthkit fabricating them. gen_ai vocab + span names come from internal/genai (semconv-validated);
// content keys are never stamped.
type AgenticFlow struct {
	// Workflow is the LangGraph graph name → span "invoke_workflow <Workflow>" (gen_ai.workflow.name).
	Workflow string `yaml:"workflow"`
	// Agents is the pool of agents the workflow can invoke; one fires per request (deterministic draw).
	Agents []AgentDecl `yaml:"agents"`
	// OmitChat drops the chat <model> leaf — set where a CONNECTED gateway/llm hop already models the
	// LLM call (WS2/WS3 Path-B gateway span) so the LLM hop is not double-counted. WS1 (API-poll, no
	// connected gateway) leaves it false: the in-process chat span IS the observed LLM call.
	OmitChat bool `yaml:"omit_chat"`
}

// AgentDecl is one declarable agent in an AgenticFlow: a name (→ "invoke_agent <Name>",
// gen_ai.agent.name) and a pool of tools it may call (→ "execute_tool <tool>", gen_ai.tool.name).
type AgentDecl struct {
	Name  string   `yaml:"name"`
	Tools []string `yaml:"tools"`
}

// PageDecl is one browser-side page/view in a RUM navigation inventory (frontend entry nodes only).
// Page-views are RUM-ONLY: they model the session navigation a user does AROUND the traced action
// (load dashboard → browse library → open editor …) and emit NO backend trace and NO gen_ai — so
// enriching the FEO session view never inflates the backend's gen_ai request/token/cost metrics.
// This is distinct from `routes:`, which ARE the backend-calling (traced end-to-end) actions.
// Page/view/action NAMES live in the blueprint (the app-specific identity layer), never the catalog
// (three-tier rule) — the workload consumes them generically.
type PageDecl struct {
	Path    string   `yaml:"path"`    // SPA route → page_id / view_name / page_url (e.g. /document-library)
	Name    string   `yaml:"name"`    // human view name (e.g. "Document Library")
	Actions []string `yaml:"actions"` // slash-free user-action intents on this page (e.g. ["search documents","open document"])
}

// ServiceNode is one node of the service graph: a first-class backend service with composable
// (catalog profile) and/or inline (DSL) telemetry, its own replica scale bounds, and its call
// edges. Node names are UNIQUE within the graph — the node identity is auto-stamped on every
// emitted series/stream/span (so two nodes sharing a profile never collide; B3).
type ServiceNode struct {
	// RecordedChat emits one Agent Observability model call inside this service's request span.
	RecordedChat       *RecordedChat `yaml:"recorded_chat"`
	AgentObservability *AgentBinding `yaml:"agent_observability"`
	Name               string        `yaml:"name"`    // unique graph identity (service / service_name label)
	Type               string        `yaml:"type"`    // span semantics + profile fit (registry + default fallback)
	Runtime            string        `yaml:"runtime"` // go|jvm|node|python (informational; selects runtime profile)
	Entry              bool          `yaml:"entry"`   // the request entry point (mints invocations)
	// Namespace is the k8s namespace for this service. Default (empty) = node name (one namespace per
	// service, the historic default). When set, the namespace propagates to BOTH the k8s substrate
	// placement (fixture.Workload.Namespace → kube_pod_* kube_deployment_* namespace label) AND the
	// app workload's own emitted telemetry (namespace / k8s_namespace_name metric labels,
	// service.namespace / k8s.namespace.name OTLP resource attrs, Loki namespace stream label). This
	// keeps the two signal families consistent — a real OTel-instrumented pod in namespace "datagen"
	// emits k8s.namespace.name=datagen in both its kube-state-metrics AND its OTel resource block.
	Namespace string `yaml:"namespace"` // k8s namespace; default = node name
	// Context / UseCase / Team are the §5 resource-attr canon (optional; AI blueprints only).
	// Empty ⇒ OMITTED (I13). Context ∈ {Platform, ContentGen, DataGen}; Team is set per blueprint (blueprint-only identity).
	// Emitted as bounded metric labels (context/use_case) + resource attrs (context/use_case/team).
	Context string `yaml:"context"`
	UseCase string `yaml:"use_case"`
	Team    string `yaml:"team"`
	// Version overrides the default service.version (the released image-tag intent, §5). Empty ⇒ the
	// serviceVersion default. Stamped on service.version (resource attr) + service_version (spanmetrics).
	Version  string   `yaml:"version"`
	Routes   []string `yaml:"routes"`   // request routes "{METHOD} {path}"; on the entry → drawn per request into r.Route (default "GET /"), on a callee → names its SERVER span (else the node name)
	Replicas int      `yaml:"replicas"` // pods for the node cascade (default 2); per-node scaling §6.6
	Profiles []string `yaml:"profiles"` // catalog profile-template names (resolved at load)
	// Signals controls this service's own telemetry; omitted block/keys leave all three enabled.
	Signals *NodeSignals `yaml:"signals"`
	// CustomMetrics are blueprint-owned metric names with mandatory config-only source citations.
	// They reuse the inline metric interpreter, state and optional native OTLP lane.
	CustomMetrics telemetryspec.CustomMetrics `yaml:"custom_metrics"`
	Metrics       []telemetryspec.MetricSpec  `yaml:"metrics"` // legacy inline metrics (the DSL escape hatch)
	Logs          []telemetryspec.LogSpec     `yaml:"logs"`    // inline custom log streams
	Spans         []telemetryspec.SpanSpec    `yaml:"spans"`   // inline custom spans (extra attrs on this node's span)
	Calls         []string                    `yaml:"calls"`   // downstream node names (the graph edges / propagation)
	// AddCallTime adds sequential calls (including retries and backoff) to this
	// service's own work on completion. Requires causal resources. A hold that
	// already covers a called dependency cannot also add its duration.
	AddCallTime bool `yaml:"add_call_time"`
	// DBInstance identifies the database or cache represented by this leaf.
	// A base name resolves to the same environment's suffixed fixture first,
	// then the exact name. The caller's CLIENT span carries the resolved
	// identity (postgresql, mysql, redis or mongodb for DocumentDB).
	DBInstance  string                  `yaml:"db_instance"`
	Pages       []PageDecl              `yaml:"pages"`        // RUM navigation inventory (frontend entry only; empty ⇒ single-page behavior). RUM-only page-views, never backend-traced.
	External    bool                    `yaml:"external"`     // remote/managed service in another team's estate (e.g. a SaaS gateway): still appears as a connected span/hop in the trace, but is NOT placed as a k8s deployment on the caller's cluster
	AgenticFlow *AgenticFlow            `yaml:"agentic_flow"` // in-process LangGraph orchestration → nested gen_ai span subtree (invoke_workflow→invoke_agent→execute_tool*→chat) on this node's SERVER span; nil = no agentic flow
	Pyroscope   *pyroscope.ProfilingCfg `yaml:"pyroscope"`    // per-node Pyroscope SDK-push profiling (nil = disabled)
	// Resources optionally pins this service's container CPU/memory requests/limits + cAdvisor usage
	// base on the cluster (kube_pod_container_resource_*). nil ⇒ the k8scluster construct's
	// deterministic per-workload size-class defaults apply (back-compatible). It is a placement fact:
	// the blueprint resolver copies it onto fixture.Workload.Resources, so the value only affects the
	// k8s substrate lane, never this workload's own emitted telemetry.
	Resources *fixture.WorkloadResources `yaml:"resources"`
	// Controller/HasHPA/VolumeClaims are placement facts (like Resources): the blueprint resolver
	// copies them onto fixture.Workload so this node is modelled as the right k8s controller kind
	// (Deployment default | StatefulSet) with optional HPA/PVC. They affect ONLY the k8s substrate
	// lane (KSM family, pod naming, PVC/HPA), never this workload's own emitted telemetry.
	// `controller: daemonset` is rejected on an app service node at resolve time (DaemonSets don't
	// emit app traces — spec Q4); declare a DaemonSet via a `runs_in_cluster` integration instead.
	Controller   string   `yaml:"controller"`    // ""(⇒deployment) | statefulset
	HasHPA       bool     `yaml:"hpa"`           // opt-in kube_horizontalpodautoscaler_* (Deployment/StatefulSet)
	VolumeClaims []string `yaml:"volume_claims"` // PVC template names → kube_persistentvolumeclaim_*/kubelet_volume_stats_*/pv cost
	// ErrorRate is the service's own failure fraction in [0,1]. On the entry it is the baseline
	// share of requests with a non-success outcome (split 50% 5xx, 30% 4xx, 20% 429, as before),
	// replacing the default 0.01; error_spike still raises from it. On a downstream service it is
	// opt-in: that service's hop fails (server span and span metrics included) on this fraction of
	// requests, independently of the entry, so a request fails with 1-(1-entry)(1-this) overall; a
	// request only the hop failed is an upstream 5xx. The build rejects it on a service the entry
	// cannot reach.
	ErrorRate *float64 `yaml:"error_rate"`
	// ShapeProfile overrides the workload's shape_profile for this service's metrics (and, on
	// the entry, the request volume). Each field it sets replaces the workload's; omitted fields
	// keep the workload's, then the blueprint default. Omitted keeps the workload's profile.
	ShapeProfile *ShapeProfile `yaml:"shape_profile"`
	// Uses names the declared environments[].resources a request meets on arrival at this
	// service, in order (resolved as "<name>-<lower(env)>" first, then the exact name). A capacity
	// resource (pool, concurrency, quota) or a rule applies at this service; a dependency (and every
	// credential of it, applied after it) applies to the call into this service, so the entry may
	// not use one. A service bound to a pool or concurrency resource takes its duration from the
	// resource's effective hold, one bound to a dependency from its latency; a queue here is the
	// producer side (an enqueue that fails only when the queue is full). Requires resources.
	Uses []string `yaml:"uses"`
	// RuleAfterCalls names one rule in uses to evaluate only after all calls succeed.
	// Omit it to evaluate every rule on arrival in uses order.
	RuleAfterCalls string `yaml:"rule_after_calls"`
	// CallPolicies is this service's per-callee client policy, keyed by names in calls:
	// timeout_ms (0 = none), retries (0..3), backoff_ms (doubled per resend), retry_on (5xx,
	// throttle, timeout, connect) and propagate_throttle (pass a callee 429 on as 429, not 503).
	// timeout_ms and backoff_ms are at most 600000. The service that calls the target never
	// resends a rule rejection or a credential failure. A rule rejection slower than timeout_ms
	// reaches the caller as a timeout (the client cannot know the cause), which retry_on timeout
	// resends. An upstream caller sees only the mapped status of an unabsorbed credential
	// failure (a 502) and resends it under retry_on 5xx. Requires resources.
	CallPolicies map[string]causal.CallPolicy `yaml:"call_policies"`
	// Worker marks the entry as a message consumer of traffic.from_resource: its root span is a
	// CONSUMER span and each request records the queue's backlog wait. Entry only.
	Worker bool `yaml:"worker"`
}

// ErrorOutcome is one weighted entry of an app's error_mix.
type ErrorOutcome struct {
	// Status is the HTTP status of the failed request, 400 to 599 (429 is a throttle).
	Status int `yaml:"status"`
	// Code is the error code recorded on the request (log detail); empty records the status.
	Code string `yaml:"code"`
	// Weight is this entry's relative share of failed requests, > 0.
	Weight float64 `yaml:"weight"`
}

func (e ErrorOutcome) errorCode() string {
	if e.Code != "" {
		return e.Code
	}
	return strconv.Itoa(e.Status)
}

// NodeSignals selects telemetry emitted by this service. Omitted block or key means enabled.
type NodeSignals struct {
	Traces  *bool `yaml:"traces"`  // This service's spans; nil = enabled.
	Logs    *bool `yaml:"logs"`    // This service's log streams; nil = enabled.
	Metrics *bool `yaml:"metrics"` // This service's app metrics; nil = enabled.
}

func (s *NodeSignals) tracesEnabled() bool  { return s == nil || s.Traces == nil || *s.Traces }
func (s *NodeSignals) logsEnabled() bool    { return s == nil || s.Logs == nil || *s.Logs }
func (s *NodeSignals) metricsEnabled() bool { return s == nil || s.Metrics == nil || *s.Metrics }

func (s ServiceNode) tracesEnabled() bool  { return s.Signals.tracesEnabled() }
func (s ServiceNode) logsEnabled() bool    { return s.Signals.logsEnabled() }
func (s ServiceNode) metricsEnabled() bool { return s.Signals.metricsEnabled() }

// Traffic is the shape-driven entry-invocation envelope (mirrors web_service.Traffic).
type Traffic struct {
	Shape      string  `yaml:"shape"`        // shape profile name (informational)
	OffPeakRPS float64 `yaml:"off_peak_rps"` // trough rate (default 5)
	PeakRPS    float64 `yaml:"peak_rps"`     // plateau rate (default 50)
	// RequestLatencyP95Ms is the entry request's base end-to-end latency p95 (lognormal; the per-hop
	// budget + agentflow span windows derive from it). Default 0 ⇒ 200ms (plain HTTP). LLM/agentic
	// apps should set this to seconds (e.g. 9000) so http_server_request_duration + the in-process
	// invoke_workflow/agent/chat span latencies reflect real LLM-wait time, not HTTP speed.
	RequestLatencyP95Ms float64 `yaml:"request_latency_p95_ms"`
	// CallsPerPath visits a shared service once per caller path in a causal
	// request. Back edges are skipped. Omitted keeps the first caller only.
	CallsPerPath bool `yaml:"calls_per_path"`
	// FromResource names a declared queue resource whose served (processed) rate is this app's
	// request rate, replacing off_peak_rps and peak_rps (which are then ignored); the entry is
	// typically a worker. Requires resources.
	FromResource string `yaml:"from_resource"`
	// Synchronous marks each from_resource request as a request/response invocation by the hop
	// that published it (an API calling a function and waiting for its answer), not a message
	// consumed later. The entry's root is a SERVER span; a request that takes a published
	// message continues the caller's trace under the caller's CLIENT span and is laid inside
	// that span's window. Requires from_resource; the entry may not also be a worker.
	Synchronous bool `yaml:"synchronous"`
	// SuccessStatus is the HTTP status of a successful entry request, 200 to 299. Omitted is 200.
	SuccessStatus int `yaml:"success_status"`
	// ErrorMix is the weighted set of statuses and codes a failed entry request draws from.
	// Omitted keeps 50% 500 upstream_5xx, 30% 400 bad_request and 20% 429 rate_limited.
	ErrorMix []ErrorOutcome `yaml:"error_mix"`
	// ClientRetry re-sends a failed entry request as a new request of the same logical request,
	// which repeats that logical request's per-request draws. Omitted re-sends nothing. Graph apps
	// only: rejected with an automation or agent_pipeline workload and with from_resource. Re-sends
	// add to the declared request rate, a paused workload drops its due re-sends, and scheduled
	// re-sends are in memory only (a restart forgets them). It is separate from call_policies.
	ClientRetry *ClientRetry `yaml:"client_retry"`
}

// NewConfig returns a *Config with documented defaults. An app MUST declare services (no default
// graph — unlike web_service's default endpoint).
func NewConfig() any {
	return &Config{Traffic: Traffic{OffPeakRPS: 5, PeakRPS: 50}}
}

// FailureModes are the modes app service nodes respond to, all on AxisService (per-node targeting,
// §6.5). The DSL `shape` value model reads the active mode for a node so any declared value built
// on `shape` is incident-responsive; the entry minter's per-request draws scope to the node too.
var FailureModes = []failuremode.Mode{
	{Name: "latency_storm", Axis: failuremode.AxisService, Help: "elevated request latency on the targeted service node"},
	{Name: "error_spike", Axis: failuremode.AxisService, Help: "elevated 5xx error rate on the targeted service node"},
	{Name: "throughput_drop", Axis: failuremode.AxisService, Help: "reduced throughput on the targeted service node"},
	{Name: "fallback_storm", Axis: failuremode.AxisService, Help: "elevated gateway fallback rate on the targeted service node"},
	{Name: "retry_storm", Axis: failuremode.AxisService, Help: "elevated gateway retry rate on the targeted service node"},
	// Profiling failure modes — drive incident-responsive flamegraph amplification in tickProfiles.
	// All on AxisService so each graph node can be targeted independently.
	{Name: "cpu_hotspot", Axis: failuremode.AxisService, Help: "elevated CPU concentrated in a hot frame on the targeted service node"},
	{Name: "memory_leak", Axis: failuremode.AxisService, Help: "growing heap on the targeted service node — raises memory inuse/alloc profile values"},
	{Name: "lock_contention", Axis: failuremode.AxisService, Help: "elevated mutex/block contention on the targeted service node"},
	{Name: "goroutine_leak", Axis: failuremode.AxisService, Help: "goroutine accumulation on the targeted service node"},
	{Name: "web_vitals_degraded", Axis: failuremode.AxisService, Help: "browser web-vitals degrade on the targeted frontend node — LCP/INP/TTFB/FCP and CLS spike"},
}

// Registration returns the core.WorkloadReg for the "app" kind. Call this from the composition
// root's catalog wiring file; no init() self-registration.
func Registration() core.WorkloadReg {
	return core.WorkloadReg{
		Kind:              kind,
		Doc:               "app — blueprint-declared service GRAPH; each node emits custom (DSL) metrics/logs/spans, one correlated trace across the graph",
		NewConfig:         NewConfig,
		Build:             build,
		AgentDeclarations: agentDeclarations,
		// The resource-axis vocabulary is appended so resource-axis faults validate whichever causal
		// consumers a build registers; the registry deduplicates repeats.
		FailureModes: append(append([]failuremode.Mode(nil), FailureModes...), causal.FailureModes...),
	}
}

// Workload is one app instance: a resolved service graph bound to a cluster/env.
type Workload struct {
	cfg              Config
	b                core.Binding
	pipeline         *pipelineRuntime
	chatMetadataOnly atomic.Bool

	// resolved identity, frozen at Build from the binding.
	cluster string
	env     string
	weight  float64
	nonProd bool

	graph *graph       // validated graph (nodes + edges + effective specs)
	m     *minter      // entry-node invocation minter
	st    *state.State // cumulative metric state
	// otlpStates is separate from st so the native lane cannot alter established promrw
	// state or label identity. One state per service node keeps resources independent.
	otlpStates    map[string]*state.State
	otlpColdStart time.Time
	// automationMetricThrough bounds ledger-derived observations to unobserved request windows.
	automationMetricThrough time.Time

	// load is the resolved shape_profile (nil: the blueprint Engine's own curve).
	load *loadProfile
	// lastMetricTick is the previous metric tick (zero before the first), for stock_of's dt.
	lastMetricTick time.Time
	// nowHold holds each stallable `now` gauge's last advancing reading per node and metric, the
	// value it keeps emitting while its stall_mode incident is active (see heartbeatNow).
	nowHold map[string]time.Time
	// carry holds the fractional observation remainder per scaled-rate histogram series.
	carry map[string]float64
	// stock holds each fluid stock_of gauge's current level per label combination.
	stock map[string]float64
	// exported holds, per service another node reads through count_of_service, the counter
	// increments that node recorded at its latest tick.
	exported map[string]nodeIncs
	// items holds each item stock_of population per counter, residence, stall mode and series.
	items map[string]*itemStock
	// healthySpan holds a causal workload's latest healthy real span duration (seconds) per
	// span-metric reference key, the basis a faulted row scales its legacy draws by.
	healthySpan map[string]float64
}

// build constructs a Workload: decode-time defaults, resolve + validate the graph, freeze identity.
func build(cfgAny any, b core.Binding) (core.Workload, error) {
	cfg, _ := cfgAny.(*Config)
	if cfg == nil {
		cfg = NewConfig().(*Config)
	}
	if cfg.Traffic.PeakRPS <= 0 {
		cfg.Traffic.PeakRPS = 50
	}
	if cfg.Traffic.OffPeakRPS < 0 {
		cfg.Traffic.OffPeakRPS = 0
	}
	if err := validatePipeline(cfg); err != nil {
		return nil, err
	}
	if _, err := recordedChatDeclarations(cfg); err != nil {
		return nil, err
	}
	if cfg.AgentPipeline != nil {
		// Freeze caller-owned maps/slices before retaining them or invoking adapters.
		copy := pipelineClone(*cfg)
		cfg = &copy
	}
	if err := validateAutomation(cfg); err != nil {
		return nil, err
	}
	if err := validateOutcomeMix(cfg); err != nil {
		return nil, err
	}
	if err := cfg.Traffic.ClientRetry.validate(cfg); err != nil {
		return nil, err
	}
	load, err := resolveLoadProfile(cfg.ShapeProfile)
	if err != nil {
		return nil, err
	}
	g, err := buildGraph(cfg.Services)
	if err != nil {
		return nil, err
	}
	// One request's bundle spans every node's lines (its draws are shared across nodes), so the
	// when gates are checked against the whole workload's log declarations.
	var bundle []telemetryspec.LogSpec
	for _, n := range g.nodes {
		bundle = append(bundle, n.logs...)
	}
	if err := telemetryspec.ValidateLogBundle(bundle); err != nil {
		return nil, fmt.Errorf("app: %w", err)
	}
	w := &Workload{
		cfg:        *cfg,
		b:          b,
		graph:      g,
		st:         state.NewState(),
		otlpStates: make(map[string]*state.State),
		load:       load,
	}
	w.resolveIdentity()
	if err := w.buildPipeline(); err != nil {
		return nil, err
	}
	// Wire each db/cache leaf that declared db_instance to its env's RDS/cache fixture (the resolver
	// owns the per-env identity; the workload only reads it from the binding — no minting).
	if err := g.resolveDBIdentities(w.env, b.Databases); err != nil {
		return nil, err
	}
	if err := resolveNodeLoads(g, cfg.ShapeProfile, load); err != nil {
		return nil, err
	}
	if err := validateErrorRates(cfg.Services, g); err != nil {
		return nil, err
	}
	if cfg.Automation != nil || cfg.AgentPipeline != nil {
		// These flows mint no graph calls, so a downstream rate would never fire.
		for _, s := range cfg.Services {
			if s.ErrorRate != nil && s.Name != g.entry.decl.Name {
				return nil, fmt.Errorf("app service %q: a downstream error_rate needs graph calls, which an automation or agent_pipeline workload does not mint", s.Name)
			}
		}
	}
	w.m = newMinter(w.b.Name, w.env, w.cluster, w.weight, w.nonProd, cfg.Traffic, cfg.Models, g)
	w.m.load = g.entry.load
	w.m.automation = cfg.Automation
	w.m.agentPipeline = cfg.AgentPipeline
	w.m.retry = cfg.Traffic.ClientRetry
	// Wire BrowserOrigin minting: the minter sets r.BrowserOrigin only when RUM is active
	// (entry has rum_faro + binding carries a Faro sink). Mirror webservice minter's cfg.RUM flag.
	w.m.rumEnabled = w.rumEnabled()
	plan, err := buildCausalPlan(cfg, g, w.env)
	if err != nil {
		return nil, err
	}
	if err := validateCausalValues(g, plan, w.env, cfg.resources); err != nil {
		return nil, err
	}
	w.m.causal = plan
	return w, nil
}

// AdvanceCausal implements causal.Advancer: the runner advances the workload's causal model on
// every master tick so every consumer samples live faults at the same instants. No-op when the
// workload derives no causal outcomes.
func (w *Workload) AdvanceCausal(now time.Time, c causal.Clock) {
	if w.m != nil && w.m.causal != nil {
		w.m.causal.model.Advance(now, c)
	}
}

// validateOutcomeMix checks success_status and error_mix, which only the graph request path draws.
func validateOutcomeMix(cfg *Config) error {
	t := cfg.Traffic
	if t.SuccessStatus == 0 && len(t.ErrorMix) == 0 {
		return nil
	}
	if cfg.Automation != nil || cfg.AgentPipeline != nil {
		return fmt.Errorf("app: traffic.success_status and traffic.error_mix apply to graph requests, which an automation or agent_pipeline workload does not mint")
	}
	if t.SuccessStatus != 0 && (t.SuccessStatus < 200 || t.SuccessStatus > 299) {
		return fmt.Errorf("app: traffic.success_status %d must be in [200, 299]", t.SuccessStatus)
	}
	for i, e := range t.ErrorMix {
		if e.Status < 400 || e.Status > 599 {
			return fmt.Errorf("app: traffic.error_mix[%d]: status %d must be in [400, 599]", i, e.Status)
		}
		if math.IsNaN(e.Weight) || math.IsInf(e.Weight, 0) || e.Weight <= 0 {
			return fmt.Errorf("app: traffic.error_mix[%d]: weight must be a finite number > 0", i)
		}
	}
	return nil
}

// resolveIdentity pins cluster/env/weight from the binding once. Absent dimensions are OMITTED
// downstream — never sentinelled (I13).
func (w *Workload) resolveIdentity() {
	if w.b.Env != nil {
		w.env = w.b.Env.Name
		w.weight = w.b.Env.Weight
		w.nonProd = w.b.Env.NonProd
	}
	if w.weight == 0 {
		w.weight = 1.0
	}
	if w.b.Cluster != nil {
		w.cluster = w.b.Cluster.Name
	}
}

// Kind implements core.Workload.
func (w *Workload) Kind() string { return kind }

// Name implements core.Workload.
func (w *Workload) Name() string { return w.b.Name }

// Signals declares the classes this instance can emit. PyroscopeProfiles remains independent of
// the app node's metrics, logs and traces switches; native OTLP metrics require both the workload
// option and an enabled node with inline metric declarations.
func (w *Workload) Signals() []core.SignalClass {
	hasMetrics, hasTraces, hasLogs, hasNativeMetrics := false, false, false, false
	allTraceSwitchesOn := w.allTraceSwitchesOn()
	for _, n := range w.graph.nodes {
		if n.decl.metricsEnabled() {
			hasMetrics = hasMetrics || len(n.metrics) > 0 || !n.decl.External
			hasNativeMetrics = hasNativeMetrics || n.nativeMetricStart < len(n.metrics)
		}
		if !n.decl.External && w.nodeHasTraceTargetInfo(n, allTraceSwitchesOn) {
			hasMetrics = true // traces_target_info remains a trace-derived resource row
		}
		if w.nodeCanEmitOwnSpans(n) {
			hasTraces = true
			hasMetrics = true // target_info or self-emitted span-derived rows
		}
		if n.decl.logsEnabled() && len(n.logs) > 0 {
			hasLogs = true
		}
	}

	var sigs []core.SignalClass
	if hasMetrics {
		sigs = append(sigs, core.Metrics)
	}
	if hasTraces {
		sigs = append(sigs, core.Traces)
	}
	if hasLogs {
		sigs = append(sigs, core.Logs)
	}
	if w.rumEnabled() {
		sigs = append(sigs, core.RUM)
	}
	for _, svc := range w.cfg.Services {
		if svc.Pyroscope != nil && svc.Pyroscope.Enabled && svc.Pyroscope.ModeOrDefault() != "scraped" {
			sigs = append(sigs, core.PyroscopeProfiles)
			break
		}
	}
	if w.pipeline != nil {
		sigs = append(sigs, core.Sigil)
		hasNativeMetrics = true
	}
	if w.cfg.otelMetricsEnabled() && hasNativeMetrics {
		sigs = append(sigs, core.OTLPMetrics)
	}
	return sigs
}

func (w *Workload) nodeCanEmitOwnSpans(n *node) bool {
	if n == nil || !w.graph.reachable[n] || !n.decl.tracesEnabled() {
		return false
	}
	return n == w.graph.entry && !n.kind.leaf || n.kind.serverSpan || len(n.decl.Calls) > 0
}

func (w *Workload) nodeHasTraceTargetInfo(n *node, allTraceSwitchesOn bool) bool {
	return n != nil && n.decl.tracesEnabled() && (allTraceSwitchesOn || w.nodeCanEmitOwnSpans(n))
}

// rumEnabled reports whether the Faro/RUM beacon lane is active for this workload. True when:
//   - the binding carries a Faro sink (b.RUM != nil), AND
//   - the entry node is a frontend type carrying the rum_faro catalog profile.
//
// Mirrors webservice.rumEnabled (cfg.RUM && b.RUM != nil) adapted to the app graph:
// instead of a config flag, the rum_faro profile on the entry node is the emission switch.
func (w *Workload) rumEnabled() bool {
	if w.b.RUM == nil {
		return false
	}
	return w.graph.entryHasRumFaro()
}

// Interval implements core.Workload (metric lane cadence).
func (w *Workload) Interval() time.Duration { return interval }

// Minter implements core.Workload.
func (w *Workload) Minter() ledger.Minter { return w.m }

// ScaleTargets exposes the service-graph replica defaults to the composition root. The app remains
// one workload and one correlated request minter; the runner owns the live control mapping.
func (w *Workload) ScaleTargets() map[string]int {
	targets := make(map[string]int, len(w.cfg.Services))
	for _, svc := range w.cfg.Services {
		if svc.External {
			continue
		}
		replicas := svc.Replicas
		if replicas < 1 {
			replicas = 2
		}
		targets[svc.Name] = replicas
	}
	return targets
}
