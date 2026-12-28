// SPDX-License-Identifier: AGPL-3.0-only

// Package control is synthkit's schema-driven runtime control plane: live knobs
// (volume multiplier, failure injection, per-blueprint enable) persisted to a JSON
// snapshot. Invariants: knob structs carry NO omitempty (zero/false must round-trip —
// I24); the snapshot is saved atomically into a DIRECTORY (I25); GETs are strictly
// side-effect-free and CORS echoes the request's headers for trusted origins (I26).
package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/rknightion/synthkit/internal/ha"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"
)

// FailureSetting is one live failure mode's knob set. NO omitempty — ever (I24).
type FailureSetting struct {
	Enabled   bool    `json:"enabled"`
	Intensity float64 `json:"intensity"`
	Scope     string  `json:"scope"`
}

// RuntimeIncident is an operator-created scheduled incident (control-plane analogue of a
// blueprint `incidents:` entry). It is evaluated live by the runner's per-blueprint runtime
// engine. NO omitempty — ever (I24). At uses shape's schedule grammar (RFC3339 | local
// "2006-01-02T15:04[:05]" | daily "HH:MM[:SS]" | interval "everyNm"); For is a Go duration.
type RuntimeIncident struct {
	ID        string  `json:"id"`        // server-minted; stable key for DELETE
	Blueprint string  `json:"blueprint"` // owning blueprint (incidents are blueprint-scoped)
	Mode      string  `json:"mode"`      // failure mode
	Target    string  `json:"target"`    // "" = blueprint-wide | target name | "<axis>:*"
	At        string  `json:"at"`
	For       string  `json:"for"`
	Intensity float64 `json:"intensity"`
}

// State is the complete persisted knob state. NO omitempty — ever (I24).
type State struct {
	VolumeMultiplier         float64                   `json:"volume_multiplier"`
	ChatMetadataOnly         bool                      `json:"chat_metadata_only"` // suppress new recorded app chat messages
	DisabledBlueprints       []string                  `json:"disabled_blueprints"`
	Failures                 map[string]FailureSetting `json:"failures"`
	ActiveScenarios          []string                  `json:"active_scenarios"`        // "blueprint/name" ids
	Scaling                  map[string]int            `json:"scaling"`                 // target → live count
	DisabledConstructs       []string                  `json:"disabled_constructs"`     // "blueprint/kind:name" keys
	DisabledKinds            []string                  `json:"disabled_kinds"`          // bare construct kinds
	SpanMetricsBlueprints    []string                  `json:"span_metrics_blueprints"` // opt-IN: blueprints that emit synthkit's own spanmetrics/service-graph
	RuntimeIncidents         []RuntimeIncident         `json:"runtime_incidents"`
	BlueprintSources         []SourceView              `json:"blueprint_sources"`          // instance-owned configuration and lifecycle records
	DeclaredBlueprintSources []DeclaredSource          `json:"declared_blueprint_sources"` // last accepted desired definitions, independent of lifecycle records
	LiveBlueprints           []LiveBlueprint           `json:"live_blueprints"`            // blueprints applied live (POST /control/blueprints/live), restored after the boot set
}

// LiveBlueprint is one blueprint applied to a running process through
// POST /control/blueprints/live. Name is the sanitized namespaced runtime identity
// ("<namespace>/<name>"); Namespace is that sanitized prefix; YAML is the submitted document
// (its bare top-level name); Owner is the caller's optional opaque label. NO omitempty (I24).
type LiveBlueprint struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	YAML      string `json:"yaml"`
	Owner     string `json:"owner"`
}

// SpanMetricsEnabled reports whether synthkit should emit its OWN backend spanmetrics +
// service-graph for the named blueprint. Opt-IN (default OFF): emit only when listed, so the
// default defers to Grafana Cloud metrics-generator / beyla.
func (s State) SpanMetricsEnabled(blueprint string) bool {
	return slices.Contains(s.SpanMetricsBlueprints, blueprint)
}

// SetFailure sets/merges one failure mode.
func (s *State) SetFailure(mode string, f FailureSetting) {
	if s.Failures == nil {
		s.Failures = map[string]FailureSetting{}
	}
	s.Failures[mode] = f
}

