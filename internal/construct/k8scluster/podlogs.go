// SPDX-License-Identifier: AGPL-3.0-only

// podlogs.go — pod-log emission for k8scluster, over EITHER of the two real transports.
// Gated on Features["pod_logs"] and PodLogsMethod. PodLogsCollector selects the native-OTLP
// resource-attribute profile without changing the transport.
//
// The chart splits pod logs into podLogsViaLoki and podLogsViaOpenTelemetry (k8s-monitoring 4.x),
// and PodLogsMethod is the blueprint-declared, cluster-level selector between them — cluster-level
// because the real chart flag is collector-level and flips every pod log on the cluster:
//
//   - "opentelemetry" (or ""): NATIVE OTLP transport (podLogsViaOpenTelemetry). The collector ships
//     ResourceLogs to /v1/logs with RESOURCE attributes (dotted OTel k8s/service names, plus the flat
//     `cluster` and `app_kubernetes_io_name` the chart emits) and RECORD attributes (log.iostream,
//     logtag). The DESTINATION owns the shape: Loki promotes an allowlisted subset of the resource
//     attributes to stream labels — sanitising dots to underscores, which is why a Loki query shows
//     `k8s_pod_name` for the `k8s.pod.name` sent here — and everything else, record attributes
//     included, lands as structured metadata.
//   - "kubernetes_api" / "loki": LOKI-NATIVE push (podLogsViaLoki), classic Alloy shape with stream
//     labels + structured metadata ON THE WIRE and job=<ns>/<container>.
//   - "none" / "objects": emit nothing ("objects" deferred).
//
// Both transports project the SAME []podLogEntry, so switching transport changes the observable
// shape and never adds or drops a log line (SKT-0006.05 AC #6).
//
// Contract: signals/k8s.md [slug: k8s-pod-logs], signals/logs.md.
package k8scluster

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/k8saddon"
	"github.com/rknightion/synthkit/internal/semconv"
	"github.com/rknightion/synthkit/internal/sink/loki"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Pod-log transport selectors (fixture.K8sMonitoring.PodLogsMethod values).
const (
	podLogsOTel    = "opentelemetry"  // native OTLP (podLogsViaOpenTelemetry)
	podLogsK8sAPI  = "kubernetes_api" // Loki-native, classic Alloy shape
	podLogsLoki    = "loki"           // Loki-native, classic Alloy shape
	podLogsNone    = "none"
	podLogsObjects = "objects" // deferred

	podLogsCollectorK8sMonitoring = "k8s_monitoring"
	podLogsCollectorOTel          = "otel_collector"
)

// podLogsMethod normalises the declared selector. "" with the feature on means the chart default,
// which since k8s-monitoring 4.x is the OpenTelemetry path; the feature being off means "none".
func podLogsMethod(cl *fixture.Cluster) string {
	km := cl.K8sMonitoring
	if !km.Features["pod_logs"] {
		return podLogsNone
	}
	if km.PodLogsMethod == "" {
		return podLogsOTel
	}
	return km.PodLogsMethod
}

// podLogsOTLPNative reports whether this cluster's declared pod-log transport is native OTLP.
// Read by Signals() so the runner only wires the OTLPLogs lane for a cluster that declared it.
func podLogsOTLPNative(cl *fixture.Cluster) bool { return podLogsMethod(cl) == podLogsOTel }

// podLogsCollectorProfile resolves the resource-attribute profile. The empty selector is the
// established k8s-monitoring shape, preserving every existing blueprint byte-for-byte.
func podLogsCollectorProfile(cl *fixture.Cluster) string {
	if cl.K8sMonitoring.PodLogsCollector == podLogsCollectorOTel {
		return podLogsCollectorOTel
	}
	return podLogsCollectorK8sMonitoring
}

// emitPodLogs writes pod logs over the declared transport; writes nothing when gated off.
func emitPodLogs(
	ctx context.Context,
	now time.Time,
	cluster string,
	cl *fixture.Cluster,
	w *core.World,
) error {
	if podLogsOTLPNative(cl) {
		resources := buildPodLogResources(now, cluster, cl)
		if len(resources) == 0 || w.OTLPLogs == nil {
			return nil
		}
		return w.OTLPLogs.Write(ctx, resources)
	}
	streams := buildPodLogStreams(now, cluster, cl)
	if len(streams) == 0 {
		return nil
	}
	return w.Logs.Write(ctx, streams)
}

// ── Transport-independent content ────────────────────────────────────────────────────

// podLogEntry is ONE pod-log line before any transport shaping. Empty fields are ABSENT
// dimensions and are omitted by both projections, never emitted as "" (I17).
//
// Deployment is the owning Deployment, empty when the pod has no Deployment owner. Node is the
// scheduling node, empty when the cluster declares no nodes. IOStream is stdout or stderr;
// LogTag is F for a full line, P for a partial one (the CRI log-format fields the filelog
// container parser lifts onto the record).
//
// Field comments are deliberately kept out of this struct: the blueprint-schema generator
// harvests per-field comments from every construct package, and this is a private render type,
// not a declarable blueprint surface.
type podLogEntry struct {
	Namespace         string
	Pod               string
	Container         string
	Deployment        string
	Node              string
	ServiceInstanceID string
	IOStream          string
	LogTag            string
	Body              string
	Time              time.Time
	Workload          *fixture.Workload
	Ordinal           int
}

