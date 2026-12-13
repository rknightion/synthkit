// SPDX-License-Identifier: AGPL-3.0-only

// Package ledger is the request-correlation spine: a per-blueprint master clock mints
// correlated synthetic Requests; workloads PROJECT them into metrics/traces/logs/RUM.
// Nothing outside this package mints request-scoped IDs (ARCHITECTURE I9).
// Workloads share correlation keys across signal classes; constructs can obtain
// standalone event IDs without joining the workload ledger.
//
// request.go is part of the Phase-0 frozen seam (single owner: the wiring pass).
// The Ledger implementation (ring buffer, Mint, Active) lives in ledger.go (Phase-1).
package ledger

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/shape"
)

// Correlation bundles the request-scoped keys minted together for one logical request.
// These are span/log FIELDS — never Mimir labels or Loki stream labels (ARCHITECTURE
// I14).
type Correlation struct {
	CorrelationID string // universal UUID stamped on every signal of the request
	TraceID       string // W3C 128-bit (32 hex chars)
	SpanID        string // W3C 64-bit (16 hex) — the backend SERVER span; children parent to it
	BrowserSpanID string // W3C 64-bit (16 hex) — the browser (RUM) root fetch span; set for
	// browser-origin requests only: the RUM lane emits the browser span with this id
	// (parent="") and the backend SERVER span parents to it.
	SessionID string
	RequestID string

	// AI request-correlation join keys (Spec 2b) — span/log FIELDS, never labels (I14). Minted for
	// every request (cheap; only the AI hop/log lanes read them). PortkeyTraceID is Portkey's
	// own parallel trace id (the gateway span + Portkey export log + LangSmith run all carry
	// it — the cross-system join the W3C trace_id can't provide because Portkey doesn't
	// propagate W3C). RunID is the LangSmith run UUID (one run per request).
	PortkeyTraceID string
	RunID          string
}

// NewCorrelation mints a fresh, internally-consistent key-set for one request.
func NewCorrelation() Correlation {
	return Correlation{
		CorrelationID:  uuid(),
		TraceID:        hexN(16),
		SpanID:         hexN(8),
		BrowserSpanID:  hexN(8),
		SessionID:      uuid(),
		RequestID:      uuid(),
		PortkeyTraceID: uuid(),
		RunID:          uuid(),
	}
}

// NewCorrelationFromSeed derives an internally-consistent request key-set from one
// stable seed. Workloads use it in deterministic render paths so the request's
// correlation fields, and every downstream seed based on SessionID, agree across
// repeated fixed-tick runs. The ledger remains the only request-ID minting seam.
func NewCorrelationFromSeed(seed string) Correlation {
	return Correlation{
		CorrelationID:  uuidFromSeed(seed + "\x00correlation"),
		TraceID:        hexNFromSeed(seed+"\x00trace", 16),
		SpanID:         hexNFromSeed(seed+"\x00span", 8),
		BrowserSpanID:  hexNFromSeed(seed+"\x00browser-span", 8),
		SessionID:      SessionSeed(seed),
		RequestID:      uuidFromSeed(seed + "\x00request"),
		PortkeyTraceID: uuidFromSeed(seed + "\x00portkey-trace"),
		RunID:          uuidFromSeed(seed + "\x00run"),
	}
}

// SessionSeed preserves the historical session draw sequence independently of correlation.
func SessionSeed(seed string) string { return uuidFromSeed(seed + "\x00session") }

// CorrelationSpanIDFromSeed derives only the root SpanID of NewCorrelationFromSeed
// using its exact seed frame. It does not mint the other correlation join keys.
func CorrelationSpanIDFromSeed(seed string) string { return hexNFromSeed(seed+"\x00span", 8) }

// NewEventGUID returns a fresh lowercase UUIDv4 for a synthetic construct event.
// Call it once per new logical ID and keep the result for every projection of
// that event. It needs no workload ledger and is not for stable inventory IDs.
func NewEventGUID() string { return uuid() }

// Outcome is a request's terminal status (drives error metrics, log status codes, span
// status).
type Outcome int

const (
	OutcomeSuccess     Outcome = iota // 2xx
	OutcomeClientError                // 4xx
	OutcomeServerError                // 5xx
	OutcomeThrottled                  // 429
)

func (o Outcome) String() string {
	switch o {
	case OutcomeClientError:
		return "client_error"
	case OutcomeServerError:
		return "server_error"
	case OutcomeThrottled:
		return "throttled"
	default:
		return "success"
	}
}