// DefaultState returns a fully-defaulted control State (VolumeMultiplier 1.0, all slices/maps
// non-nil). Exported so callers outside the package (e.g. dashgen) can build a properly-defaulted
// state — a bare State{} would zero VolumeMultiplier and emit nothing.
func DefaultState() State {
	return State{
		VolumeMultiplier:         1.0,
		DisabledBlueprints:       []string{},
		Failures:                 map[string]FailureSetting{},
		ActiveScenarios:          []string{},
		Scaling:                  map[string]int{},
		DisabledConstructs:       []string{},
		DisabledKinds:            []string{},
		SpanMetricsBlueprints:    []string{},
		RuntimeIncidents:         []RuntimeIncident{},
		BlueprintSources:         []SourceView{},
		DeclaredBlueprintSources: []DeclaredSource{},
		LiveBlueprints:           []LiveBlueprint{},
	}
}

// Store holds the live state and persists every change atomically. The persist-health
// fields (persistErr/persistErrMs/persistOKMs) are RUNTIME status surfaced via
// PersistHealth() for /control/status — they are deliberately NOT part of the persisted
// State snapshot (a persist failure shouldn't itself be persisted).
type Store struct {
	writeMu        sync.Mutex   // serialises mutations through persistence and publication, including outcomeUnknown
	mu             sync.RWMutex // published state, health and startup kinds. Never held across persistence.
	path           string
	state          State
	now            func() time.Time
	persistErr     string
	persistErrMs   int64
	persistOKMs    int64
	gate           ha.LeaderGate
	strict         bool
	backend        StateBackend
	casAttempts    int
	outcomeUnknown bool
	startupKinds   []string // kinds named by STARTUP_DISABLED_KINDS: always valid in POST /control/kinds
}

// NewStore loads the snapshot at path (defaults apply when absent/corrupt — loud log,
// never a crash).
func NewStore(path string) *Store { st, _ := newStore(path, ha.AlwaysLeader{}, false); return st }

// NewHAStore loads without writing and fails closed on unreadable/corrupt files.
// The same gate is retained for preparation and every later file mutation.
func NewHAStore(path string, gate ha.LeaderGate) (*Store, error) {
	if gate == nil {
		return nil, fmt.Errorf("control: nil HA gate")
	}
	return newStore(path, gate, true)
}
func newStore(path string, gate ha.LeaderGate, strict bool) (*Store, error) {
	st := &Store{path: path, state: DefaultState(), now: time.Now, gate: gate, strict: strict}
	data, err := os.ReadFile(path)
	if strict && err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if err == nil {
		// Decode over the defaults so a snapshot that omits volume_multiplier means 1.0
		// while an explicit persisted 0 stays 0 (pause). Slices and maps are replaced by
		// the document; the nil fix-ups below still apply.
		s := DefaultState()
		if jerr := json.Unmarshal(data, &s); jerr != nil {
			if strict {
				return nil, fmt.Errorf("control: corrupt snapshot: %w", jerr)
			}
			log.Printf("control: snapshot %s unreadable (%v) — starting from defaults", path, jerr)
		} else {
			if s.Failures == nil {
				s.Failures = map[string]FailureSetting{}
			}
			if s.DisabledBlueprints == nil {
				s.DisabledBlueprints = []string{}
			}
			if s.ActiveScenarios == nil {
				s.ActiveScenarios = []string{}
			}
			if s.Scaling == nil {
				s.Scaling = map[string]int{}
			}
			if s.DisabledConstructs == nil {
				s.DisabledConstructs = []string{}
			}
			if s.DisabledKinds == nil {
				s.DisabledKinds = []string{}
			}
			if s.SpanMetricsBlueprints == nil {
				s.SpanMetricsBlueprints = []string{}
			}
			if s.RuntimeIncidents == nil {
				s.RuntimeIncidents = []RuntimeIncident{}
			}
			if s.BlueprintSources == nil {
				s.BlueprintSources = []SourceView{}
			}
			if s.LiveBlueprints == nil {
				s.LiveBlueprints = []LiveBlueprint{}
			}
			if s.VolumeMultiplier < 0 {
				// Below the validated range: corrupt, not an operator choice. An explicit 0 is
				// a valid pause and is kept.
				s.VolumeMultiplier = 1.0
			}
			st.state = s
		}
	}
	return st, nil
}

// HAEnabled reports the immutable file-persistence mode, not current leadership.
func (s *Store) HAEnabled() bool { return s.strict }

// Snapshot returns a deep copy of the current state.
func (s *Store) Snapshot() State {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneState(s.state)
}