// buildPodLogEntries enumerates one line per pod×container for the whole cluster. Pure; the
// single content source both transports project from.
func buildPodLogEntries(now time.Time, cl *fixture.Cluster) []podLogEntry {
	wlByName := podWorkloadByName(cl)
	nodes := cl.Nodes
	body := podLogBody(now)

	deploymentsByNamespace := workloadDeployments(cl)
	namespaces := make([]string, 0, len(deploymentsByNamespace))
	for ns := range deploymentsByNamespace {
		namespaces = append(namespaces, ns)
	}
	sort.Strings(namespaces)

	var out []podLogEntry
	for _, ns := range namespaces {
		deploys := deploymentsByNamespace[ns]
		for _, deploy := range deploys {
			fwl := wlByName[deploy]
			reps := 1
			if fwl != nil {
				reps = fwl.Replicas
				if reps < 1 {
					reps = 1
				}
			}
			container := deploy
			if fwl != nil && fwl.Container != "" {
				container = fwl.Container
			}

			for ri := 0; ri < reps; ri++ {
				var podName string
				if fwl != nil && ri < len(fwl.PodNames) {
					podName = fwl.PodNames[ri]
				} else {
					podName = synthPodName(deploy, ri)
				}
				var nodeName string
				if len(nodes) > 0 {
					var nodeIdx int
					if fwl != nil && ri < len(fwl.NodeIdx) {
						nodeIdx = fwl.NodeIdx[ri]
					} else {
						nodeIdx = ri % len(nodes)
					}
					nodeName = nodes[nodeIdx].Hostname
				}

				out = append(out, podLogEntry{
					Namespace:         ns,
					Pod:               podName,
					Container:         container,
					Deployment:        deploy,
					Node:              nodeName,
					ServiceInstanceID: fmt.Sprintf("%s.%s.%s", ns, podName, container),
					IOStream:          "stdout",
					LogTag:            "F",
					Body:              body,
					Time:              now,
					Workload:          fwl,
					Ordinal:           ri,
				})
			}
		}
	}
	if len(out) > 0 {
		// The capture records a normal pod-log member with neither a Deployment owner nor
		// a scheduling node. Model that genuine lifecycle state once per cluster, deriving
		// its stable identity from an already declared workload so this adds no blueprint
		// surface or synthetic label vocabulary. Both transports project this same entry.
		base := out[0]
		base.Pod = synthPodName(base.Container+"-unowned", 0)
		base.Deployment = ""
		base.Node = ""
		base.ServiceInstanceID = fmt.Sprintf("%s.%s.%s", base.Namespace, base.Pod, base.Container)
		base.Workload = nil
		out = append(out, base)
	}
	return out
}

// podLogBody returns a realistic log line body.
func podLogBody(now time.Time) string {
	return fmt.Sprintf("%s level=info msg=\"request handled\" path=/healthz status=200",
		now.UTC().Format(time.RFC3339))
}

// ── native OTLP transport (podLogsViaOpenTelemetry) ──────────────────────────────────

// buildPodLogResources projects the entries as OTLP ResourceLogs — one resource per pod×container,
// carrying one record. Attribute names are EXACTLY as captured at collector egress in
// reality-corpus/k8s/k3d-lab.json (k8s-monitoring 4.4.0, podLogsViaOpenTelemetry.enabled: true,
// 2026-08-25): dotted OTel names alongside the chart's flat `cluster` and `app_kubernetes_io_name`.
// The resource/record split follows the filelog `container` parser, which puts the k8s identity on
// the RESOURCE and log.iostream/logtag on the RECORD.
//
// SeverityNumber is deliberately left unspecified: the captured pipeline has no severity parser
// (the container parser sets none), and Loki derives detected_level from the body.
func buildPodLogResources(now time.Time, cluster string, cl *fixture.Cluster) []otlp.LogResource {
	entries := buildPodLogEntries(now, cl)
	if len(entries) == 0 {
		return nil
	}
	if podLogsCollectorProfile(cl) == podLogsCollectorOTel {
		return buildOTelCollectorPodLogResources(entries, cluster)
	}
	out := make([]otlp.LogResource, 0, len(entries))
	for _, e := range entries {
		attrs := map[string]any{
			"cluster":                    cluster,
			"k8s.cluster.name":           cluster,
			"k8s.namespace.name":         e.Namespace,
			"k8s.pod.name":               e.Pod,
			"k8s.container.name":         e.Container,
			"service.instance.id":        e.ServiceInstanceID,
			semconv.AttrServiceNamespace: e.Namespace,
		}
		// Absent dimensions are omitted, never "" (I17). The corpus carries a pod with no
		// Deployment owner and no node attribute, so this asymmetry is real.
		if e.Deployment != "" {
			attrs["k8s.deployment.name"] = e.Deployment
			attrs["app_kubernetes_io_name"] = e.Deployment
			attrs[semconv.AttrServiceName] = e.Deployment
		} else if e.Container != "" {
			// OTel k8s service-name resolution falls back to the container name.
			attrs[semconv.AttrServiceName] = e.Container
		}
		if e.Node != "" {
			attrs["k8s.node.name"] = e.Node
		}

		out = append(out, otlp.LogResource{
			CollectorProfile: podLogsCollectorK8sMonitoring,
			Attrs:            attrs,
			Records: []otlp.LogRecord{{
				Time:         e.Time,
				ObservedTime: e.Time,
				Body:         e.Body,
				Attrs: map[string]any{
					"log.iostream": e.IOStream,
					"logtag":       e.LogTag,
				},
			}},
		})
	}
	return out
}

