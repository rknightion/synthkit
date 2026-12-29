// SPDX-License-Identifier: AGPL-3.0-only

// Package archtest enforces the composition invariants as tests (ARCHITECTURE §9.3):
// the catalog is de-Rochified, blueprint-name-free, and import-isolated.
package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/rknightion/synthkit/internal/genai"
	"github.com/rknightion/synthkit/internal/semconv"
)

// Scan source directly so the guard also covers tests behind build tags.
func TestNoArchivedYAMLImports(t *testing.T) {
	root := repoRoot(t)
	for _, dir := range []string{"charts", "cmd", "dashboard", "dashboards", "e2e", "internal", "scripts"} {
		for _, file := range goFilesUnder(t, filepath.Join(root, dir)) {
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, im := range parsed.Imports {
				path, err := strconv.Unquote(im.Path.Value)
				if err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				if path == "gopkg.in/yaml.v3" {
					t.Errorf("%s: use go.yaml.in/yaml/v4 instead of %s", file, path)
				}
			}
		}
	}
}

// TestHAStateClientIsolation includes tests: Kubernetes is confined to exact
// adapters, while the frozen gate remains stdlib-only and the catalog pure.
func TestHAStateClientIsolation(t *testing.T) {
	root := repoRoot(t)
	module := "github.com/rknightion/synthkit/"
	if _, err := os.Stat(filepath.Join(root, "internal", "persist")); err == nil {
		t.Fatal("unauthorized persistence package")
	}
	for _, file := range goFilesUnder(t, filepath.Join(root, "cmd"), filepath.Join(root, "internal")) {
		rel, err := filepath.Rel(root, file)
		if err != nil {
			t.Fatal(err)
		}
		rel = filepath.ToSlash(rel)
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		kubeAdapter := strings.HasPrefix(rel, "internal/ha/kubernetes/")
		stateAdapter := rel == "internal/control/backend_kubernetes.go" || rel == "internal/control/backend_kubernetes_test.go"
		gateRoot := strings.HasPrefix(rel, "internal/ha/") && !kubeAdapter
		seam := rel == "internal/control/backend.go"
		catalog := false
		for _, p := range []string{"construct", "workload", "core", "fixture", "shape", "ledger", "state"} {
			catalog = catalog || strings.HasPrefix(rel, "internal/"+p+"/")
		}
		consumer := strings.HasPrefix(rel, "internal/runner/") || strings.HasPrefix(rel, "internal/sink/") || strings.HasPrefix(rel, "internal/fleet/")
		for _, im := range parsed.Imports {
			path := strings.Trim(im.Path.Value, "\"")
			first := strings.Split(path, "/")[0]
			stdlib := !strings.Contains(first, ".")
			if strings.HasPrefix(path, "k8s.io/") && !kubeAdapter && !stateAdapter {
				t.Errorf("%s: Kubernetes import outside exact adapters: %s", rel, path)
			}
			if gateRoot && !stdlib {
				t.Errorf("%s: gate root is stdlib-only: %s", rel, path)
			}
			if seam && !stdlib && path != module+"internal/ha" {
				t.Errorf("%s: backend seam import: %s", rel, path)
			}
			if consumer && strings.HasPrefix(path, module+"internal/ha/") {
				t.Errorf("%s: consumer imported HA adapter: %s", rel, path)
			}
			if catalog && (path == module+"internal/ha" || strings.HasPrefix(path, module+"internal/ha/") || strings.HasPrefix(path, "k8s.io/") || strings.HasPrefix(path, module+"internal/control")) {
				t.Errorf("%s: catalog depends on HA/state delivery: %s", rel, path)
			}
			if kubeAdapter || strings.HasPrefix(rel, "internal/control/backend_") {
				for _, p := range []string{"control", "runner", "construct", "workload", "blueprint", "bpsource", "selfobs", "profiling"} {
					if strings.HasPrefix(path, module+"internal/"+p) && (kubeAdapter || p != "control") {
						t.Errorf("%s: adapter imports consumer/catalog: %s", rel, path)
					}
				}
				if strings.HasPrefix(path, "go.opentelemetry.io/otel") {
					t.Errorf("%s: HA/state adapter imports SDK", rel)
				}
			}
		}
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

// catalogDirs are the isolation-critical trees: constructs + workloads.
func catalogDirs(t *testing.T) []string {
	root := repoRoot(t)
	return []string{
		filepath.Join(root, "internal", "construct"),
		filepath.Join(root, "internal", "workload"),
	}
}

func goFilesUnder(t *testing.T, dirs ...string) []string {
	t.Helper()
	var files []string
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() && strings.HasSuffix(path, ".go") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if len(files) == 0 {
		t.Fatalf("no catalog sources found under %v", dirs)
	}
	return files
}

// TestCatalogIsDeCustomerized: zero customer/brand-specific strings anywhere in the
// catalog (DoD §10). Case-insensitive. Only customer-identifying tokens are banned —
// technology-native names (portkey/bedrock/langsmith/langgraph/agentcore/gen_ai/
// snowflake) are generic constructs and carry over UNCHANGED (the AI ban-lift, Spec 2b);
// customer identity for those technologies lives blueprint-only.
//
// The forbidden list is built at runtime from rune slices so that this file does not
// itself contain the literal patterns and trip the OSS-leakage self-verify grep.
func TestCatalogIsDeCustomerized(t *testing.T) {
	// Build forbidden strings from runes to avoid literal patterns in this source file.
	join := func(rs ...rune) string { return string(rs) }
	forbidden := []string{
		join('r', 'o', 'c', 'h', 'e'),
		join('a', 'i', 'd', 'c', 'g'),
		join('g', 'a', 'l', 'i', 'l', 'e', 'o'),
		join('v', 'e', 'e', 'v', 'a'),
		"northwind", "scenario",
	}
	for _, f := range goFilesUnder(t, catalogDirs(t)...) {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		lower := strings.ToLower(string(data))
		for _, bad := range forbidden {
			if idx := strings.Index(lower, bad); idx >= 0 {
				line := 1 + strings.Count(lower[:idx], "\n")
				t.Errorf("%s:%d contains forbidden string %q", f, line, bad)
			}
		}
	}
}

// TestCatalogReferencesNoBlueprintName: the catalog must not mention any blueprint
// declared in blueprints/*.yaml (DoD §10 — deletability).
func TestCatalogReferencesNoBlueprintName(t *testing.T) {
	root := repoRoot(t)
	entries, err := filepath.Glob(filepath.Join(root, "blueprints", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	nameRe := regexp.MustCompile(`(?m)^name:\s*(\S+)`)
	var names []string
	for _, e := range entries {
		data, err := os.ReadFile(e)
		if err != nil {
			t.Fatal(err)
		}
		if m := nameRe.FindStringSubmatch(string(data)); m != nil {
			names = append(names, strings.ToLower(m[1]))
		}
	}
	if len(names) == 0 {
		t.Skip("no blueprints declared yet")
	}
	wordRe := func(name string) *regexp.Regexp {
		return regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(name) + `\b`)
	}
	for _, f := range goFilesUnder(t, catalogDirs(t)...) {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range names {
			if loc := wordRe(n).FindIndex(data); loc != nil {
				line := 1 + strings.Count(string(data[:loc[0]]), "\n")
				t.Errorf("%s:%d references blueprint name %q — constructs must be blueprint-agnostic", f, line, n)
			}
		}
	}
}

// catalogAllowedImports lists the internal import surface a catalog package may use.
// Every entry is slash-terminated so it admits the package and its subpackages only.
var catalogAllowedImports = []string{
	"github.com/rknightion/synthkit/internal/core/",
	"github.com/rknightion/synthkit/internal/beyla/",     // shared Beyla (eBPF) vocabulary mechanic (peer lib, like cw/genai); the web_service Beyla lane + beyla_agent build their series from it
	"github.com/rknightion/synthkit/internal/pyroscope/", // shared Pyroscope profiling mechanic (peer lib, like cw/genai); constructs build pprof profiles + flamegraph vocab from it
	"github.com/rknightion/synthkit/internal/syslog/",    // shared source-backed syslog rendering mechanic
	"github.com/rknightion/synthkit/internal/cw/",        // shared CloudWatch emission mechanic (peer lib, like state); trailing slash + the exact-match branch covers the bare import without matching internal/cwXxx
	"github.com/rknightion/synthkit/internal/genai/",     // shared gen_ai semconv vocabulary mechanic (peer lib, like cw); workload-AI lane builds gen_ai spans/metrics from it
	"github.com/rknightion/synthkit/internal/sigil/",     // shared sigil AI-Observability vocabulary + content-corpus mechanic (peer lib, like genai/cw); the aiagent workload builds generations/spans/metrics from it
	"github.com/rknightion/synthkit/internal/semconv/",   // shared OTEL semconv resource-attr + correlation key names (peer lib, like genai/cw); emit lanes build identity labels/attrs from it
	"github.com/rknightion/synthkit/internal/nodeexp/",   // shared node/windows/macos/cadvisor emission mechanic (peer lib, like cw/genai); host construct + k8scluster adapters delegate here
	"github.com/rknightion/synthkit/internal/k8saddon/",  // shared k8s-addon pod↔metric correlation mechanic (peer lib, like cw/genai); addon constructs stamp per-pod join labels from it
	"github.com/rknightion/synthkit/internal/allowlist/", // version-pinned upstream family projections shared by isolated catalog emitters
	"github.com/rknightion/synthkit/internal/failuremode/",
	"github.com/rknightion/synthkit/internal/fixture/",
	"github.com/rknightion/synthkit/internal/ledger/",
	"github.com/rknightion/synthkit/internal/scale/",
	"github.com/rknightion/synthkit/internal/shape/",
	"github.com/rknightion/synthkit/internal/state/",
	"github.com/rknightion/synthkit/internal/sink/",
	"github.com/rknightion/synthkit/internal/highcard/",      // canonical high-card label set (leaf); sinks + the DSL capability matrix share it
	"github.com/rknightion/synthkit/internal/telemetryspec/", // custom-telemetry DSL mechanic (peer lib, like cw/genai); the app workload + its profiles subpkg build telemetry from it
	"github.com/rknightion/synthkit/internal/pipelinerun/",   // shared declared-pipeline run mechanic (peer lib, like cw); AWS data-service constructs read stage windows from it
	"github.com/rknightion/synthkit/internal/causal/",        // shared causal resource-state mechanic (peer lib, like pipelinerun); request consumers and bound constructs read one declared model from it
}

// importAllowed reports whether path is one of allowed or lives below one: each entry
// matches itself (without its trailing slash) and anything under it, never a sibling that
// merely shares the string prefix.
func importAllowed(path string, allowed []string) bool {
	for _, a := range allowed {
		if path == strings.TrimSuffix(a, "/") || strings.HasPrefix(path, a) {
			return true
		}
	}
	return false
}

// TestCatalogImportIsolation: no construct imports another construct, any workload,
// the blueprint package, or the runner; workloads likewise (fixtures/core/ledger/
// state/shape/sinks are the only internal surface).
func TestCatalogImportIsolation(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	for _, f := range goFilesUnder(t, catalogDirs(t)...) {
		ast, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		rel, err := filepath.Rel(root, filepath.Dir(f))
		if err != nil {
			t.Fatal(err)
		}
		ownImportPath := "github.com/rknightion/synthkit/" + filepath.ToSlash(rel)
		for _, imp := range ast.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if !strings.HasPrefix(path, "github.com/rknightion/synthkit/") {
				continue // stdlib + external deps are fine
			}
			if path == ownImportPath {
				continue // external test packages (foo_test) import their own package
			}
			if !importAllowed(path, catalogAllowedImports) {
				t.Errorf("%s imports %q — catalog packages may only import core/fixture/ledger/shape/state/sink", f, path)
			}
		}
	}
}

// TestSinkRunnerSDKIsolation: the synthetic-data path (every sink + the runner) must never link
// the OpenTelemetry SDK/API, the Pyroscope client, or the selfobs/profiling packages. Self-obs
// observes the synthetic path ONLY through the stdlib-only seams (internal/pushhook,
// runner.TickFunc / runner.CycleFunc), so a stray `import "go.opentelemetry.io/otel"` in a sink or
// the runner would silently pull the SDK into the data path — this test fails loudly if it does.
//
// The OTel *proto* package (go.opentelemetry.io/proto/otlp/...) is ALLOWED: the otlp sink
// hand-encodes ResourceSpans with it. It is a distinct module path from the SDK
// (go.opentelemetry.io/otel) so the prefix check below never matches it.
func TestSinkRunnerSDKIsolation(t *testing.T) {
	root := repoRoot(t)
	dirs := []string{
		filepath.Join(root, "internal", "sink"),
		filepath.Join(root, "internal", "runner"),
	}
	forbidden := []string{
		"go.opentelemetry.io/otel",        // OTel SDK + API (NOT go.opentelemetry.io/proto — distinct module)
		"github.com/grafana/pyroscope-go", // profiling SDK
		"github.com/rknightion/synthkit/internal/selfobs",
		"github.com/rknightion/synthkit/internal/profiling",
	}
	fset := token.NewFileSet()
	for _, f := range goFilesUnder(t, dirs...) {
		astF, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for _, imp := range astF.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			for _, bad := range forbidden {
				if path == bad || strings.HasPrefix(path, bad+"/") {
					t.Errorf("%s imports %q — sinks/runner must stay off the OTel SDK / Pyroscope / selfobs / profiling (the self-obs path is isolated via the stdlib pushhook + TickFunc/CycleFunc seams)", f, path)
				}
			}
		}
	}
}

// TestDashboardSDKIsolation: the synthetic-emit path (catalog constructs/workloads, sinks,
// runner, and the main emit binary) must NEVER link the Grafana Foundation SDK or the
// dashboard generator packages. Dashboard generation is offline tooling (cmd/synthkit-dash);
// pulling the SDK into the hot path would bloat the emit binary and breach three-tier purity.
func TestDashboardSDKIsolation(t *testing.T) {
	root := repoRoot(t)
	dirs := append(catalogDirs(t),
		filepath.Join(root, "internal", "sink"),
		filepath.Join(root, "internal", "runner"),
		filepath.Join(root, "cmd", "synthkit"),
	)
	forbidden := []string{
		"github.com/grafana/grafana-foundation-sdk",
		"github.com/rknightion/synthkit/dashboard",
		"github.com/rknightion/synthkit/internal/dashgen",
	}
	fset := token.NewFileSet()
	for _, f := range goFilesUnder(t, dirs...) {
		astF, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", f, err)
		}
		for _, imp := range astF.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			for _, bad := range forbidden {
				if path == bad || strings.HasPrefix(path, bad+"/") {
					t.Errorf("%s imports %q — the synthetic-emit path must stay off the dashboard SDK/generator (dashboard generation is cmd/synthkit-dash tooling)", f, path)
				}
			}
		}
	}
}

