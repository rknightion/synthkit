// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"math"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/semconv"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"github.com/rknightion/synthkit/internal/state"
)

// apmLatencyBuckets are the classic histogram bounds for the synthesized spanmetric/service-graph
// latency families — identical to web_service so a dashboard built against either ports (the
// metrics-generator-equivalent schema).
//
// PRODUCER NOTE (SKT-0008): these are NOT the Tempo metrics-generator OSS defaults
// (span-metrics `ExponentialBuckets(0.002, 2, 14)`; service-graphs `ExponentialBuckets(0.1, 2, 8)`
// — grafana/tempo `modules/generator/processor/{spanmetrics,servicegraphs}/config.go`). This bound
// set is the empirically captured Grafana Cloud shape carried over from the predecessor
// (`canon.APMLatencySecondsBuckets`), and a real deployment overrides `histogram_buckets` per
// tenant, so the capture — not the OSS default — is the reality synthkit is corrected to. The
// leading 0.0 boundary is real. See signals/apm.md [slug: apm-latency].
var apmLatencyBuckets = []float64{
	0.0, 0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1.0, 2.5, 5.0, 7.5, 10.0,
}

const (
	statusCodeOK    = "STATUS_CODE_OK"
	statusCodeError = "STATUS_CODE_ERROR"
	statusCodeUnset = "STATUS_CODE_UNSET"

	// The proto span-kind enum strings. Both real producers stamp this exact form: the Tempo
	// metrics-generator (live-verified, SK-28) and the collector-side spanmetrics connector
	// (`traceutil.SpanKindStr`, opentelemetry-collector-contrib). Never abbreviate to "SERVER".
	spanKindServer   = "SPAN_KIND_SERVER"
	spanKindClient   = "SPAN_KIND_CLIENT"
	spanKindInternal = "SPAN_KIND_INTERNAL"
	spanKindProducer = "SPAN_KIND_PRODUCER"
	spanKindConsumer = "SPAN_KIND_CONSUMER"

	tempoSource = "tempo"

	// spanMetricObsCap bounds the per-row latency observation budget for one tick, mirroring the
	// identical per-call budget in the web_service lane. A real producer observes the duration of
	// EVERY span it counts, so `latency_count` equals `calls_total` exactly; synthkit observes
	// min(row calls, cap). Quantiles are unaffected — `histogram_count(rate(...))` under-reads
	// `rate(calls_total)` only above the cap. Recorded in signals/apm.md.
	spanMetricObsCap = 200

	// defaultEntryRoute mirrors minter.drawRoute's I13-safe default for an entry node that
	// declares no routes. TestSpanMetricSpanNamesTrackEmittedSpans pins the two together.
	defaultEntryRoute = "GET /"
)