// AICall carries the gen_ai identity of an AI hop (Call.AI; nil for db/cache/service hops).
// Same shape as fixture.AICall — the workload maps across (neither base package imports the
// other). The trace/log/metric lanes read it to stamp gen_ai.* span attrs, gen_ai_client_*
// series, and the correlated AI logs.
type AICall struct {
	Op       string // genai operation value (chat, invoke_agent, …)
	Provider string // gen_ai.provider.name (gateway/model hops)
	Model    string // gen_ai.request.model (gateway/model hops)
	Subject  string // SpanName subject (agent/tool/workflow/data-source name)
}

// Call is one downstream client hop the request makes (a CLIENT span + service-graph
// edge). Target identity comes from the blueprint's resolved fixtures — the workload
// never invents instance names. Span IDs are minted here (I9), one per hop, so the trace
// and log lanes reference the same id by construction.
type Call struct {
	Kind   string // "db" | "cache" | "service" | AI hop kinds (llm_gateway|llm_model|agent|tool|workflow|retrieval)
	Target string // resolved instance/service name — the cross-signal join key
	Engine string // "postgres" | "mysql" | "redis"; "" for service/AI hops

	// SpanID is this hop's CLIENT span (caller side). PeerSpanID is the callee SERVER
	// span for "service" AND "llm_gateway" hops (the callee/gateway appears as its own
	// Tempo node — the Path-B connected gateway span); "" otherwise.
	SpanID     string
	PeerSpanID string

	// AI is the gen_ai identity for AI hops (nil otherwise).
	AI *AICall
	// ParentHopIndex is the index (into Request.Calls) of the hop this one nests under;
	// -1 means it is a direct child of the backend SERVER span. A child's CLIENT span
	// parents to the parent hop's INNER span (PeerSpanID if set, else SpanID).
	ParentHopIndex int

	Duration time.Duration
	Failed   bool

	// Causal hop facts (internal/causal). All zero = legacy; set only on a causal request.
	Attempt        int           // 0 first; k >= 1 is resend k (http.request.resend_count)
	StatusCode     int           // callee status as the caller saw it; 0 = unset
	TimedOut       bool          // the caller gave up at its timeout
	Offset         time.Duration // start relative to RenderStart; 0 = legacy positioning
	ServerDuration time.Duration // callee server span duration when it differs from Duration
	Fault          *Fault        // cause of this hop's failure or slowness; nil = none
}

// Fault is the cause of a request's or hop's failure or slowness (causal requests only). Its
// strings are values (error.type, exception.type, a message), never metric/label/field names.
type Fault struct {
	Resource  string // declared causal resource name
	Kind      string // resource kind
	Mode      string // active fault mode; "" for emergent saturation
	ErrorType string // error.type value
	Exception string // exception.type value; "" = no exception event
	Message   string // human message naming the cause
}

// Request is the per-request source of truth for the whole signal fan-out. FROZEN
// seam — projection lanes read these fields; do not reshape without a wiring pass
// across every reader.
type Request struct {
	Correlation
	AgentShapeSeed string `json:"-"` // Stable workload draws only. Never an emitted join key.

	// Identity dimensions — fixed at mint so every signal slices identically.
	Workload string // workload instance name (e.g. "acme-api")
	Env      string // environment name (e.g. "prod")
	Cluster  string // cluster the workload runs on (e.g. "acme-prod-use1")
	Route    string // endpoint route (e.g. "GET /v1/items")

	// Model/Provider are the request-level gen_ai choice (one model+provider per request, flowing
	// through every gen_ai hop). Set by minters that drive an LLM flow (the app workload picks them
	// from its declared model/provider sets); "" for non-AI requests. These are span/log FIELDS —
	// never labels (the gen_ai model/provider METRIC labels use a fixed enum domain, I32). A per-hop
	// Call.AI value (web_service's AI hops) overrides these at that hop.
	Model    string // gen_ai.request.model (request-level)
	Provider string // gen_ai.provider.name (request-level)

	// Timing. Start is the mint instant and stays the ledger windowing key.
	Start    time.Time
	Duration time.Duration

	// RenderOffset jitters each trace's COMPLETION time back from the mint instant so a
	// Mint batch's ends spread across [Start−RenderJitterWindow, Start] instead of stacking.
	// It is DETERMINISTIC per request (derived from TraceID at mint) so every projection lane
	// renders the same waterfall. Span lanes time their tree from RenderStart() (BACKDATED to
	// completion — see RenderStart); Active() windowing keys on Start (do NOT use RenderStart
	// for windowing).
	RenderOffset time.Duration

	// Facts — the consistent story every projection lane must agree on.
	Outcome       Outcome
	StatusCode    int    // concrete HTTP status (200, 400, 429, 500, …)
	ErrorKind     string // "" on success; e.g. "timeout" | "upstream_5xx" (log detail)
	BrowserOrigin bool   // wrapped in a RUM session/user action (Faro lane + browser span)
	Calls         []Call // downstream db/cache hops, in order

	// Causal facts (internal/causal), zero = legacy. Causal reports that the facts follow the
	// causal model and projection reads the causal Call fields; Fault is the origin cause of a
	// non-success outcome or a slowed request.
	Causal bool
	Fault  *Fault

	// Logical identity: a request a client re-sends after a failure is a NEW request (fresh
	// trace, span and request IDs) of the same logical request. Logical is the logical request's
	// seed unit, set on every re-send to the first attempt's unit so the logical request's
	// per-request draws (a source ID, its drawn path) repeat on every attempt while distinct
	// logical requests stay fresh; "" means the request is its own logical request (every
	// request that is not a re-send). LogicalAttempt is 0 on the first attempt and k on re-send
	// k. Neither is ever a label.
	Logical        string
	LogicalAttempt int
}

