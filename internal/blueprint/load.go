// SPDX-License-Identifier: AGPL-3.0-only

package blueprint

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/rknightion/synthkit/internal/core"
)

// Load strict-parses one blueprint document, validates it (schema + references +
// registry), and resolves topology into fixtures + buildable instances. Every failure
// is loud and names the offending field plus the available alternatives.
func Load(data []byte, reg *core.Registry, runtimeLimits ...RuntimeLimits) (*Resolved, error) {
	var d Decl
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&d); err != nil {
		return nil, blueprintDecodeError(d.Name, data, err)
	}
	if err := validateGPUIntegerInput(data); err != nil {
		return nil, fmt.Errorf("blueprint %q: %w", d.Name, RedactYAMLDecodeError(err))
	}
	return loadDecl(&d, data, reg, effectiveRuntimeLimits(runtimeLimits))
}

// LoadNamespaced is Load with the blueprint's name (and label, if explicitly set)
// prefixed by nsPrefix BEFORE resolution, so the determinism seed + all fixture
// identities + the stamped selector label are consistent with the namespaced name.
// nsPrefix is already sanitized by the caller (bpsource.SanitizeNS); "" ⇒ plain Load.
func LoadNamespaced(data []byte, nsPrefix string, reg *core.Registry, runtimeLimits ...RuntimeLimits) (*Resolved, error) {
	var d Decl
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&d); err != nil {
		return nil, blueprintDecodeError(d.Name, data, err)
	}
	if nsPrefix != "" {
		d.Name = nsPrefix + "/" + d.Name
		if d.Label != "" {
			d.Label = nsPrefix + "/" + d.Label
		}
	}
	if err := validateGPUIntegerInput(data); err != nil {
		return nil, fmt.Errorf("blueprint %q: %w", d.Name, RedactYAMLDecodeError(err))
	}
	return loadDecl(&d, data, reg, effectiveRuntimeLimits(runtimeLimits))
}

// blueprintDecodeError reports a failed strict decode. The decoder rejects a fractional
// GPU count before validateGPUIntegerInput normally runs, so prefer that check's
// diagnostic, which names the declaration path.
func blueprintDecodeError(name string, data []byte, err error) error {
	if gpuErr := validateGPUIntegerInput(data); errors.Is(gpuErr, errGPUFraction) {
		return fmt.Errorf("blueprint %q: %w", name, gpuErr)
	}
	return fmt.Errorf("blueprint: %w", RedactYAMLDecodeError(err))
}

// loadDecl is the shared tail of Load and LoadNamespaced: validate, resolve, stamp Source.
func loadDecl(d *Decl, data []byte, reg *core.Registry, limits RuntimeLimits) (*Resolved, error) {
	if err := validateAgentDocument(data, d); err != nil {
		return nil, fmt.Errorf("agent_observability: %w", err)
	}
	if err := validateDecl(d); err != nil {
		return nil, err
	}
	res, err := resolve(d, reg)
	if err != nil {
		return nil, RedactYAMLDecodeError(err)
	}
	if err := ValidateRuntime(res, limits); err != nil {
		return nil, err
	}
	res.AgentObservability, err = cloneAgentObservability(d.AgentObservability)
	if err != nil {
		return nil, err
	}
	res.Source = string(data)
	return res, nil
}

// RuntimeLimits are process-level safety bounds applied while a blueprint is loaded. The zero
// value uses the production defaults so non-runtime tooling and tests remain safe by default.
type RuntimeLimits struct {
	MasterTick      time.Duration
	MaxDPMPerSeries int
}

func effectiveRuntimeLimits(in []RuntimeLimits) RuntimeLimits {
	var limits RuntimeLimits
	if len(in) > 0 {
		limits = in[0]
	}
	if limits.MasterTick <= 0 {
		limits.MasterTick = 5 * time.Second
	}
	if limits.MaxDPMPerSeries <= 0 {
		limits.MaxDPMPerSeries = 6
	}
	return limits
}

