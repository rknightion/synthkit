// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"

	"github.com/rknightion/synthkit/internal/construct/dcgm"
	"github.com/rknightion/synthkit/internal/construct/host"
	"github.com/rknightion/synthkit/internal/construct/k8scluster"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/sink/loki"
)

func registerAIFDcgm(reg *core.Registry) {
	reg.RegisterConstruct(withMetricProducer(core.ConstructReg{
		Kind: "dcgm", Doc: "Pinned H100 SXM HGX DCGM exporter telemetry",
		Scope: core.ScopeSubstrate, Group: core.GroupIntegration,
		NewConfig: func() any { return &dcgm.Config{} }, Build: dcgm.New,
		FailureModes: dcgm.FailureModes(),
	}, producerPromRW))
}

// The continuous scheduler staggers instances by name. Project the event
// during DCGM's tick through the owning journal's scoped writer, never by
// polling for a retained Xid on a later host or cluster tick.
func (r *Runner) bindDriverJournals(bp *bpRuntime) {
	if bp.res.GPU == nil {
		return
	}
	hosts, clusters := map[string]*boundConstruct{}, map[string]*boundConstruct{}
	for _, bc := range bp.constructs {
		if bc.world.Logs == nil {
			continue
		}
		switch bc.construct.(type) {
		case *host.Construct:
			hosts[bc.name] = bc
		case *k8scluster.Construct:
			clusters[bc.name] = bc
		}
	}
	for _, bc := range bp.constructs {
		exporter, ok := bc.construct.(*dcgm.Construct)
		if !ok {
			continue
		}
		exporter.BindDriverJournal(func(ctx context.Context, e fixture.GPUDriverEvent) error {
			name := e.Node.Node.Hostname
			owner := hosts[name]
			if e.Node.KubernetesCluster != "" {
				owner = clusters[e.Node.KubernetesCluster]
			}
			if owner == nil || !r.constructEnabled(bp.name, owner.kind, owner.name) {
				return nil
			}
			var stream loki.Stream
			switch journal := owner.construct.(type) {
			case *host.Construct:
				stream = journal.DriverJournal(e)
			case *k8scluster.Construct:
				stream = journal.DriverJournal(name, host.DriverLines(e))
			}
			if len(stream.Lines) == 0 {
				return nil
			}
			return owner.world.Logs.Write(ctx, []loki.Stream{stream})
		})
	}
}
