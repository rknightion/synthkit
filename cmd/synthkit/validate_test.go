// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestValidateCLI(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	binary := filepath.Join(tmp, "synthkit")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, "./cmd/synthkit")
	build.Dir = root
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(500) }))
	defer server.Close()
	fixture := filepath.Join(tmp, "fixture")
	if err := os.Mkdir(fixture, 0700); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(filepath.Join(root, "blueprints", "k8s-minimal.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fixture, "a.yaml"), original, 0600); err != nil {
		t.Fatal(err)
	}
	collision := strings.Replace(string(original), "name: k8s-minimal", "name: collision", 1)
	if collision == string(original) {
		t.Fatal("fixture blueprint identity not replaced")
	}
	if err := os.WriteFile(filepath.Join(fixture, "b.yaml"), []byte(collision), 0600); err != nil {
		t.Fatal(err)
	}
	schemaDir := filepath.Join(tmp, "schema")
	if err := os.Mkdir(schemaDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(schemaDir, "bad.yaml"), []byte("name: bad\nunknown_field: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	workloadDir := filepath.Join(tmp, "workload")
	if err := os.Mkdir(workloadDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workloadDir, "voice.yaml"), []byte(`name: voice
environments:
  - name: office
integrations:
  graph2otel:
    teams_calls: {enabled: true}
    teams_call_workload: {employee_starts_per_seat_busy_hour: -1}
`), 0600); err != nil {
		t.Fatal(err)
	}
	const voiceFixture = `environments: [{name: office}]
integrations:
  graph2otel:
    tenant:
      sites: [{name: North, country: GB, time_zone: UTC, phone_count: 3}]
`
	const siteCanary, ordinalCanary = "fictional-unresolved-site-canary", "fictional-invalid-ordinal-canary"
	const numericCanary, nullCanary = "zorbfox", "fictional-invalid-null-canary"
	const mergeCanary = "fictional-unused-merge-canary"
	const health = "    selfobs_collectors: {enabled: true}\n"
	const phone = "    teams_phone: {enabled: true}\n"
	const nan = "    teams_call_workload: {offered_inbound_per_busy_hour: .nan}\n"
	const number = "    voice:\n      numbers:\n        - {site: North, slot: !!int 2, route: calling_plan, subscriber: 0x1}\n"
	const optionalNullAndMerge = "    voice:\n      numbers:\n        - {site: North, slot: 1, route: calling_plan, subscriber: !!null ~}\n        - <<: {subscriber: !!null " + mergeCanary + "}\n          site: North\n          slot: 2\n          route: calling_plan\n          subscriber: 1\n"
	for name, config := range map[string]string{
		"unresolved-site":     strings.Replace(number, "site: North", "site: "+siteCanary, 1),
		"malformed-ordinal":   strings.Replace(number, "!!int 2", "!!int "+ordinalCanary, 1),
		"malformed-null":      strings.Replace(number, "subscriber: 0x1", "subscriber: !!null "+nullCanary, 1),
		"null-required-slot":  strings.Replace(number, "!!int 2", "!!null ~", 1),
		"malformed-numeric":   "    teams_call_workload:\n      offered_inbound_per_busy_hour: !!float " + numericCanary + "\n",
		"optional-null-merge": health + phone + optionalNullAndMerge,
		"unused-profile":      health + nan,
		"unused-phone":        health + nan + phone + number,
		"phone-default":       health + phone + number,
		"phone-without-voice": phone,
	} {
		if err := os.WriteFile(filepath.Join(workloadDir, name+".yaml"), []byte("name: "+name+"\n"+voiceFixture+config), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, dir, selection, wantDiagnostic string
		ok                                   bool
	}{
		{"shipped", filepath.Join(root, "blueprints"), "otlp-native", "", true},
		{"collision", fixture, "*", "collision", false},
		{"missing", fixture, "missing", "", false},
		{"schema", schemaDir, "bad", "unknown_field", false},
		{"invalid Teams workload", workloadDir, "voice", "teams_call_workload: Teams workload rates must be non-negative and finite", false},
		{"unknown voice site", workloadDir, "unresolved-site", "voice.numbers[0].site must name a resolved site", false},
		{"bad tagged ordinal", workloadDir, "malformed-ordinal", "voice ordinal must be a YAML integer representable as int", false},
		{"bad tagged null", workloadDir, "malformed-null", "cannot construct", false},
		{"null required slot", workloadDir, "null-required-slot", "voice.numbers[0].slot is outside", false},
		{"bad tagged workload number", workloadDir, "malformed-numeric", "teams_call_workload value must be a YAML number", false},
		{"optional null and merge override", workloadDir, "optional-null-merge", "", true},
		{"unused profile with health", workloadDir, "unused-profile", "", true},
		{"unused profile with health and phone", workloadDir, "unused-phone", "", true},
		{"default profile with health and phone", workloadDir, "phone-default", "", true},
		{"unmarked build failure", workloadDir, "phone-without-voice", "series projection unavailable", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := filepath.Join(tmp, tc.name+"-state")
			cmd := exec.CommandContext(ctx, binary, "-validate", "-env", filepath.Join(tmp, "absent.env"))
			cmd.Dir = tmp
			cmd.Env = append(os.Environ(), "BLUEPRINTS="+tc.dir, "BLUEPRINT_NAMES="+tc.selection, "BLUEPRINT_DATA_DIR="+state, "CONFIG_SNAPSHOT_PATH="+state+".json", "DRY_RUN=false", "SELFOBS_ENABLED=true", "GC_PROM_RW="+server.URL, "GC_LOKI="+server.URL, "GC_OTLP_ENDPOINT="+server.URL, "GC_SELF_OTLP_ENDPOINT="+server.URL, "GC_PYROSCOPE_SERVER="+server.URL)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			for _, canary := range []string{siteCanary, ordinalCanary, numericCanary, nullCanary, mergeCanary} {
				if bytes.Contains(out, []byte(canary)) {
					t.Error("CLI stdout exposed a rejected voice value")
				}
				if strings.Contains(stderr.String(), canary) {
					t.Error("CLI stderr exposed a rejected voice value")
				}
			}
			if t.Failed() {
				return
			}
			if (err == nil) != tc.ok {
				t.Fatalf("exit: %v, stdout: %s, stderr: %s", err, out, stderr.String())
			}
			if tc.selection == "malformed-numeric" {
				if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
					t.Fatalf("invalid numeric input must exit 1, got %v", err)
				}
			}
			var report struct {
				OK         bool `json:"ok"`
				Blueprints []struct {
					Name        string `json:"name"`
					Cardinality int    `json:"cardinality"`
				} `json:"blueprints"`
				Diagnostics []struct {
					Detail string `json:"detail"`
				} `json:"diagnostics"`
			}
			if err := json.Unmarshal(out, &report); err != nil {
				t.Fatalf("JSON: %v: %s", err, out)
			}
			if report.OK != tc.ok {
				t.Fatalf("ok=%v", report.OK)
			}
			if tc.ok && (len(report.Blueprints) != 1 || report.Blueprints[0].Name != tc.selection || report.Blueprints[0].Cardinality < 0) {
				t.Fatalf("unexpected accepted blueprint: %+v", report)
			}
			if tc.name == "shipped" && report.Blueprints[0].Cardinality <= 0 {
				t.Fatalf("missing native metric projection: %+v", report)
			}
			if !tc.ok && len(report.Diagnostics) == 0 {
				t.Fatal("missing diagnostics")
			}
			matched := tc.wantDiagnostic == ""
			for _, d := range report.Diagnostics {
				matches := strings.Contains(d.Detail, tc.wantDiagnostic)
				switch tc.name {
				case "invalid Teams workload":
					matches = matches && strings.HasPrefix(d.Detail, "build: ")
				case "bad tagged ordinal":
					matches = matches && strings.Contains(d.Detail, "line ")
				case "bad tagged null":
					matches = matches && strings.Contains(d.Detail, `integration "graph2otel" config`) && strings.Contains(d.Detail, "!!null")
				case "bad tagged workload number":
					matches = matches && strings.Contains(d.Detail, `integration "graph2otel" config`) && strings.Contains(d.Detail, "line ")
				case "unmarked build failure":
					matches = d.Detail == tc.wantDiagnostic
				}
				matched = matched || matches
			}
			if !matched {
				t.Fatalf("expected diagnostic %q: %s", tc.wantDiagnostic, out)
			}
			for _, path := range []string{state, state + ".json"} {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatalf("state path touched: %s: %v", path, err)
				}
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("network calls: %d", calls.Load())
	}
}

func TestValidateStagedSourcesReadOnly(t *testing.T) {
	tmp := t.TempDir()
	baked := filepath.Join(tmp, "baked")
	data := filepath.Join(tmp, "data")
	custom := filepath.Join(data, "custom")
	git := filepath.Join(data, "git", "local")
	for _, dir := range []string{baked, custom, git} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := filepath.Join(tmp, "state.json")
	files := map[string]string{
		filepath.Join(custom, "upload__a.yaml"):    "name: a\nenvironments: [{name: test}]\n",
		filepath.Join(git, "b.yaml"):               "name: b\nenvironments: [{name: test}]\n",
		filepath.Join(data, ".boot-manifest.json"): "{}",
		snapshot: `{"blueprint_sources":[{"id":"local","name":"local","namespace":"repo","url":"https://example.invalid/repo.git","ref":"refs/heads/main","fetched_sha":"abc"}]}`,
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	type stamp struct {
		Hash     [32]byte
		Mode     os.FileMode
		Modified time.Time
	}
	capture := func() map[string]stamp {
		t.Helper()
		result := map[string]stamp{}
		err := filepath.Walk(tmp, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			s := stamp{Mode: info.Mode(), Modified: info.ModTime()}
			if !info.IsDir() {
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				s.Hash = sha256.Sum256(b)
			}
			result[path] = s
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	before := capture()
	t.Setenv("BLUEPRINTS", baked)
	t.Setenv("BLUEPRINT_DATA_DIR", data)
	t.Setenv("CONFIG_SNAPSHOT_PATH", snapshot)
	t.Setenv("BLUEPRINT_NAMES", "upload/a,repo/b")
	var out bytes.Buffer
	if err := runValidate(filepath.Join(tmp, "absent.env"), &out); err != nil {
		t.Fatalf("validate: %v: %s", err, out.String())
	}
	var report validateReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Blueprints) != 2 || report.Blueprints[0].Name != "repo/b" || report.Blueprints[1].Name != "upload/a" {
		t.Fatalf("source selection: %s", out.String())
	}
	after := capture()
	if len(before) != len(after) {
		t.Fatal("state files added or removed")
	}
	for path, expected := range before {
		if after[path] != expected {
			t.Fatalf("state mutated: %s", path)
		}
	}
}