// tickSpanMetrics synthesizes the metrics-generator-DERIVED RED + service-graph families
// (traces_spanmetrics_* / traces_service_graph_*) from the app's OWN graph topology — ONLY when the
// per-blueprint EmitSpanMetrics opt-in is set (default off → Tempo's metrics-generator derives them
// from the emitted traces). This is the REQUIRED parity with web_service (Spec 4's dashgen.Derive
// runs with EmitSpanMetrics:true to pull these families into the dashboard manifest). Names, label
// schema, buckets, le-style and the native+classic dual emission match web_service so dashboards
// port unchanged. Volume is derived from the entry traffic envelope × the diurnal shape; exemplars
// are off by default (sourced from real ledger samples only — opt-in, like web_service).
//
// The synthesized rows must describe the spans this workload ACTUALLY projects, because a real
// producer derives them from exactly that stream (SKT-0008):
//   - span_name comes from the node's declared routes (the trace lane's serverSpanName /
//     minter.drawRoute), not the node name;
//   - the entry row carries the entry's real ROOT span kind (a browser entry roots a CLIENT span,
//     a worker/stream entry a CONSUMER span, a job an INTERNAL span), not an assumed SERVER;
//   - latency is observed once per counted call (bounded by spanMetricObsCap) for every
//     status_code that calls_total carries, so the two families share one label set.
func (w *Workload) tickSpanMetrics(now time.Time, world *core.World) {
	if w.cfg.Automation != nil {
		w.tickAutomationSpanMetrics(now, world)
		return
	}
	calls := w.spanMetricVolume(now, world)
	if calls <= 0 {
		return
	}
	allTraceSwitchesOn := w.allTraceSwitchesOn()
	// cw is non-nil only for a causal workload whose window holds a request with a Fault or a
	// failure (M6): every row group then takes exactly the legacy path's latency draws (so later
	// engine draws do not shift), a row whose own hops carry the fault scales those draws by its
	// real slowdown over its healthy reference (rows the fault never touches keep the plain draws),
	// and edge volume follows the sampled calls per request.
	cw := w.causalSpanWindow(now, world)
	latVal := func(service string) func() float64 {
		// The APM metric families are derived from this workload's spans, so retain the
		// per-service latency incident that the trace lane already models. A targeted
		// service remains isolated: the factor is evaluated against that service name.
		factor := world.Shape.FailFactor(now, "latency_storm", service, 4.0)
		return func() float64 { return (0.02 + world.Shape.Float64()*0.18) * factor } // 20–200ms typical APM latency
	}
	// SERVER/root rows: one per instrumented node (the entry + every serverSpan node) × the span
	// names that node really emits. Their status split comes from the same ledger requests and
	// trace-lane status helper that ProjectBatch uses.
	for _, n := range w.graph.nodes {
		if !n.decl.tracesEnabled() || (!allTraceSwitchesOn && !w.graph.reachable[n]) || (!allTraceSwitchesOn && n == w.graph.entry && n.kind.leaf) {
			continue
		}
		if !n.kind.serverSpan && n != w.graph.entry {
			continue // db/cache leaves have no SERVER span
		}
		id := w.identity(n)
		base := id.spanMetricBase()
		kind := spanKindServer
		if n == w.graph.entry {
			kind = protoSpanKind(w.entryRootKind())
		}
		names := w.spanNamesFor(n)
		for i, name := range names {
			share := float64(shareOf(calls, len(names), i))
			if share <= 0 {
				continue
			}
			okStatus, errStatus, okCalls, errCalls := w.serverSpanSplit(now, world, n, share)
			w.observeSpanCallsRow(base, kind, name, okStatus, okCalls, id.sdkLang())
			w.observeSpanCallsRow(base, kind, name, errStatus, errCalls, id.sdkLang())
			g := cw.latGroup(latVal(id.service), func() int {
				_, _, okL, errL := splitSpanMetricVolume(share, w.legacyNodeStatuses(now, world, n))
				return obsCount(okL) + obsCount(errL)
			})
			w.observeSpanLatency(base, kind, name, okStatus, okCalls, g.source(cw.serverFactors(n, okStatus)))
			w.observeSpanLatency(base, kind, name, errStatus, errCalls, g.source(cw.serverFactors(n, errStatus)))
			g.drain()
		}
	}

	if allTraceSwitchesOn {
		// Preserve the established all-default self-emission path byte for byte.
		for _, caller := range w.graph.nodes {
			callerID := w.identity(caller)
			for _, calleeName := range caller.decl.Calls {
				callee := w.graph.byName[calleeName]
				if callee == nil {
					continue
				}
				calleeID := w.identity(callee)
				cbase := callerID.spanMetricBase()
				clientName := "call " + calleeName
				volume := cw.edgeVolume(calleeName, float64(calls))
				okStatus, errStatus, okCalls, errCalls := w.callSpanSplit(now, world, calleeName, volume)
				w.observeSpanCallsRow(cbase, spanKindClient, clientName, okStatus, okCalls, callerID.sdkLang())
				w.observeSpanCallsRow(cbase, spanKindClient, clientName, errStatus, errCalls, callerID.sdkLang())
				g := cw.latGroup(latVal(calleeID.service), w.legacyClientDraws(now, world, calleeName, float64(calls)))
				w.observeSpanLatency(cbase, spanKindClient, clientName, okStatus, okCalls, g.source(cw.clientFactors(caller, calleeName, okStatus)))
				w.observeSpanLatency(cbase, spanKindClient, clientName, errStatus, errCalls, g.source(cw.clientFactors(caller, calleeName, errStatus)))
				g.drain()
				connType := ""
				if callee.kind.leaf {
					connType = "database"
				}
				sg := sgLabels(callerID, calleeID, connType)
				w.st.Add("traces_service_graph_request_total", sg, volume)
				w.st.Add("traces_service_graph_request_failed_total", sg, errCalls)
				edgeDraws := func() int { return obsCount(float64(calls)) }
				gs := cw.latGroup(latVal(calleeID.service), edgeDraws)
				w.observeEdgeLatency("traces_service_graph_request_server_seconds", sg, volume, gs.source(cw.serverEdgeFactors(caller, calleeName)))
				gs.drain()
				gc := cw.latGroup(latVal(calleeID.service), edgeDraws)
				w.observeEdgeLatency("traces_service_graph_request_client_seconds", sg, volume, gc.source(cw.edgeClientFactors(caller, calleeName)))
				gc.drain()
			}
		}
		return
	}

	// CLIENT span rows belong to the caller and remain when the callee opts out.
	for _, caller := range w.graph.nodes {
		if !caller.decl.tracesEnabled() || !w.graph.reachable[caller] {
			continue
		}
		callerID := w.identity(caller)
		for _, calleeName := range caller.decl.Calls {
			callee := w.graph.byName[calleeName]
			if callee == nil || !w.graph.reachable[callee] {
				continue
			}
			calleeID := w.identity(callee)
			cbase := callerID.spanMetricBase()
			clientName := "call " + calleeName
			okStatus, errStatus, okCalls, errCalls := w.callSpanSplit(now, world, calleeName, cw.edgeVolume(calleeName, float64(calls)))
			w.observeSpanCallsRow(cbase, spanKindClient, clientName, okStatus, okCalls, callerID.sdkLang())
			w.observeSpanCallsRow(cbase, spanKindClient, clientName, errStatus, errCalls, callerID.sdkLang())
			g := cw.latGroup(latVal(calleeID.service), w.legacyClientDraws(now, world, calleeName, float64(calls)))
			w.observeSpanLatency(cbase, spanKindClient, clientName, okStatus, okCalls, g.source(cw.clientFactors(caller, calleeName, okStatus)))
			w.observeSpanLatency(cbase, spanKindClient, clientName, errStatus, errCalls, g.source(cw.clientFactors(caller, calleeName, errStatus)))
			g.drain()
		}
	}

	for _, edge := range w.serviceGraphMetricEdges() {
		serverID := w.identity(edge.server)
		clientID := nodeIdentity{service: "user"}
		if edge.client != nil {
			clientID = w.identity(edge.client)
		}
		labels := sgLabels(clientID, serverID, edge.connectionType)
		if edge.virtual {
			labels["connection_type"] = "virtual_node"
		}
		volume := cw.edgeVolume(edge.server.decl.Name, float64(calls))
		_, _, _, failed := w.callSpanSplit(now, world, edge.server.decl.Name, volume)
		w.st.Add("traces_service_graph_request_total", labels, volume)
		if failed > 0 {
			w.st.Add("traces_service_graph_request_failed_total", labels, failed)
		}
		// An absent span side observes zeros and draws nothing, on either path.
		edgeDraws := func(present bool) func() int {
			return func() int {
				if !present {
					return 0
				}
				return obsCount(float64(calls))
			}
		}
		gs := cw.latGroup(latVal(serverID.service), edgeDraws(edge.serverSpan))
		w.observeEdgeLatencyPresence("traces_service_graph_request_server_seconds", labels, volume, gs.source(cw.serverEdgeFactors(edge.client, edge.server.decl.Name)), edge.serverSpan)
		gs.drain()
		gc := cw.latGroup(latVal(serverID.service), edgeDraws(edge.clientSpan))
		w.observeEdgeLatencyPresence("traces_service_graph_request_client_seconds", labels, volume, gc.source(cw.edgeClientFactors(edge.client, edge.server.decl.Name)), edge.clientSpan)
		gc.drain()
	}
}