// Update serialises mutations through persistence and returns the resulting snapshot.
// Readers continue to see the previous snapshot until persistence finishes.
func (s *Store) Update(fn func(*State)) State {
	out, _ := s.UpdateContext(context.Background(), fn)
	return out
}

// UpdateContext rejects before file I/O, and HA never publishes failed persistence.
func (s *Store) UpdateContext(ctx context.Context, fn func(*State)) (State, error) {
	if s.backend != nil {
		return s.updateBackend(ctx, fn)
	}
	if s.strict {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
	}
	var out State
	err := s.gate.Do(ctx, ha.Mutation, func(c context.Context) error {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		next := s.Snapshot()
		fn(&next)
		err := s.persistContext(c, next)
		s.finishWrite(next, err)
		out = s.Snapshot()
		return err
	})
	return out, err
}

// SetBlueprintDisabled atomically adds or removes one blueprint from the disabled set.
// Repeating the same request leaves the state unchanged.
func (s *Store) SetBlueprintDisabled(blueprint string, disabled bool) State {
	return s.Update(func(st *State) {
		st.DisabledBlueprints = setMember(st.DisabledBlueprints, blueprint, disabled)
	})
}

// SetScenarioActive atomically adds or removes one scenario from the active set.
// Repeating the same request leaves the state unchanged.
func (s *Store) SetScenarioActive(scenario string, active bool) State {
	return s.Update(func(st *State) {
		st.ActiveScenarios = setMember(st.ActiveScenarios, scenario, active)
	})
}

func setMember(values []string, value string, present bool) []string {
	if present {
		if slices.Contains(values, value) {
			return values
		}
		return append(values, value)
	}
	kept := values[:0]
	for _, v := range values {
		if v != value {
			kept = append(kept, v)
		}
	}
	return append([]string{}, kept...)
}

// Reset returns the state to defaults (persisted atomically under the lock).
func (s *Store) Reset() State { return s.Update(resetOwnedState) }
func (s *Store) ResetContext(ctx context.Context) (State, error) {
	return s.UpdateContext(ctx, resetOwnedState)
}

// finishWrite publishes state and health together. The caller holds writeMu.
func (s *Store) finishWrite(next State, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil || !s.strict {
		s.state = next
	}
	s.recordPersist(err)
}

// The caller holds writeMu and mu.
func (s *Store) recordPersist(err error) {
	if errors.Is(err, ErrOutcomeUnknown) {
		s.outcomeUnknown = true
	}
	if s.outcomeUnknown {
		err = ErrOutcomeUnknown
	}
	ms := s.now().UnixMilli()
	if err != nil {
		s.persistErr, s.persistErrMs = err.Error(), ms
		return
	}
	s.persistErr, s.persistOKMs = "", ms
}

// PersistHealth reports the last persist outcome (runtime status, not persisted state).
func (s *Store) PersistHealth() PersistHealth {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return PersistHealth{LastOKMs: s.persistOKMs, LastErrorMs: s.persistErrMs, LastError: s.persistErr}
}

// ProbeWrite atomically persists the current snapshot without changing its logical contents.
// Startup calls this before serving control mutations so readiness proves that the mounted state
// directory supports the same temp-file-plus-rename operation every later mutation depends on.
func (s *Store) ProbeWrite() error { return s.ProbeWriteContext(context.Background()) }
func (s *Store) ProbeWriteContext(ctx context.Context) error {
	_, err := s.UpdateContext(ctx, func(*State) {})
	return err
}
func (s *Store) persistContext(ctx context.Context, st State) error {
	return s.gate.Do(ctx, ha.Mutation, func(c context.Context) error { return s.persistWithContext(c, st) })
}

// PersistHealth is the last snapshot-persist outcome, surfaced via /control/status.
// It is NOT part of the persisted State (see Store).
type PersistHealth struct {
	LastOKMs    int64  `json:"last_ok_ms"`
	LastErrorMs int64  `json:"last_error_ms"`
	LastError   string `json:"last_error"`
}

// persistWithContext writes the snapshot atomically: temp file in the SAME directory + rename
// (I25 — this is why the state mount must be a directory, never a single file).
func (s *Store) persistWithContext(ctx context.Context, st State) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		log.Printf("control: marshal snapshot: %v", err)
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, ".control-state-*.tmp")
	if err != nil {
		log.Printf("control: persist: %v", err)
		return err
	}
	name := tmp.Name()
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(name)
		log.Printf("control: persist write: %v/%v", werr, cerr)
		if werr != nil {
			return werr
		}
		return cerr
	}
	if err := ctx.Err(); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, s.path); err != nil {
		os.Remove(name)
		log.Printf("control: persist rename: %v", err)
		return err
	}
	return nil
}