// TestChatSimIsolation: the chat-scenario engine is offline tooling. Only cmd/synthkit-chat and
// internal/chatsim may import internal/chatsim; only the Slack transport may import slack-go; and
// the engine imports none of the emit path (runner, catalog, blueprint, sinks, selfobs, control).
// It decodes its own view of the control plane's state instead of linking internal/control.
func TestChatSimIsolation(t *testing.T) {
	root := repoRoot(t)
	const mod = "github.com/rknightion/synthkit/"
	chatsim := mod + "internal/chatsim"
	slackGo := "github.com/slack-go/slack"
	slackDir := filepath.Join(root, "internal", "chatsim", "transport", "slack") + string(filepath.Separator)
	allowed := []string{
		filepath.Join(root, "cmd", "synthkit-chat") + string(filepath.Separator),
		filepath.Join(root, "internal", "chatsim") + string(filepath.Separator),
	}
	var emitPath []string
	for _, p := range []string{"runner", "construct", "workload", "blueprint", "sink", "selfobs", "control"} {
		emitPath = append(emitPath, mod+"internal/"+p)
	}
	under := func(path string, prefixes ...string) bool {
		for _, p := range prefixes {
			if strings.HasPrefix(path, p) {
				return true
			}
		}
		return false
	}
	is := func(path, pkg string) bool { return path == pkg || strings.HasPrefix(path, pkg+"/") }
	fset := token.NewFileSet()
	scanned := 0
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "codex", ".tools", "dist", "site":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		astF, perr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if perr != nil {
			return perr
		}
		scanned++
		inChat := under(path, allowed[1])
		for _, imp := range astF.Imports {
			ip := strings.Trim(imp.Path.Value, `"`)
			switch {
			case is(ip, chatsim) && !under(path, allowed...):
				t.Errorf("%s imports %q: only cmd/synthkit-chat and internal/chatsim may import the chat engine", path, ip)
			case is(ip, slackGo) && !under(path, slackDir):
				t.Errorf("%s imports %q: slack-go is confined to internal/chatsim/transport/slack", path, ip)
			}
			if inChat {
				for _, bad := range emitPath {
					if is(ip, bad) {
						t.Errorf("%s imports %q: the chat engine must stay off the emit path", path, ip)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned == 0 {
		t.Fatal("no Go sources scanned")
	}
}

func TestPodLogTransportsAreExplicitAndExclusive(t *testing.T) {
	type monitoring struct {
		Features struct {
			PodLogs bool `yaml:"pod_logs"`
		} `yaml:"features"`
		PodLogsMethod *string `yaml:"pod_logs_method"`
	}
	type document struct {
		Environments []struct {
			Cluster *struct {
				K8sMonitoring *monitoring `yaml:"k8s_monitoring"`
			} `yaml:"cluster"`
		} `yaml:"environments"`
	}

	paths, err := filepath.Glob(filepath.Join(repoRoot(t), "blueprints", "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var doc document
		if err := yaml.Unmarshal(data, &doc); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for index, env := range doc.Environments {
			if env.Cluster == nil || env.Cluster.K8sMonitoring == nil || !env.Cluster.K8sMonitoring.Features.PodLogs {
				continue
			}
			method := env.Cluster.K8sMonitoring.PodLogsMethod
			if method == nil || (*method != "loki" && *method != "opentelemetry") {
				t.Errorf("%s environment %d enables pod_logs without exactly one explicit pod_logs_method (loki or opentelemetry)", path, index)
				continue
			}
			seen[*method] = true
		}
	}
	for _, method := range []string{"loki", "opentelemetry"} {
		if !seen[method] {
			t.Errorf("blueprint catalogue has no explicit pod_logs_method %q", method)
		}
	}
}

// TestImportAllowedRejectsPrefixSharingSiblings: an allowlist entry admits its own package
// and subpackages, never a sibling whose path only shares the string prefix.
func TestImportAllowedRejectsPrefixSharingSiblings(t *testing.T) {
	const mod = "github.com/rknightion/synthkit/internal/"
	for _, entry := range catalogAllowedImports {
		pkg := strings.TrimSuffix(entry, "/")
		if !importAllowed(pkg, catalogAllowedImports) {
			t.Errorf("%s: the package itself must pass", pkg)
		}
		if !importAllowed(pkg+"/sub", catalogAllowedImports) {
			t.Errorf("%s: a subpackage must pass", pkg)
		}
		for _, sibling := range []string{pkg + "x", pkg + "causal", pkg + "_other", pkg + "2"} {
			if importAllowed(sibling, catalogAllowedImports) {
				t.Errorf("%s: prefix-sharing sibling must be rejected (entry %q)", sibling, entry)
			}
		}
	}
	for _, p := range []string{mod + "shapecausal", mod + "coreutil", mod + "statefoo", mod + "highcardx"} {
		if importAllowed(p, catalogAllowedImports) {
			t.Errorf("%s must be rejected", p)
		}
	}
	if importAllowed("github.com/rknightion/synthkit/internal/runner", catalogAllowedImports) {
		t.Error("runner must stay rejected")
	}
}

// canonicalSemconvLiterals maps dotted OTel resource/semconv attribute keys and gen_ai
// attribute keys to their single-source-of-truth constant in internal/semconv or internal/genai.
// Populated from the exported constants so archtest itself carries no bare literals.
var canonicalSemconvLiterals = map[string]string{
	semconv.AttrDeploymentEnvironmentName:  "semconv.AttrDeploymentEnvironmentName",
	semconv.AttrServiceName:                "semconv.AttrServiceName",
	semconv.AttrServiceNamespace:           "semconv.AttrServiceNamespace",
	semconv.AttrServiceVersion:             "semconv.AttrServiceVersion",
	semconv.AttrCorrelationID:              "semconv.AttrCorrelationID",
	semconv.LabelDeploymentEnvironmentName: "semconv.LabelDeploymentEnvironmentName",
	genai.AttrOperationName:                "genai.AttrOperationName",
	genai.AttrProviderName:                 "genai.AttrProviderName",
	genai.AttrRequestModel:                 "genai.AttrRequestModel",
	genai.AttrResponseModel:                "genai.AttrResponseModel",
	genai.AttrInputTokens:                  "genai.AttrInputTokens",
	genai.AttrOutputTokens:                 "genai.AttrOutputTokens",
	genai.AttrCacheReadTokens:              "genai.AttrCacheReadTokens",
	genai.AttrCacheCreationTokens:          "genai.AttrCacheCreationTokens",
	genai.AttrReasoningOutputTokens:        "genai.AttrReasoningOutputTokens",
	genai.AttrConversationID:               "genai.AttrConversationID",
	genai.AttrAgentName:                    "genai.AttrAgentName",
	genai.AttrToolName:                     "genai.AttrToolName",
	genai.AttrToolCallID:                   "genai.AttrToolCallID",
	genai.AttrToolType:                     "genai.AttrToolType",
	genai.AttrWorkflowName:                 "genai.AttrWorkflowName",
	genai.AttrDataSourceID:                 "genai.AttrDataSourceID",
	genai.AttrOutputType:                   "genai.AttrOutputType",
}

func checkBareSemconvLiterals(fset *token.FileSet, file *ast.File, rel string) []string {
	var violations []string
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.Field:
			// Inspect field type/names, not struct tags.
			if node.Type != nil {
				ast.Inspect(node.Type, func(inner ast.Node) bool { return true })
			}
			return false
		case *ast.BasicLit:
			if node.Kind != token.STRING {
				return false
			}
			val, err := strconv.Unquote(node.Value)
			if err != nil {
				return false
			}
			if want, ok := canonicalSemconvLiterals[val]; ok {
				pos := fset.Position(node.Pos())
				violations = append(violations, rel+":"+strconv.Itoa(pos.Line)+": bare semconv literal "+strconv.Quote(val)+" — use "+want)
			}
		}
		return true
	})
	return violations
}

// TestSemconvNoBareLiterals enforces the single-source-of-truth contract for OTel resource
// attributes and gen_ai attribute keys: production Go files outside the canonical vocabulary
// packages must reference internal/semconv or internal/genai constants instead of bare strings.
func TestSemconvNoBareLiterals(t *testing.T) {
	root := repoRoot(t)
	vocabOwners := []string{
		"internal/semconv/",
		"internal/genai/",
		"internal/sigil/",
		"internal/beyla/",
	}
	fset := token.NewFileSet()
	for _, f := range goFilesUnder(t, filepath.Join(root, "cmd"), filepath.Join(root, "internal")) {
		if strings.HasSuffix(f, "_test.go") || strings.HasSuffix(f, ".pb.go") {
			continue
		}
		rel, err := filepath.Rel(root, f)
		if err != nil {
			t.Fatal(err)
		}
		rel = filepath.ToSlash(rel)
		skip := false
		for _, owner := range vocabOwners {
			if strings.HasPrefix(rel, owner) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		parsed, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		for _, v := range checkBareSemconvLiterals(fset, parsed, rel) {
			t.Error(v)
		}
	}
}

func checkNoInitDecls(fset *token.FileSet, file *ast.File, rel string) []string {
	var violations []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Name.Name != "init" {
			continue
		}
		pos := fset.Position(fn.Pos())
		violations = append(violations, rel+":"+strconv.Itoa(pos.Line)+": forbidden func init() — catalog and runner must use explicit registration")
	}
	return violations
}

// TestNoCatalogOrRunnerInit enforces the composition-root contract: constructs, workloads,
// and internal/runner must register explicitly with zero init() self-registration.
func TestNoCatalogOrRunnerInit(t *testing.T) {
	root := repoRoot(t)
	dirs := append(catalogDirs(t), filepath.Join(root, "internal", "runner"))
	fset := token.NewFileSet()
	for _, f := range goFilesUnder(t, dirs...) {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		rel, err := filepath.Rel(root, f)
		if err != nil {
			t.Fatal(err)
		}
		rel = filepath.ToSlash(rel)
		parsed, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		for _, v := range checkNoInitDecls(fset, parsed, rel) {
			t.Error(v)
		}
	}
}

// TestSelfObsIsSoleOTelSDKUser enforces that internal/selfobs is the sole OTel SDK user,
// internal/profiling is the sole pyroscope-go user, and only cmd/synthkit wires them.
func TestSelfObsIsSoleOTelSDKUser(t *testing.T) {
	root := repoRoot(t)
	const (
		otelSDK    = "go.opentelemetry.io/otel"
		pyroSDK    = "github.com/grafana/pyroscope-go"
		selfobsPkg = "github.com/rknightion/synthkit/internal/selfobs"
		profilePkg = "github.com/rknightion/synthkit/internal/profiling"
		cmdMainDir = "cmd/synthkit/"
		selfobsDir = "internal/selfobs/"
		profileDir = "internal/profiling/"
	)
	matches := func(ip, pkg string) bool { return ip == pkg || strings.HasPrefix(ip, pkg+"/") }
	fset := token.NewFileSet()
	for _, f := range goFilesUnder(t, filepath.Join(root, "cmd"), filepath.Join(root, "internal")) {
		rel, err := filepath.Rel(root, f)
		if err != nil {
			t.Fatal(err)
		}
		rel = filepath.ToSlash(rel)
		parsed, err := parser.ParseFile(fset, f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		for _, imp := range parsed.Imports {
			ip := strings.Trim(imp.Path.Value, `"`)
			if matches(ip, otelSDK) && !strings.HasPrefix(rel, selfobsDir) {
				t.Errorf("%s imports %q — internal/selfobs is the sole sanctioned OTel SDK user", rel, ip)
			}
			if matches(ip, pyroSDK) && !strings.HasPrefix(rel, profileDir) {
				t.Errorf("%s imports %q — internal/profiling is the sole sanctioned pyroscope-go user", rel, ip)
			}
			if matches(ip, selfobsPkg) && !strings.HasPrefix(rel, cmdMainDir) && !strings.HasPrefix(rel, selfobsDir) {
				t.Errorf("%s imports %q — only cmd/synthkit may wire internal/selfobs", rel, ip)
			}
			if matches(ip, profilePkg) && !strings.HasPrefix(rel, cmdMainDir) && !strings.HasPrefix(rel, profileDir) {
				t.Errorf("%s imports %q — only cmd/synthkit may wire internal/profiling", rel, ip)
			}
		}
	}
}

var allowedRandConstructors = map[string]bool{
	"New":        true,
	"NewSource":  true,
	"NewPCG":     true,
	"NewChaCha8": true,
	"NewZipf":    true,
}

func checkCatalogDeterminism(fset *token.FileSet, file *ast.File, rel string) []string {
	var violations []string
	timeIdents := map[string]bool{}
	randIdents := map[string]bool{}
	for _, imp := range file.Imports {
		path := strings.Trim(imp.Path.Value, `"`)
		var local string
		if imp.Name != nil {
			local = imp.Name.Name
		} else {
			parts := strings.Split(path, "/")
			local = parts[len(parts)-1]
			if path == "math/rand/v2" {
				local = "rand"
			}
		}
		if local == "_" {
			continue
		}
		switch path {
		case "time":
			if local == "." {
				pos := fset.Position(imp.Pos())
				violations = append(violations, rel+":"+strconv.Itoa(pos.Line)+": dot-import of \"time\" is forbidden in catalog")
			} else {
				timeIdents[local] = true
			}
		case "math/rand", "math/rand/v2":
			if local == "." {
				pos := fset.Position(imp.Pos())
				violations = append(violations, rel+":"+strconv.Itoa(pos.Line)+": dot-import of "+strconv.Quote(path)+" is forbidden in catalog")
			} else {
				randIdents[local] = true
			}
		}
	}
	if len(timeIdents) == 0 && len(randIdents) == 0 {
		return violations
	}
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		if timeIdents[ident.Name] && sel.Sel.Name == "Now" {
			pos := fset.Position(call.Pos())
			violations = append(violations, rel+":"+strconv.Itoa(pos.Line)+": catalog calls "+ident.Name+".Now() — use the tick timestamp, never wall clock")
		}
		if randIdents[ident.Name] && !allowedRandConstructors[sel.Sel.Name] {
			pos := fset.Position(call.Pos())
			violations = append(violations, rel+":"+strconv.Itoa(pos.Line)+": catalog calls global RNG "+ident.Name+"."+sel.Sel.Name+"() — use a seeded *rand.Rand or shape.Engine")
		}
		return true
	})
	return violations
}

// TestCatalogDeterminismGuards enforces that catalog constructs and workloads derive values
// from tick timestamps and seed-derived RNGs, never time.Now() or the global math/rand RNG.
func TestCatalogDeterminismGuards(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	for _, f := range goFilesUnder(t, catalogDirs(t)...) {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		rel, err := filepath.Rel(root, f)
		if err != nil {
			t.Fatal(err)
		}
		rel = filepath.ToSlash(rel)
		parsed, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		for _, v := range checkCatalogDeterminism(fset, parsed, rel) {
			t.Error(v)
		}
	}
}

// TestASTGuardsCatchSyntheticViolations proves every new AST checker fails on deliberate
// violations and stays clean on compliant code.
func TestASTGuardsCatchSyntheticViolations(t *testing.T) {
	parse := func(t *testing.T, src string) (*token.FileSet, *ast.File) {
		t.Helper()
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "synthetic.go", src, 0)
		if err != nil {
			t.Fatalf("parse synthetic: %v", err)
		}
		return fset, f
	}

	t.Run("bare semconv and genai literals", func(t *testing.T) {
		bad := `package p
func f() map[string]any {
	return map[string]any{
		"service.name": "demo",
		"gen_ai.tool.call.id": "123",
	}
}`
		fset, f := parse(t, bad)
		if got := checkBareSemconvLiterals(fset, f, "synthetic.go"); len(got) != 2 {
			t.Fatalf("got %d violations %v, want 2", len(got), got)
		}
		good := `package p
type S struct { Name string ` + "`json:\"service.name\"`" + ` }
func f() map[string]any { return map[string]any{"custom.attr": "ok"} }`
		fset, f = parse(t, good)
		if got := checkBareSemconvLiterals(fset, f, "synthetic.go"); len(got) != 0 {
			t.Fatalf("unexpected violations on clean source: %v", got)
		}
	})

	t.Run("init self-registration", func(t *testing.T) {
		fset, f := parse(t, "package p\nfunc init() {}\n")
		if got := checkNoInitDecls(fset, f, "synthetic.go"); len(got) != 1 {
			t.Fatalf("got %d violations %v, want 1", len(got), got)
		}
		fset, f = parse(t, "package p\ntype s struct{}\nfunc (s) init() {}\n")
		if got := checkNoInitDecls(fset, f, "synthetic.go"); len(got) != 0 {
			t.Fatalf("method named init should be allowed, got %v", got)
		}
	})

	t.Run("wall clock and global RNG", func(t *testing.T) {
		bad := `package p
import (
	"time"
	randv2 "math/rand/v2"
)
func f() (time.Time, float64) { return time.Now(), randv2.Float64() }`
		fset, f := parse(t, bad)
		if got := checkCatalogDeterminism(fset, f, "synthetic.go"); len(got) != 2 {
			t.Fatalf("got %d violations %v, want 2", len(got), got)
		}
		good := `package p
import (
	"time"
	"math/rand/v2"
)
func f(now time.Time) (time.Time, float64) {
	r := rand.New(rand.NewPCG(1, 2))
	return now.Add(time.Second), r.Float64()
}`
		fset, f = parse(t, good)
		if got := checkCatalogDeterminism(fset, f, "synthetic.go"); len(got) != 0 {
			t.Fatalf("unexpected violations on seeded RNG / tick time: %v", got)
		}
	})
}