type serviceGraphTraceContext struct {
	hasSpan bool
	client  *node
}

type serviceGraphMetricEdge struct {
	client         *node
	server         *node
	connectionType string
	clientSpan     bool
	serverSpan     bool
	virtual        bool
}

func (w *Workload) allTraceSwitchesOn() bool {
	for _, n := range w.graph.nodes {
		if !n.decl.tracesEnabled() {
			return false
		}
	}
	return true
}

func (w *Workload) serviceGraphMetricEdges() []serviceGraphMetricEdge {
	type edgeKey struct {
		client, server string
		connectionType string
		clientSpan     bool
		serverSpan     bool
		virtual        bool
	}
	seen := make(map[edgeKey]bool)
	var edges []serviceGraphMetricEdge
	add := func(edge serviceGraphMetricEdge) {
		clientName := ""
		if edge.client != nil {
			clientName = edge.client.decl.Name
		}
		key := edgeKey{clientName, edge.server.decl.Name, edge.connectionType, edge.clientSpan, edge.serverSpan, edge.virtual}
		if seen[key] {
			return
		}
		seen[key] = true
		edges = append(edges, edge)
	}
	var walk func(*node, serviceGraphTraceContext, map[*node]bool)
	walk = func(caller *node, context serviceGraphTraceContext, path map[*node]bool) {
		for _, calleeName := range caller.decl.Calls {
			callee := w.graph.byName[calleeName]
			if callee == nil || !w.graph.reachable[callee] {
				continue
			}
			next := context
			if caller.decl.tracesEnabled() {
				next = serviceGraphTraceContext{hasSpan: true, client: caller}
			}
			if callee.kind.leaf {
				if caller.decl.tracesEnabled() && callee.dbIdentity != nil {
					add(serviceGraphMetricEdge{client: caller, server: callee, connectionType: "database", clientSpan: true})
				}
			} else if callee.decl.tracesEnabled() && callee.kind.serverSpan {
				switch {
				case next.client != nil:
					add(serviceGraphMetricEdge{client: next.client, server: callee, clientSpan: true, serverSpan: true})
				case !next.hasSpan:
					add(serviceGraphMetricEdge{server: callee, connectionType: "virtual_node", serverSpan: true, virtual: true})
				}
			}
			if callee.decl.tracesEnabled() && callee.kind.serverSpan {
				next = serviceGraphTraceContext{hasSpan: true}
			}
			if !callee.kind.leaf && !path[callee] {
				nextPath := make(map[*node]bool, len(path)+1)
				for prior := range path {
					nextPath[prior] = true
				}
				nextPath[callee] = true
				walk(callee, next, nextPath)
			}
		}
	}
	entryContext := serviceGraphTraceContext{}
	if w.graph.entry.decl.tracesEnabled() && !w.graph.entry.kind.leaf {
		entryContext.hasSpan = true
	}
	walk(w.graph.entry, entryContext, map[*node]bool{w.graph.entry: true})
	return edges
}