func cloneState(s State) State {
	out := State{
		VolumeMultiplier:   s.VolumeMultiplier,
		ChatMetadataOnly:   s.ChatMetadataOnly,
		DisabledBlueprints: append([]string{}, s.DisabledBlueprints...),
		Failures:           make(map[string]FailureSetting, len(s.Failures)),
	}
	for k, v := range s.Failures {
		out.Failures[k] = v
	}
	out.ActiveScenarios = append([]string{}, s.ActiveScenarios...)
	out.Scaling = make(map[string]int, len(s.Scaling))
	for k, v := range s.Scaling {
		out.Scaling[k] = v
	}
	out.DisabledConstructs = append([]string{}, s.DisabledConstructs...)
	out.DisabledKinds = append([]string{}, s.DisabledKinds...)
	out.SpanMetricsBlueprints = append([]string{}, s.SpanMetricsBlueprints...)
	out.RuntimeIncidents = append([]RuntimeIncident{}, s.RuntimeIncidents...)
	out.DeclaredBlueprintSources = append([]DeclaredSource{}, s.DeclaredBlueprintSources...)
	out.LiveBlueprints = append([]LiveBlueprint{}, s.LiveBlueprints...)
	out.BlueprintSources = make([]SourceView, len(s.BlueprintSources))
	for i, source := range s.BlueprintSources {
		if source.EffectiveNames != nil {
			source.EffectiveNames = append([]string{}, source.EffectiveNames...)
		}
		if source.LoadedNames != nil {
			source.LoadedNames = append([]string{}, source.LoadedNames...)
		}
		if source.Skipped != nil {
			source.Skipped = append([]string{}, source.Skipped...)
		}
		out.BlueprintSources[i] = source
	}
	return out
}