// buildOTelCollectorPodLogResources projects the separately captured OTel-receiver profile.
// The corpus's 18 keys are the union and the full Deployment-owned entry set. Entries retain the
// existing transport-independent content; ownerless and non-Deployment entries omit ownership
// dimensions they do not have, rather than receiving invented identities.
func buildOTelCollectorPodLogResources(entries []podLogEntry, cluster string) []otlp.LogResource {
	out := make([]otlp.LogResource, 0, len(entries))
	for _, e := range entries {
		service := e.Deployment
		if service == "" {
			service = e.Container
		}
		// Reuse nativePodAttrs' image/tag/version/cluster-epoch semantics and the
		// clusterPodResource steady-state zero restart baseline. Zero models no accumulated
		// incident restarts. These high-cardinality fields remain OTLP resource attributes,
		// never Mimir or Loki stream labels.
		attrs := map[string]any{
			"container.image.name":        imageRepo(service),
			"container.image.tag":         "latest",
			"k8s.cluster.name":            cluster,
			"k8s.cluster.uid":             podUID(cluster, "", cluster),
			"k8s.container.name":          e.Container,
			"k8s.container.restart_count": int64(0),
			"k8s.namespace.name":          e.Namespace,
			"k8s.pod.name":                e.Pod,
			"k8s.pod.start_time":          time.Unix(clusterCreatedUnix, 0).UTC().Format(time.RFC3339),
			"k8s.pod.uid":                 resolvedPodUID(cluster, e.Namespace, e.Pod, e.Workload, e.Ordinal),
			"service.instance.id":         e.ServiceInstanceID,
			semconv.AttrServiceName:       service,
			semconv.AttrServiceNamespace:  e.Namespace,
			semconv.AttrServiceVersion:    "1.0.0",
		}
		if e.Node != "" {
			attrs["k8s.node.name"] = e.Node
		}
		if e.Deployment != "" && (e.Workload == nil || wlController(*e.Workload) == "deployment") {
			replicaSet := replicaSetName(e.Deployment)
			attrs["k8s.deployment.name"] = e.Deployment
			attrs["k8s.replicaset.name"] = replicaSet
			attrs["k8s.replicaset.uid"] = podUID(cluster, e.Namespace, replicaSet)
		}
		out = append(out, otlp.LogResource{
			CollectorProfile: podLogsCollectorOTel,
			Attrs:            attrs,
			Records: []otlp.LogRecord{{
				Time:         e.Time,
				ObservedTime: e.Time,
				Body:         e.Body,
				Attrs: map[string]any{
					"log.iostream": e.IOStream,
					"logtag":       e.LogTag,
				},
			}},
		})
	}
	return out
}

// ── Loki-native transport (podLogsViaLoki) ───────────────────────────────────────────

// buildPodLogStreams constructs Loki-native pod-log streams (pure, no I/O). Returns nil for the
// native OTLP transport and for "none"/"objects".
func buildPodLogStreams(now time.Time, cluster string, cl *fixture.Cluster) []loki.Stream {
	switch podLogsMethod(cl) {
	case podLogsK8sAPI, podLogsLoki:
		return buildPodLogStreamsClassic(now, cluster, cl)
	default:
		// native OTLP, "none", "objects", or an unknown method — nothing on the Loki lane.
		return nil
	}
}

// buildPodLogStreamsClassic emits the Alloy kubernetes_api (or "loki") pod-log shape:
// classic stream labels with job=<ns>/<container>.
func buildPodLogStreamsClassic(now time.Time, cluster string, cl *fixture.Cluster) []loki.Stream {
	entries := buildPodLogEntries(now, cl)
	out := make([]loki.Stream, 0, len(entries))
	for _, e := range entries {
		out = append(out, k8saddon.NewLokiPodLogStream(k8saddon.LokiPodLogConfig{
			Cluster:          cluster,
			Namespace:        e.Namespace,
			Container:        e.Container,
			AppName:          e.Deployment,
			ServiceName:      e.Deployment,
			ServiceNamespace: e.Namespace,
			Stream:           e.IOStream,
			Flags:            e.LogTag,
			Pod:              e.Pod,
		}, []loki.Line{{T: e.Time, Body: e.Body}}))
	}
	return out
}