func (w *Workload) observeEdgeLatencyPresence(name string, labels map[string]string, n float64, latVal func() float64, present bool) {
	if !present {
		latVal = func() float64 { return 0 }
	}
	w.observeEdgeLatency(name, labels, n, latVal)
}

func (w *Workload) serverSpanSplit(now time.Time, world *core.World, n *node, volume float64) (okStatus, errStatus string, okCalls, errCalls float64) {
	return splitSpanMetricVolume(volume, w.nodeTraceStatuses(now, world, n))
}

func (w *Workload) callSpanSplit(now time.Time, world *core.World, target string, volume float64) (okStatus, errStatus string, okCalls, errCalls float64) {
	if world.Ledger == nil {
		return splitSpanMetricVolume(volume, nil)
	}
	var statuses []otlp.StatusCode
	for _, r := range world.Ledger.ActiveFor(w.Name(), now, interval) {
		for _, call := range r.Calls {
			if call.Target == target {
				statuses = append(statuses, callStatus(call))
			}
		}
	}
	return splitSpanMetricVolume(volume, statuses)
}

func (w *Workload) nodeTraceStatuses(now time.Time, world *core.World, n *node) []otlp.StatusCode {
	if world.Ledger == nil {
		return nil
	}
	var statuses []otlp.StatusCode
	for _, r := range world.Ledger.ActiveFor(w.Name(), now, interval) {
		if n == w.graph.entry {
			statuses = append(statuses, rootStatus(w.entryRootKind(), protoOf(n), r))
			continue
		}
		for i, call := range r.Calls {
			if call.Target == n.decl.Name && call.PeerSpanID != "" {
				statuses = append(statuses, serverStatus(r, i, protoOf(n)))
			}
		}
	}
	return statuses
}