// Descriptor describes one knob for /control/schema (the operator UI renders this).
type Descriptor struct {
	Key     string  `json:"key"`
	Type    string  `json:"type"`
	Help    string  `json:"help"`
	Default any     `json:"default"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
}

// Descriptors is the knob catalog.
func Descriptors() []Descriptor {
	return []Descriptor{
		{Key: "volume_multiplier", Type: "float", Help: "master load knob — scales ALL synthetic volume (metrics + correlated traces/logs) coherently", Default: 1.0, Min: 0, Max: 100},
		{Key: "disabled_blueprints", Type: "[]string", Help: "blueprint names whose instances stop ticking (re-enable resumes; counters continue from state)", Default: []string{}},
		{Key: "failures", Type: "map[mode]{enabled,intensity,scope}", Help: "live failure injection, unioned with the scheduled incident windows; scope targets a workload/instance name", Default: map[string]FailureSetting{}},
	}
}

const maxFailureModes = 256

// validateState bounds-checks a candidate state.
func validateState(s State) error {
	if s.VolumeMultiplier < 0 || s.VolumeMultiplier > 100 {
		return fmt.Errorf("volume_multiplier %v out of [0,100]", s.VolumeMultiplier)
	}
	if len(s.Failures) > maxFailureModes {
		return fmt.Errorf("failures map exceeds cap of %d modes (got %d)", maxFailureModes, len(s.Failures))
	}
	for mode, f := range s.Failures {
		if f.Intensity < 0 || f.Intensity > 1 {
			return fmt.Errorf("failure %q intensity %v out of [0,1]", mode, f.Intensity)
		}
	}
	return nil
}

// SchemaSource supplies the blueprint-derived control schema. Implemented by the runner; the
// control package stays isolated from runner/blueprint by depending only on this interface.
type SchemaSource interface {
	ControlSchema() Schema
}

// BlueprintSourcer optionally supplies a blueprint's raw YAML source for the operator UI.
type BlueprintSourcer interface {
	BlueprintSource(name string) (string, bool)
}

// Schema is the rich, blueprint-derived knob catalogue served at GET /control/schema.
type Schema struct {
	VolumeMultiplier Descriptor          `json:"volume_multiplier"`
	RecordedChats    []RecordedChatInfo  `json:"recorded_chats,omitempty"`
	Blueprints       []string            `json:"blueprints"`
	BlueprintMeta    []BlueprintMetaInfo `json:"blueprint_meta,omitempty"` // optional human-facing annotation, parallel to Blueprints
	Modes            []ModeInfo          `json:"modes"`
	Targets          []TargetInfo        `json:"targets"`
	Scenarios        []ScenarioInfo      `json:"scenarios"`
	Constructs       []ConstructInfo     `json:"constructs"`
	Kinds            []string            `json:"kinds"`
	// Resources lists every declared causal resource with the consumers the blueprint binds to
	// it. Omitted when no loaded blueprint declares one, so the schema of a blueprint without
	// resources is byte-for-byte what it was.
	Resources []ResourceInfo `json:"resources,omitempty"`
}

// RecordedChatInfo identifies the workload and its effective capture level without any messages.
type RecordedChatInfo struct {
	Blueprint   string `json:"blueprint"`
	Workload    string `json:"workload"`
	CaptureMode string `json:"capture_mode"`
}

// MetaFields is the descriptive annotation payload shared by blueprint- and environment-level
// metadata (purely human-facing; never affects emission). Every field is omitempty so blueprints
// or envs without metadata serialize to nothing.
type MetaFields struct {
	Description string            `json:"description,omitempty"`
	Tags        []string          `json:"tags,omitempty"`
	Owner       string            `json:"owner,omitempty"`
	Links       map[string]string `json:"links,omitempty"`
	Category    string            `json:"category,omitempty"`
}

// EnvMetaInfo is one declared environment's name + metadata (UI display, decl order).
type EnvMetaInfo struct {
	Name string `json:"name"`
	MetaFields
}

// BlueprintMetaInfo carries one blueprint's name + metadata + per-env metadata for the operator UI.
type BlueprintMetaInfo struct {
	Name string `json:"name"`
	MetaFields
	Environments   []EnvMetaInfo            `json:"environments,omitempty"`
	CostProjection *BlueprintCostProjection `json:"cost_projection,omitempty"`
}

// BlueprintCostProjection is the startup-known upper bound for an explicit high-DPM blueprint.
// SeriesBudget is a fixed-minute data-point allowance. DPMPerSeries is the average effective rate
// across metric-bearing instances, so dividing by it gives the projected stable series capacity
// even when an instance declares an interval longer than the blueprint's high-DPM floor.
type BlueprintCostProjection struct {
	MetricInstances int     `json:"metric_instances"`
	MetricInterval  string  `json:"metric_interval"`
	DPMPerSeries    float64 `json:"dpm_per_series"`
	ProjectedSeries int     `json:"projected_series,omitempty"`
	ProjectedDPM    float64 `json:"projected_dpm,omitempty"`
	Unbounded       bool    `json:"unbounded,omitempty"`
}

// ConstructInfo is one construct instance in the schema, blueprint-qualified, with its enable state.
type ConstructInfo struct {
	Blueprint string `json:"blueprint"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
}