// ValidateRuntime checks a resolved blueprint against the process's scheduling and cost bounds.
// It is exported so the runner can apply the same rule to programmatically-built blueprints.
func ValidateRuntime(res *Resolved, limits RuntimeLimits) error {
	limits = effectiveRuntimeLimits([]RuntimeLimits{limits})
	if res.HighDPM == nil {
		return nil
	}
	iv := res.HighDPM.MetricInterval
	if iv < limits.MasterTick {
		return fmt.Errorf("blueprint %q: high_dpm.metric_interval %v is below TICK_DEFAULT %v and cannot be scheduled", res.Name, iv, limits.MasterTick)
	}
	ceilingInterval := time.Minute / time.Duration(limits.MaxDPMPerSeries)
	if iv < ceilingInterval {
		return fmt.Errorf("blueprint %q: high_dpm.metric_interval %v exceeds MAX_DPM_PER_SERIES=%d (minimum interval %v)", res.Name, iv, limits.MaxDPMPerSeries, ceilingInterval)
	}
	return nil
}

// validateDecl checks the declaration's internal consistency before resolution.
func validateDecl(d *Decl) error {
	if d.Name == "" {
		return fmt.Errorf("blueprint: `name` is required")
	}
	bad := func(format string, args ...any) error {
		return fmt.Errorf("blueprint %q: %s", d.Name, fmt.Sprintf(format, args...))
	}
	if d.HighDPM != nil {
		if d.HighDPM.MetricInterval == "" {
			return bad("high_dpm.metric_interval is required when high_dpm is declared")
		}
		iv, err := time.ParseDuration(d.HighDPM.MetricInterval)
		if err != nil || iv <= 0 {
			return bad("high_dpm.metric_interval %q must be a positive duration", d.HighDPM.MetricInterval)
		}
	}
	if len(d.Environments) == 0 && len(d.Hosts) == 0 && d.GPUCompute == nil {
		return bad("at least one environment or host is required")
	}
	envNames := map[string]bool{}
	clusterNames := map[string]bool{}
	dbNames := map[string]bool{}
	cacheNames := map[string]bool{}
	for i := range d.Environments {
		e := &d.Environments[i]
		if e.Name == "" {
			return bad("environments[%d]: `name` is required", i)
		}
		if envNames[e.Name] {
			return bad("duplicate environment %q", e.Name)
		}
		envNames[e.Name] = true
		needsCloud := (e.Cluster != nil && e.Cluster.Type != "baremetal") || len(e.Databases) > 0 || len(e.Caches) > 0
		if needsCloud && e.Cloud == nil {
			return bad("environment %q declares cluster/databases/caches but no `cloud` block", e.Name)
		}
		if e.Cloud != nil {
			switch e.Cloud.CloudWatchExport {
			case "":
				e.Cloud.CloudWatchExport = "remote_write"
			case "remote_write", "otlp":
			default:
				return bad("environment %q: cloud.cloudwatch_export %q must be remote_write or otlp", e.Name, e.Cloud.CloudWatchExport)
			}
			if e.Cloud.Provider != "aws" {
				return bad("environment %q: cloud.provider %q unsupported (v1 supports: aws)", e.Name, e.Cloud.Provider)
			}
			for f, v := range map[string]string{"account_id": e.Cloud.AccountID, "region": e.Cloud.Region, "vpc_id": e.Cloud.VpcID} {
				if v == "" {
					return bad("environment %q: cloud.%s is required", e.Name, f)
				}
			}
		}
		if e.Cluster != nil {
			if e.Cluster.Type != "eks" && e.Cluster.Type != "baremetal" {
				return bad("environment %q: cluster.type %q unsupported (supports: eks|baremetal)", e.Name, e.Cluster.Type)
			}
			if e.Cluster.Name == "" {
				return bad("environment %q: cluster.name is required", e.Name)
			}
			if clusterNames[e.Cluster.Name] {
				return bad("duplicate cluster %q", e.Cluster.Name)
			}
			clusterNames[e.Cluster.Name] = true
			if e.Cluster.Type == "baremetal" {
				if err := validateBareMetal(e.Cluster); err != nil {
					return bad("cluster %q: %v", e.Cluster.Name, err)
				}
			} else if len(e.Cluster.NodeGroups) == 0 {
				return bad("cluster %q: at least one node_group is required", e.Cluster.Name)
			} else if len(e.Cluster.Nodes) > 0 {
				return bad("cluster nodes requires baremetal")
			}
			if p := e.Cluster.Platform; p != nil && p.OS != "" && (p.OSImage != "" || p.OSID != "" || p.ContainerRuntime != "" || p.KubeletVersion != "") {
				return bad("exact platform fields cannot be mixed with AWS OS shorthand")
			}
			switch e.Cluster.K8sMonitoring.PodLogsCollector {
			case "", "k8s_monitoring", "otel_collector":
			default:
				return bad("cluster %q: k8s_monitoring.pod_logs_collector %q must be k8s_monitoring or otel_collector", e.Cluster.Name, e.Cluster.K8sMonitoring.PodLogsCollector)
			}
			if e.Cluster.K8sMonitoring.PodLogsCollector == "otel_collector" {
				switch resolvePodLogsMethod(e.Cluster.K8sMonitoring) {
				case "kubernetes_api", "loki":
					return bad("cluster %q: k8s_monitoring.pod_logs_collector otel_collector requires pod_logs_method opentelemetry for an emitting native-OTLP profile", e.Cluster.Name)
				}
			}
			for _, g := range e.Cluster.NodeGroups {
				if g.Name == "" || g.InstanceType == "" {
					return bad("cluster %q: node_groups entries need name + instance_type", e.Cluster.Name)
				}
			}
		}
		for _, db := range e.Databases {
			if db.Engine != "postgres" && db.Engine != "mysql" && db.Engine != "docdb" && db.Engine != "neptune" {
				return bad("database %q: engine %q unsupported (postgres|mysql|docdb|neptune)", db.Name, db.Engine)
			}
			if db.Name == "" {
				return bad("environment %q: every database needs a name", e.Name)
			}
			if dbNames[db.Name] {
				return bad("duplicate database %q", db.Name)
			}
			dbNames[db.Name] = true
			// Emission switch (observability.cloudwatch / .dbo11y) needs no extra
			// validation for postgres/mysql: both default sensibly. For docdb/neptune,
			// the dbo11y lane is not supported — reject loudly if declared (I2 guard).
			if (db.Engine == "docdb" || db.Engine == "neptune") && db.Observability.dbo11yEnabled() {
				return bad("database %q: engine %q does not support dbo11y", db.Name, db.Engine)
			}
		}
		for _, c := range e.Caches {
			if c.Engine != "redis" {
				return bad("cache %q: engine %q unsupported (redis)", c.Name, c.Engine)
			}
			if c.Name == "" {
				return bad("environment %q: every cache needs a name", e.Name)
			}
			if cacheNames[c.Name] {
				return bad("duplicate cache %q", c.Name)
			}
			cacheNames[c.Name] = true
		}
	}
	wlNames := map[string]bool{}
	for i := range d.Workloads {
		w := &d.Workloads[i]
		if w.Type == "" || w.Name == "" {
			return bad("workloads[%d]: `type` and `name` are required", i)
		}
		if wlNames[w.Name] {
			return bad("duplicate workload %q", w.Name)
		}
		wlNames[w.Name] = true
		// A fanned workload (for_each_env / envs) binds to each target env's cluster, so it sets
		// no runs_on; a non-fanned workload requires one.
		fanned := w.ForEachEnv || len(w.Envs) > 0
		if fanned && w.RunsOn != "" {
			return bad("workload %q: for_each_env workloads must not set `runs_on` (they bind to each env's cluster)", w.Name)
		}
		if !fanned && w.RunsOn == "" {
			return bad("workload %q: `runs_on` is required", w.Name)
		}
	}
	for _, inc := range d.Incidents {
		// An incident fires EITHER a single mode (kind) OR a whole named scenario (scenario) —
		// exactly one (XOR). A scenario-ref carries its own (mode,target) tuples, so kind/target
		// must be empty on it; the resolver expands those effects under the incident's at/for.
		hasKind, hasScenario := inc.Kind != "", inc.Scenario != ""
		if hasKind == hasScenario {
			return bad("incidents entries need exactly one of `kind` or `scenario`")
		}
		if hasScenario && inc.Target != "" {
			return bad("incident scenario %q must not set `target` (the scenario's effects name their own targets)", inc.Scenario)
		}
		if inc.For == "" {
			return bad("incidents entries need `for`")
		}
		// Timing is EITHER `at` (one-shot absolute / daily-recurring HH:MM) OR `every` (interval-
		// recurring) — exactly one (XOR).
		hasAt, hasEvery := inc.At != "", inc.Every != ""
		if hasAt == hasEvery {
			return bad("incidents entries need exactly one of `at` (one-shot/daily) or `every` (interval-recurring)")
		}
		forDur, err := time.ParseDuration(inc.For)
		if err != nil {
			label := inc.Kind
			if hasScenario {
				label = inc.Scenario
			}
			return bad("incident %q: bad duration %q: %v", label, inc.For, err)
		}
		// Interval-recurring: `for` must be shorter than `every` (else the window is always-active
		// and the shape engine would silently drop it). Reject loudly here at the authoring layer.
		if hasEvery {
			everyDur, err := time.ParseDuration(inc.Every)
			if err != nil {
				return bad("incident %q: bad `every` duration %q: %v", inc.Kind, inc.Every, err)
			}
			if forDur >= everyDur {
				return bad("incident %q: `for` (%s) must be shorter than `every` (%s) — otherwise it is always-active", inc.Kind, inc.For, inc.Every)
			}
		}
	}
	return nil
}