func splitSpanMetricVolume(volume float64, statuses []otlp.StatusCode) (okStatus, errStatus string, okCalls, errCalls float64) {
	okStatus = spanMetricStatus(spanStatus(ledger.OutcomeSuccess))
	errStatus = spanMetricStatus(spanStatus(ledger.OutcomeServerError))
	if len(statuses) == 0 {
		return okStatus, errStatus, volume, 0
	}
	for _, status := range statuses {
		if status == otlp.StatusError {
			errCalls++
		}
	}
	errCalls = volume * errCalls / float64(len(statuses))
	return okStatus, errStatus, volume - errCalls, errCalls
}

// spanMetricStatus converts the exact OTLP status selected by the trace lane into the proto enum
// string the Tempo metrics-generator exposes as its status_code label.
func spanMetricStatus(status otlp.StatusCode) string {
	switch status {
	case otlp.StatusError:
		return statusCodeError
	case otlp.StatusOK:
		return statusCodeOK
	default:
		return statusCodeUnset
	}
}

// spanMetricVolume is the per-tick call count derived from the entry traffic envelope × the diurnal
// shape (the aggregate metric VOLUME, separate from the correlated narrative sample).
func (w *Workload) spanMetricVolume(now time.Time, world *core.World) int {
	if world.Shape.Paused() { // explicit volume 0: no calls, not the off_peak_rps floor
		return 0
	}
	rps := w.cfg.Traffic.OffPeakRPS + (w.cfg.Traffic.PeakRPS-w.cfg.Traffic.OffPeakRPS)*clampF(w.graph.entry.load.business(now, world.Shape), 0, 1)
	if w.m != nil && w.m.causal != nil && w.m.causal.fromQueue != "" {
		rps = w.m.causal.servedRPS(now) // a queue consumer serves the queue's processed rate
	}
	calls := int(rps * interval.Seconds())
	if calls > 5000 {
		calls = 5000 // bounded per-tick budget (cumulative state carries the rest)
	}
	return calls
}

// spanNamesFor returns the span names a node's own spans actually carry, so the derived
// span_name dimension matches the projected trace stream (project.go serverSpanName /
// minter.drawRoute). A bound worker entry names its CONSUMER root for the queue operation
// (entryRootName); a routed node names its span per route; an unrouted callee falls back to its
// node name; an unrouted entry falls back to the minter's default route.
func (w *Workload) spanNamesFor(n *node) []string {
	if n == w.graph.entry && w.workerQueue() != "" {
		return []string{w.entryRootName("")} // a worker entry's CONSUMER root: "process <queue>"
	}
	if len(n.decl.Routes) > 0 {
		return n.decl.Routes
	}
	if n == w.graph.entry {
		return []string{defaultEntryRoute}
	}
	return []string{n.decl.Name}
}

// protoSpanKind maps a projected span kind to the proto enum string both real producers stamp.
func protoSpanKind(k otlp.SpanKind) string {
	switch k {
	case otlp.KindServer:
		return spanKindServer
	case otlp.KindClient:
		return spanKindClient
	case otlp.KindProducer:
		return spanKindProducer
	case otlp.KindConsumer:
		return spanKindConsumer
	default: // otlp.KindInternal
		return spanKindInternal
	}
}

// shareOf splits total across n slots deterministically, giving the remainder to the leading
// slots, so the per-name rows of one node still sum to the node's tick volume.
func shareOf(total, n, i int) int {
	if n <= 1 {
		return total
	}
	share := total / n
	if i < total%n {
		share++
	}
	return share
}