// RenderStart is the base timestamp span/log lanes use to time a request's tree. Traces are
// BACKDATED to completion: synthkit fabricates each whole trace at render time, but times it so the
// trace ENDS at ~Start (≈ now) — matching real spans, which export on completion and so end in the
// PAST. The tree therefore starts a full Duration before that, jittered back by RenderOffset:
//
//	RenderStart = Start − Duration − RenderOffset   (trace end = RenderStart+Duration = Start − RenderOffset ≤ Start)
//
// Duration is read at CALL time, so RenderStart reflects the minter's FINAL duration (incl. any
// hop-cover growth). Backdating keeps long agentic spans' start times genuinely old (exercising the
// metrics-generator ingestion slack) without a deferred-emission queue. Active()/retention key on
// Start, never RenderStart (windowing must not move with the backdate).
func (r *Request) RenderStart() time.Time { return r.Start.Add(-r.Duration).Add(-r.RenderOffset) }

// Minter is a workload instance's contribution to the blueprint's master clock. The
// Ledger calls every registered Minter once per master tick; volume MUST be
// cadence-invariant (scale by tickSec/ReferenceTickSeconds — minting twice as often
// mints half as much each time).
type Minter interface {
	// Workload returns the instance name stamped onto minted requests (the dispatch
	// key for ProjectBatch).
	Workload() string
	// Mint fabricates this tick's correlated requests with Start=now. Implementations
	// use eng for shape/noise/incident draws and NewCorrelation for IDs.
	Mint(now time.Time, tickSec float64, eng *shape.Engine) []*Request
}

// ReferenceTickSeconds is the window Minter volume parameters are expressed against.
// A Minter producing "n requests per reference window" mints n × tickSec/30 per call.
const ReferenceTickSeconds = 30.0

// uuid returns a random RFC-4122-ish v4 string (cosmetic only — synthetic data).
func uuid() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// hexN returns 2*n hex chars from n random bytes (W3C trace/span ids).
func hexN(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x", b)
}

func seedBytes(seed string) [sha256.Size]byte { return sha256.Sum256([]byte(seed)) }

func uuidFromSeed(seed string) string {
	b := seedBytes(seed)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func hexNFromSeed(seed string, n int) string {
	b := seedBytes(seed)
	if n > len(b) {
		n = len(b)
	}
	return fmt.Sprintf("%x", b[:n])
}

// SpanIDFromSeed derives a W3C 64-bit span id from a stable seed unit. It keeps
// deterministic workload IDs inside the ledger's request-ID ownership boundary.
func SpanIDFromSeed(seed, unit string) string { return hexNFromSeed(seed+"\x00span\x00"+unit, 8) }

// TraceIDFromSeed derives a W3C 128-bit trace id from a stable seed unit.
func TraceIDFromSeed(seed, unit string) string { return hexNFromSeed(seed+"\x00trace\x00"+unit, 16) }

// NewSpanID mints a fresh W3C 64-bit span id (16 hex chars). Per-hop span ids are minted
// here so nothing outside the ledger package mints request-scoped ids (I9).
func NewSpanID() string { return hexN(8) }

// NewTraceID mints a fresh W3C 128-bit trace id (32 hex chars). Used by multi-turn workloads
// (e.g. the aiagent sigil workload) that own one trace per conversation-turn — minted here so
// nothing outside the ledger package mints request-scoped ids (I9).
func NewTraceID() string { return hexN(16) }