// ResourceInfo is one declared causal resource (environments[].resources) with the consumers the
// blueprint binds to it. No emitted series carries a resource name, so a scenario whose effect
// targets a resource is observed through its consumers' own identity: this list is how a client
// (the live scenario check) narrows a query to the series the resource can move.
type ResourceInfo struct {
	Blueprint string `json:"blueprint"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	// Env is the environment that declares the resource.
	Env string `json:"env"`
	// Alias is the base name that also targets this resource when its name is
	// `<base>-<lower(env)>` (a base-name target reaches it in every environment). Empty otherwise.
	Alias string `json:"alias,omitempty"`
	// HeldAcross is the dependency this pool, concurrency or queue resource holds its work
	// across: a slowed dependency stretches the resource's consumers too.
	HeldAcross string `json:"held_across,omitempty"`
	// Consumers is never null: a resource nothing binds lists an empty array.
	Consumers []ResourceConsumer `json:"consumers"`
}

// ResourceConsumer is one declared consumer of a causal resource: an `app` workload service node
// whose `uses` names it, or a construct bound to it (lambda function, sqs queue, solace queue,
// rds or docdb instance, agentcore runtime).
type ResourceConsumer struct {
	// Kind is the workload or construct kind (app, lambda, sqs, solace, rds, docdb, agentcore).
	Kind string `json:"kind"`
	// Name is the workload or construct instance name.
	Name string `json:"name"`
	// Service is the app service node that uses the resource; empty for a construct.
	Service string `json:"service,omitempty"`
	// Callers are the app services that call Service directly or transitively. Their server-span
	// latency includes the consumer's, so a fault that stretches the consumer stretches them.
	Callers []string `json:"callers,omitempty"`
	// Identity is the consumer's emitted identity as label name to value, exactly as the series
	// carry it (a lambda's dimension_FunctionName, an sqs queue's dimension_QueueName and name, a
	// solace queue's instance, vpn_name and queue_name, an rds instance's
	// dimension_DBInstanceIdentifier, a docdb cluster's dimension_DBClusterIdentifier, an
	// agentcore runtime's name (its ARN), an app node's service and deployment_environment_name).
	Identity map[string]string `json:"identity,omitempty"`
}

// ConstructKey is the single key formatter for a construct instance: "blueprint/kind:name".
func ConstructKey(blueprint, kind, name string) string { return blueprint + "/" + kind + ":" + name }

// validateConstructs checks every "blueprint/kind:name" key exists in the derived schema.
func validateConstructs(keys []string, schema Schema) error {
	known := map[string]bool{}
	for _, c := range schema.Constructs {
		known[ConstructKey(c.Blueprint, c.Kind, c.Name)] = true
	}
	for _, k := range keys {
		if !known[k] {
			return fmt.Errorf("unknown construct %q", k)
		}
	}
	return nil
}

// validateKinds checks every bare construct kind exists in the derived schema.
func validateKinds(kinds []string, schema Schema) error {
	known := map[string]bool{}
	for _, k := range schema.Kinds {
		known[k] = true
	}
	for _, k := range kinds {
		if !known[k] {
			return fmt.Errorf("unknown construct kind %q", k)
		}
	}
	return nil
}

// ValidateKinds is the validation POST /control/kinds applies, exported for startup seeding: every
// bare construct kind must exist in the schema's derived kind set, otherwise the error names it.
func ValidateKinds(kinds []string, schema Schema) error { return validateKinds(kinds, schema) }

// SeedDisabledKinds unions kinds into the stored disabled_kinds and persists the result through the
// ordinary mutation path (so it is gated, atomic and, for a Kubernetes backend, compare-and-swapped
// like any POST). Existing entries keep their order and the new ones are appended. An empty or
// already-contained list performs no write. Startup calls this before the first control snapshot is
// applied; POST /control/kinds afterwards still replaces the whole list. The kinds also stay valid
// for POST /control/kinds and appear in the schema's kinds even when the runner no longer carries a
// construct of that kind (a startup-disabled Synthetic Monitoring lane is removed from the process),
// so re-posting the list GET /control/state returned is accepted.
func (s *Store) SeedDisabledKinds(ctx context.Context, kinds []string) (State, error) {
	if len(kinds) == 0 {
		return s.Snapshot(), nil
	}
	s.writeMu.Lock()
	s.mu.Lock()
	for _, k := range kinds {
		if !slices.Contains(s.startupKinds, k) {
			s.startupKinds = append(s.startupKinds, k)
		}
	}
	s.mu.Unlock()
	current := s.Snapshot()
	s.writeMu.Unlock()
	missing := false
	for _, k := range kinds {
		if !slices.Contains(current.DisabledKinds, k) {
			missing = true
			break
		}
	}
	if !missing {
		return current, nil
	}
	return s.UpdateContext(ctx, func(st *State) {
		for _, k := range kinds {
			if !slices.Contains(st.DisabledKinds, k) {
				st.DisabledKinds = append(st.DisabledKinds, k)
			}
		}
	})
}

// ModeInfo is one failure mode in the schema.
type ModeInfo struct {
	Name string `json:"name"`
	Axis string `json:"axis"`
	Help string `json:"help"`
}

// TargetInfo is one addressable target; Scalable is non-nil when live-scalable. Blueprint names the
// owning blueprint (authoritative — same as ScenarioInfo/ConstructInfo) so the UI never has to guess
// ownership from a name-prefix heuristic. The scaling wire key is the qualified "Blueprint/Name" id.
type TargetInfo struct {
	Blueprint string        `json:"blueprint"`
	Name      string        `json:"name"`
	Axis      string        `json:"axis"`
	Scalable  *ScalableInfo `json:"scalable"`
}

// ScalableInfo bounds a scalable target and reports its current effective count.
type ScalableInfo struct {
	Dimension string `json:"dimension"`
	Min       int    `json:"min"`
	Max       int    `json:"max"`
	Default   int    `json:"default"`
	Current   int    `json:"current"`
}

// ScenarioInfo is one defined scenario, blueprint-qualified, with its activation state.
type ScenarioInfo struct {
	Blueprint string       `json:"blueprint"`
	Name      string       `json:"name"`
	Title     string       `json:"title"`
	Summary   string       `json:"summary"`
	Effects   []EffectInfo `json:"effects"`
	Active    bool         `json:"active"`
}

// EffectInfo mirrors a scenario effect for display.
type EffectInfo struct {
	Mode      string  `json:"mode"`
	Target    string  `json:"target"`
	Intensity float64 `json:"intensity"`
}

// validateScenarios checks every activation id ("blueprint/name") exists in the derived schema.
func validateScenarios(ids []string, schema Schema) error {
	known := map[string]bool{}
	for _, s := range schema.Scenarios {
		known[s.Blueprint+"/"+s.Name] = true
	}
	for _, id := range ids {
		if !known[id] {
			return fmt.Errorf("unknown scenario %q", id)
		}
	}
	return nil
}

// validateScaling checks each entry targets a scalable target within bounds. Scalable targets are
// workloads, keyed by the qualified "blueprint/name" id (the same form as scenario ids) so the same
// bare workload name declared in two blueprints stays distinct.
func validateScaling(m map[string]int, schema Schema) error {
	bounds := map[string]ScalableInfo{}
	for _, t := range schema.Targets {
		if t.Scalable != nil {
			bounds[t.Blueprint+"/"+t.Name] = *t.Scalable
		}
	}
	for key, count := range m {
		b, ok := bounds[key]
		if !ok {
			return fmt.Errorf("target %q is not scalable", key)
		}
		if count < b.Min || count > b.Max {
			return fmt.Errorf("scaling %q=%d out of [%d,%d]", key, count, b.Min, b.Max)
		}
	}
	return nil
}

// ScheduleSpec formats a shape-engine schedule entry: mode@at/for[#intensity][@target].
// It is the single formatter shared by the control POST path and the runner's incident view,
// mirroring blueprint.scheduleEntry so runtime and declared incidents use identical grammar.
func ScheduleSpec(mode, target, at, forDur string, intensity float64) string {
	entry := mode + "@" + at + "/" + forDur
	if intensity > 0 {
		entry += "#" + strconv.FormatFloat(intensity, 'g', -1, 64)
	}
	if target != "" {
		entry += "@" + target
	}
	return entry
}

// IncidentInfo is one incident (declared in a blueprint OR operator-created at runtime) for
// GET /control/incidents. ActiveNow is computed authoritatively in Go (shape.Engine.Active);
// the UI parses ScheduleSpec for timeline layout only.
type IncidentInfo struct {
	Source       string  `json:"source"` // "declared" | "runtime"
	ID           string  `json:"id"`     // runtime only ("" for declared)
	Blueprint    string  `json:"blueprint"`
	Mode         string  `json:"mode"`
	Target       string  `json:"target"`
	At           string  `json:"at"`  // "" for declared (parse ScheduleSpec UI-side)
	For          string  `json:"for"` // ""  for declared
	ScheduleSpec string  `json:"schedule_spec"`
	Intensity    float64 `json:"intensity"`
	ActiveNow    bool    `json:"active_now"`
}

// IncidentSource supplies the incident list + runtime-incident validation for the
// /control/incidents routes. Implemented by the runner (it owns the shape engines + schema);
// control stays decoupled from runner/shape by depending only on this interface.
type IncidentSource interface {
	ControlIncidents() []IncidentInfo
	ValidateRuntimeIncident(RuntimeIncident) error
}

// StartupKinds returns the kinds seeded by SeedDisabledKinds.
func (s *Store) StartupKinds() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string{}, s.startupKinds...)
}

// startupKindsSource adds the startup-seeded kinds to the runner-derived schema's kind set.
type startupKindsSource struct {
	SchemaSource
	store *Store
}

func (s startupKindsSource) ControlSchema() Schema {
	schema := s.SchemaSource.ControlSchema()
	for _, k := range s.store.StartupKinds() {
		if !slices.Contains(schema.Kinds, k) {
			schema.Kinds = append(schema.Kinds, k)
		}
	}
	return schema
}