// observeSpanCallsRow adds a traces_spanmetrics_calls_total row (with telemetry_sdk_language) and a
// traces_spanmetrics_size_total row (without it) — matching the web_service trap that the language
// label is on calls_total/size... (size omits it; calls includes it).
func (w *Workload) observeSpanCallsRow(base map[string]string, kind, name, status string, n float64, lang string) {
	if n <= 0 {
		return
	}
	calls := spanLabels(base, kind, name, status)
	calls["telemetry_sdk_language"] = lang
	w.st.Add("traces_spanmetrics_calls_total", calls, n)
	w.st.Add("traces_spanmetrics_size_total", spanLabels(base, kind, name, status), n*256)
}

// observeSpanLatency observes traces_spanmetrics_latency once per counted call (bounded by
// spanMetricObsCap), classic + native, so the histogram carries the same label set as calls_total
// and its distribution is a real sample rather than one point per tick.
func (w *Workload) observeSpanLatency(base map[string]string, kind, name, status string, n float64, latVal func() float64) {
	labels := spanLabels(base, kind, name, status)
	for i := 0; i < obsCount(n); i++ {
		w.st.ObserveDual("traces_spanmetrics_latency", labels, apmLatencyBuckets, state.LEDotZero, state.NativeSchemaSpanMetrics, latVal())
	}
}

// observeEdgeLatency is observeSpanLatency for a service-graph edge histogram (labels are already
// the edge label set).
func (w *Workload) observeEdgeLatency(name string, labels map[string]string, n float64, latVal func() float64) {
	for i := 0; i < obsCount(n); i++ {
		w.st.ObserveDual(name, labels, apmLatencyBuckets, state.LEDotZero, state.NativeSchemaSpanMetrics, latVal())
	}
}

// obsCount is the bounded observation count for a row that counted n calls this tick. A row with a
// fractional sub-1 count (the error split at low volume) still observes once, so calls_total and
// the latency histogram never disagree on which series exist.
func obsCount(n float64) int {
	if n <= 0 {
		return 0
	}
	k := int(math.Round(n))
	if k < 1 {
		k = 1
	}
	if k > spanMetricObsCap {
		k = spanMetricObsCap
	}
	return k
}

// spanLabels stamps span_kind/span_name/status_code onto a copy of the node's span-metric base.
func spanLabels(base map[string]string, kind, name, status string) map[string]string {
	b := make(map[string]string, len(base)+3)
	for k, v := range base {
		b[k] = v
	}
	b["span_kind"] = kind
	b["span_name"] = name
	b["status_code"] = status
	return b
}

// spanMetricBase is the node-identity label set for the spanmetric/service-graph families (the
// source="tempo" APM view — mirrors web_service spanMetricBase). deployment_environment_name
// is the standard form per the OTEL semconv (clean cutover, legacy dropped).
func (id nodeIdentity) spanMetricBase() map[string]string {
	return pruneEmpty(map[string]string{
		"service":                              id.service,
		"service_name":                         id.service,
		semconv.LabelDeploymentEnvironmentName: id.env,
		"service_namespace":                    id.namespace,
		"namespace":                            id.namespace,
		"k8s_namespace_name":                   id.namespace,
		"service_version":                      id.version,
		"cluster":                              id.cluster,
		"k8s_cluster_name":                     id.cluster,
		"job":                                  id.job(),
		"source":                               tempoSource,
		semconv.LabelContext:                   id.context,
		semconv.LabelUseCase:                   id.useCase,
	})
}

func (id nodeIdentity) sdkLang() string {
	if l := sdkLanguage(id.runtime); l != "" {
		return l
	}
	return "go"
}

// tickTargetInfo emits the resource identity rows Tempo and the entity graph use to join every
// app service to its placed pod. The labels deliberately mirror web_service's target-info contract.
func (w *Workload) tickTargetInfo() {
	allTraceSwitchesOn := w.allTraceSwitchesOn()
	for _, n := range w.graph.nodes {
		if n.decl.External {
			continue
		}
		id := w.identity(n)
		if n.decl.metricsEnabled() {
			w.st.Set("target_info", id.targetInfoLabels(), 1)
		}
		// Preserve the established all-default inventory. With per-node trace switches in use,
		// only reachable nodes that project a span resource can produce traces_target_info.
		if w.nodeHasTraceTargetInfo(n, allTraceSwitchesOn) {
			labels := id.targetInfoLabels()
			labels["telemetry_sdk_name"] = "opentelemetry"
			w.st.Set("traces_target_info", labels, 1)
		}
	}
}