// strictDecode re-decodes a yaml.Node into out with unknown fields rejected
// (yaml.v4 only enforces KnownFields on a Decoder, so the node round-trips through
// bytes). An empty/absent node is a valid empty config.
func strictDecode(node *yaml.Node, out any, where string) error {
	if node == nil || node.Kind == 0 || (node.Kind == yaml.MappingNode && len(node.Content) == 0) {
		return nil
	}
	b, err := yaml.Marshal(node)
	if err != nil {
		return fmt.Errorf("%s: %w", where, err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("%s: %w", where, RedactYAMLDecodeError(err))
	}
	return nil
}

// RedactYAMLDecodeError strips the scalar values that go.yaml.in/yaml/v4 embeds in
// construction errors while keeping locations, field names, tags and target types intact.
func RedactYAMLDecodeError(err error) error {
	if err == nil {
		return nil
	}
	// LoadErrors also answers errors.As for a synthesized *TypeError whose text differs
	// from its own, so it must be matched first.
	if le, ok := errors.AsType[*yaml.LoadErrors](err); ok {
		redacted, changed := redactYAMLLoadErrors(le)
		if !changed {
			return err
		}
		if err.Error() == le.Error() {
			return redacted
		}
		return errors.New(strings.Replace(err.Error(), le.Error(), redacted.Error(), 1))
	}
	msg := err.Error()
	redacted := redactYAMLDecodeMessage(msg)
	if redacted == msg {
		return err
	}
	return errors.New(redacted)
}

// redactYAMLLoadErrors rebuilds the entries from their exported fields, so the
// unredacted cause is not reachable through Unwrap.
func redactYAMLLoadErrors(le *yaml.LoadErrors) (*yaml.LoadErrors, bool) {
	out := make([]*yaml.LoadError, len(le.Errors))
	changed := false
	for i, e := range le.Errors {
		r := redactYAMLDecodeMessage(e.Message)
		changed = changed || r != e.Message
		out[i] = &yaml.LoadError{Stage: e.Stage, Message: r, Mark: e.Mark, ContextMark: e.ContextMark, ContextMsg: e.ContextMsg}
	}
	return &yaml.LoadErrors{Errors: out}, changed
}

func redactYAMLDecodeMessage(msg string) string {
	// An unhashable map key is printed in full and may imitate any other message, so
	// drop everything from it first.
	if idx := strings.Index(msg, "cannot use '"); idx >= 0 {
		msg = msg[:idx] + "invalid map key"
	}
	// "cannot construct !!tag `value` into T" or "... `value` as a !!tag". A custom
	// UnmarshalYAML that wraps a decode error flattens several of these into one
	// message, and values are arbitrary text. Cut everything from the first opening
	// backtick to the last closing form, or to the end if there is none.
	idx := strings.Index(msg, "cannot construct ")
	if idx < 0 {
		return msg
	}
	open := strings.Index(msg[idx:], " `")
	if open < 0 {
		return msg
	}
	open += idx
	end := max(strings.LastIndex(msg, "` into "), strings.LastIndex(msg, "` as a "))
	if end < open+2 {
		return msg[:open]
	}
	return msg[:open] + msg[end+len("`"):]
}

// ValidateSet enforces cross-blueprint identity uniqueness for everything that
// disambiguates substrate-scoped series (ARCHITECTURE §5): blueprint names + labels,
// cluster names, database names, cache names, workload names. account_id/vpc reuse is
// deliberately allowed (labels, not series identity).
//
// Intentionally NOT checked, because their substrate identity is already blueprint-unique
// by construction: SM checks (config_version is seeded from the blueprint name, so same-named
// checks in two blueprints are still distinct series), Fleet collectors (collector_id is
// blueprint-name-seeded), and Cloudflare (ScopeBlueprint — carries the blueprint label).
// This check reads only fixtures, never construct config, so it stays decoupled from any
// specific construct kind.
//
// A database name is claimed if the DB fans into EITHER lane (RDS CloudWatch OR dbo11y) —
// the dbo11y series (database_observability_*) are substrate-scoped, so a CloudWatch-less
// dbo11y DB still needs cross-blueprint uniqueness. Claims dedup within a blueprint, so a
// DB that emits BOTH lanes (two construct instances naming the same DB) is not a self-collision.
func ValidateSet(set []*Resolved) error {
	type owner struct{ what, name, bp string }
	seen := map[string]owner{}
	claim := func(what, name, bp string) error {
		key := what + ":" + name
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("blueprint identity collision: %s %q declared by both %q and %q — substrate series would collide",
				what, name, prev.bp, bp)
		}
		seen[key] = owner{what, name, bp}
		return nil
	}
	for _, r := range set {
		// Dedup within this blueprint so the same identity claimed by two construct
		// instances (e.g. a DB fanning into both rds and dbo11y) is claimed once.
		local := map[string]bool{}
		claimOnce := func(what, name string) error {
			key := what + ":" + name
			if local[key] {
				return nil
			}
			local[key] = true
			return claim(what, name, r.Name)
		}
		if err := claimOnce("blueprint", r.Name); err != nil {
			return err
		}
		if err := claimOnce("label", r.Label); err != nil {
			return err
		}
		if err := claimGPUIdentities(r, claimOnce); err != nil {
			return err
		}
		for _, ci := range r.Constructs {
			// Generated EKS nodes have cluster-scoped identity and may reuse
			// private addresses; only fixed physical inventories claim globally.
			if ci.Fixtures.Cluster != nil && ci.Fixtures.Cluster.StaticNodes {
				for _, n := range ci.Fixtures.Cluster.Nodes {
					if err := claimOnce("hostname", n.Hostname); err != nil {
						return err
					}
					if n.PrivateIP != "" {
						if err := claimOnce("IP", n.PrivateIP); err != nil {
							return err
						}
					}
				}
			}
			// GPU-associated hosts share physical identity. Traditional hosts
			// keep their existing KindHost hostname claim below, not a global IP.
			if ci.Fixtures.Host != nil && ci.Fixtures.Host.GPU != nil {
				if err := claimOnce("hostname", ci.Fixtures.Host.Hostname); err != nil {
					return err
				}
				if ci.Fixtures.Host.PrivateIP != "" {
					if err := claimOnce("IP", ci.Fixtures.Host.PrivateIP); err != nil {
						return err
					}
				}
			}
			switch ci.Kind {
			case KindK8sCluster:
				if err := claimOnce("cluster", ci.Fixtures.Cluster.Name); err != nil {
					return err
				}
			case KindRDS, KindDbo11yPostgres, KindDbo11yMySQL:
				if err := claimOnce("database", ci.Fixtures.DB.Name); err != nil {
					return err
				}
			case KindElastiCache:
				if err := claimOnce("cache", ci.Fixtures.Cache.Name); err != nil {
					return err
				}
			case KindHost:
				if err := claimOnce("host", ci.Fixtures.Host.Hostname); err != nil {
					return err
				}
			}
			// A construct whose Config declares its own substrate identity (no blueprint label,
			// identity carried in declared config) claims it here. Duck-typed so this package
			// never imports a construct.
			if ic, ok := ci.Config.(identityClaimer); ok {
				for _, c := range ic.IdentityClaims() {
					if err := claimOnce(c[0], c[1]); err != nil {
						return err
					}
				}
			}
		}
		for _, w := range r.Workloads {
			if err := claimOnce("workload", w.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// identityClaimer is implemented by a construct Config that declares substrate identity of its
// own (the scrape job and instance of an exporter, say). ValidateSet reads it so two blueprints
// cannot emit the same unlabelled series.
type identityClaimer interface {
	IdentityClaims() [][2]string
}

// DescribeKinds renders a short human list of registered kinds (CLI help / errors).
func DescribeKinds(reg *core.Registry) string {
	return "constructs: " + strings.Join(reg.ConstructKinds(), ", ") +
		"; workloads: " + strings.Join(reg.WorkloadKinds(), ", ")
}