func (id nodeIdentity) targetInfoLabels() map[string]string {
	return pruneEmpty(map[string]string{
		semconv.LabelServiceName:               id.service,
		semconv.LabelServiceNamespace:          id.namespace,
		semconv.LabelServiceVersion:            id.version,
		semconv.LabelDeploymentEnvironmentName: id.env,
		semconv.LabelContext:                   id.context,
		semconv.LabelUseCase:                   id.useCase,
		semconv.LabelTeam:                      id.team,
		"k8s_cluster_name":                     id.cluster,
		"k8s_namespace_name":                   id.namespace,
		"k8s_pod_name":                         id.podName,
		"k8s_deployment_name":                  id.service,
		"k8s_node_name":                        id.nodeName,
		"service_instance_id":                  id.podName,
		"cluster":                              id.cluster,
		"job":                                  id.job(),
		"telemetry_sdk_language":               id.sdkLang(),
	})
}

// sgLabels builds the service-graph edge labels (client/server identity prefixes + the shared
// namespace/cluster/job/source), mirroring web_service sgLabels. connType is the edge's
// connection_type (a real metrics-generator dimension): "" for instrumented-service/AI edges,
// "database" for a db/cache leaf edge, "virtual_node" for a root SERVER without an emitted CLIENT
// parent. An empty connection_type is a REAL dimension (not pruned).
func sgLabels(client, server nodeIdentity, connType string) map[string]string {
	l := map[string]string{
		"client":          client.service,
		"server":          server.service,
		"connection_type": connType,
		"source":          tempoSource,
	}
	addPrefixed(l, "client_", client)
	addPrefixed(l, "server_", server)
	// Instrumented calls carry the caller's unprefixed identity. Database
	// and virtual edges retain their existing server-side identity.
	identity := server
	if connType == "" {
		identity = client
	}
	l["service"] = identity.service
	l["namespace"] = identity.namespace
	l["cluster"] = identity.cluster
	l["k8s_cluster_name"] = identity.cluster
	l["job"] = identity.job()
	conn := l["connection_type"]
	pruneEmpty(l)
	l["connection_type"] = conn // re-set after prune (an empty connection_type is a real dimension)
	return l
}

func addPrefixed(l map[string]string, prefix string, id nodeIdentity) {
	for k, v := range map[string]string{
		"cluster":                              id.cluster,
		semconv.LabelDeploymentEnvironmentName: id.env,
		"k8s_cluster_name":                     id.cluster,
		"k8s_namespace_name":                   id.namespace,
		"service_namespace":                    id.namespace,
		"service_version":                      id.version,
	} {
		if v != "" {
			l[prefix+k] = v
		}
	}
}

// legacyNodeStatuses are node n's span statuses as the legacy helpers read them (spanStatus and
// callStatus), for the legacy latency draw count of a gated window.
func (w *Workload) legacyNodeStatuses(now time.Time, world *core.World, n *node) []otlp.StatusCode {
	var statuses []otlp.StatusCode
	for _, r := range world.Ledger.ActiveFor(w.Name(), now, interval) {
		if n == w.graph.entry {
			statuses = append(statuses, spanStatus(r.Outcome))
			continue
		}
		for _, call := range r.Calls {
			if call.Target == n.decl.Name && call.PeerSpanID != "" {
				statuses = append(statuses, callStatus(call))
			}
		}
	}
	return statuses
}

// legacyClientDraws is the legacy latency draw count of a client row group: the unscaled volume
// split by the same CLIENT statuses.
func (w *Workload) legacyClientDraws(now time.Time, world *core.World, target string, volume float64) func() int {
	return func() int {
		_, _, okL, errL := w.callSpanSplit(now, world, target, volume)
		return obsCount(okL) + obsCount(errL)
	}
}
