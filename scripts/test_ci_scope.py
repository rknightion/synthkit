# SPDX-License-Identifier: AGPL-3.0-only
"""Execution and contract tests for the checkout-free CI path-scope job and ci-success gate."""

from __future__ import annotations

import http.server
import importlib.util
import json
import os
import re
import subprocess
import sys
import tempfile
import textwrap
import threading
import unittest
from pathlib import Path
from typing import Any, ClassVar

ROOT = Path(__file__).resolve().parent.parent
WORKFLOW = ROOT / ".github/workflows/ci.yml"
SUITES = ("go", "ui", "docker", "e2e", "signal_fidelity", "helm", "helm_validate")
ALL = frozenset(SUITES)
NONE: frozenset[str] = frozenset()
BASE_SHA = "a" * 40
HEAD_SHA = "b" * 40


def jobs_map() -> dict[str, list[str]]:
    """Return {job_id: lines} for every job under `jobs:`."""
    lines = WORKFLOW.read_text(encoding="utf-8").splitlines()
    start = lines.index("jobs:") + 1
    jobs: dict[str, list[str]] = {}
    current: str | None = None
    for line in lines[start:]:
        match = re.match(r"^  ([a-zA-Z0-9_-]+):\s*$", line)
        if match:
            current = match.group(1)
            jobs[current] = []
        elif current is not None:
            jobs[current].append(line)
    return jobs


def job_header(job_id: str) -> list[str]:
    out: list[str] = []
    for line in jobs_map()[job_id]:
        if line.strip() == "steps:":
            break
        out.append(line)
    return out


def job_steps(job_id: str) -> list[tuple[str, list[str]]]:
    out: list[tuple[str, list[str]]] = []
    for line in jobs_map()[job_id]:
        match = re.match(r"^      - name: (.*)$", line)
        if match:
            out.append((match.group(1), []))
        elif out and (line.startswith("        ") or not line.strip()):
            out[-1][1].append(line)
    return out


def run_block(block: list[str]) -> str:
    start = next(i for i, line in enumerate(block) if re.match(r"^\s+run: \|$", line)) + 1
    body: list[str] = []
    for line in block[start:]:
        if line and not line.startswith("          "):
            break
        body.append(line)
    return textwrap.dedent("\n".join(body)) + "\n"


def extract_scope_script() -> str:
    step = dict(job_steps("scope"))["Classify changed paths"]
    block = run_block(step)
    match = re.search(r"python3 -I - <<'PY'\n(.*)\nPY\n$", block, re.DOTALL)
    if not match:
        raise AssertionError("scope step does not execute an inline python3 -I heredoc")
    return match.group(1) + "\n"


def extract_ci_success_gate_script() -> str:
    step = dict(job_steps("ci-success"))[
        "Fail if an application suite was skipped without a verdict"
    ]
    return run_block(step)


def load_scope_module() -> Any:
    with tempfile.NamedTemporaryFile("w", suffix=".py", encoding="utf-8", delete=False) as tmp:
        tmp.write(extract_scope_script())
        script_path = Path(tmp.name)
    try:
        spec = importlib.util.spec_from_file_location("ci_scope_inline", script_path)
        if spec is None or spec.loader is None:
            raise AssertionError("could not build module spec for inline scope script")
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module
    finally:
        script_path.unlink(missing_ok=True)


def expected_map(enabled: frozenset[str]) -> dict[str, str]:
    return {name: ("true" if name in enabled else "false") for name in SUITES}


def parse_github_output(path: Path) -> dict[str, str]:
    out: dict[str, str] = {}
    for line in path.read_text(encoding="utf-8").splitlines():
        key, sep, value = line.partition("=")
        if not sep:
            raise AssertionError(f"malformed GITHUB_OUTPUT line: {line!r}")
        out[key] = value
    return out


class _CompareHandler(http.server.BaseHTTPRequestHandler):
    status_code = 200
    payload: bytes = b"{}"
    seen_paths: ClassVar[list[str]] = []
    seen_auth: ClassVar[list[str | None]] = []

    def do_GET(self) -> None:
        self.__class__.seen_paths.append(self.path)
        self.__class__.seen_auth.append(self.headers.get("Authorization"))
        self.send_response(self.__class__.status_code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(self.__class__.payload)))
        self.end_headers()
        self.wfile.write(self.__class__.payload)

    def log_message(self, format: str, *args: object) -> None:
        del format, args


class ScopeWorkflowContractTest(unittest.TestCase):
    def test_scope_job_is_checkout_free_and_read_only(self) -> None:
        job_text = "\n".join(jobs_map()["scope"])
        header = "\n".join(job_header("scope"))
        self.assertNotIn("actions/checkout", job_text)
        self.assertIn("needs: changes", header)
        self.assertIn(
            "if: needs.changes.outputs.app == 'true' && needs.changes.outputs.tested_tree != 'true'",
            header,
        )
        self.assertIn("timeout-minutes: 5", header)
        self.assertIn("contents: read", header)
        self.assertNotIn("write", header)
        for name in SUITES:
            self.assertIn(f"{name}: ${{{{ steps.classify.outputs.{name} }}}}", header)

    def test_changes_coverage_and_aggregator_contracts_preserved(self) -> None:
        changes = "\n".join(jobs_map()["changes"])
        self.assertIn("contents: read", changes)
        self.assertIn("pull-requests: read", changes)
        self.assertIn("checks: read", changes)
        self.assertIn("tested-check: |\n        ci-success\n        go", changes)

        coverage = "\n".join(job_header("coverage"))
        self.assertIn("needs: [changes, go, go-cover, go-race]", coverage)
        self.assertIn("github.event_name != 'pull_request'", coverage)
        self.assertIn(
            "&& needs.changes.outputs.app == 'true' && needs.changes.outputs.tested_tree != 'true'",
            coverage,
        )

        aggregator = "\n".join(job_header("ci-success"))
        self.assertRegex(
            aggregator,
            r"needs: \[[^\]]*\bscope\b[^\]]*\bgo\b[^\]]*\bgo-cover\b[^\]]*\bgo-race\b[^\]]*, helm-validate, helm-validate-ha\]",
        )

    def test_e2e_builds_commit_tagged_images_once_with_layer_cache(self) -> None:
        e2e_job = "\n".join(jobs_map()["e2e"])
        self.assertIn("tags: synthkit-e2e:${{ github.sha }}", e2e_job)
        self.assertIn("tags: synthkit-e2e-receiver:${{ github.sha }}", e2e_job)
        self.assertIn("SYNTHKIT_E2E_IMAGE: synthkit-e2e:${{ github.sha }}", e2e_job)
        self.assertIn(
            "SYNTHKIT_E2E_RECEIVER_IMAGE: synthkit-e2e-receiver:${{ github.sha }}", e2e_job
        )
        self.assertIn("SYNTHKIT_E2E_EXPECTED_REVISION: ${{ github.sha }}", e2e_job)
        self.assertIn(
            "cache-from: type=registry,ref=ghcr.io/rknightion/synthkit:buildcache-linux-amd64",
            e2e_job,
        )
        self.assertIn("cache-from: type=gha,scope=e2e-receiver", e2e_job)

    def test_every_application_suite_gates_on_scope(self) -> None:
        mapping = {
            "go": "go",
            "go-cover": "go",
            "go-race": "go",
            "ui": "ui",
            "docker": "docker",
            "e2e": "e2e",
            "signal-fidelity": "signal_fidelity",
            "helm": "helm",
        }
        for job_id, flag in mapping.items():
            header = "\n".join(job_header(job_id))
            self.assertIn("needs: [changes, scope]", header, msg=job_id)
            self.assertIn(f"&& needs.scope.outputs.{flag} == 'true'", header, msg=job_id)


class ScopeClassifierExecutionTest(unittest.TestCase):
    def setUp(self) -> None:
        _CompareHandler.status_code = 200
        _CompareHandler.payload = b"{}"
        _CompareHandler.seen_paths = []
        _CompareHandler.seen_auth = []
        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), _CompareHandler)
        self.port = self.server.server_address[1]
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.script = extract_scope_script()

    def tearDown(self) -> None:
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)

    def run_scope(self, overrides: dict[str, str] | None = None) -> tuple[dict[str, str], str]:
        with tempfile.TemporaryDirectory() as tmp:
            output_file = Path(tmp) / "output"
            env = {
                "PATH": os.environ.get("PATH", ""),
                "GITHUB_OUTPUT": str(output_file),
                "GITHUB_API_URL": f"http://127.0.0.1:{self.port}",
                "GH_TOKEN": "test-token",
                "EVENT_NAME": "pull_request",
                "REPO": "rknightion/synthkit",
                "BASE_SHA": BASE_SHA,
                "HEAD_SHA": HEAD_SHA,
                "CHANGED_FILES": "1",
            }
            if overrides:
                env.update(overrides)
            proc = subprocess.run(
                [sys.executable, "-I", "-"],
                input=self.script,
                env=env,
                text=True,
                capture_output=True,
                check=False,
                timeout=15,
            )
            self.assertEqual(
                proc.returncode, 0, msg=f"stderr={proc.stderr!r}\nstdout={proc.stdout!r}"
            )
            outputs = parse_github_output(output_file)
            self.assertEqual(tuple(outputs.keys()), SUITES)
            return outputs, proc.stdout

    def set_files(self, files: list[Any], status: int = 200) -> None:
        _CompareHandler.status_code = status
        _CompareHandler.payload = json.dumps({"files": files}).encode("utf-8")

    def test_exact_path_classes(self) -> None:
        cases: list[tuple[str, frozenset[str]]] = [
            # Shared catch-all paths
            (".github/workflows/ci.yml", ALL),
            ("justfile", ALL),
            (".env.example", ALL),
            ("pyproject.toml", ALL),
            ("uv.lock", ALL),
            (".python-version", ALL),
            # Go modules
            ("go.mod", frozenset({"go", "docker", "e2e", "signal_fidelity"})),
            ("go.sum", frozenset({"go", "docker", "e2e", "signal_fidelity"})),
            # Control UI
            ("internal/control/ui/dist/index.html", frozenset({"go", "ui", "docker", "e2e"})),
            ("internal/control/ui/index.html", frozenset({"go", "ui", "docker", "e2e"})),
            ("internal/control/ui/src/App.tsx", frozenset({"ui", "docker", "e2e"})),
            # Go / catalog / blueprints
            (
                "internal/construct/k8scluster/conformance.go",
                frozenset({"go", "docker", "e2e", "signal_fidelity", "helm"}),
            ),
            ("internal/runner/runner.go", frozenset({"go", "docker", "e2e", "signal_fidelity"})),
            ("cmd/synthkit/main.go", frozenset({"go", "docker", "e2e", "signal_fidelity"})),
            ("dashboard/panels.go", frozenset({"go", "docker", "e2e", "signal_fidelity"})),
            ("blueprints/otlp-native.yaml", frozenset({"go", "docker", "e2e", "signal_fidelity"})),
            # Charts
            ("charts/synthkit/values.yaml", frozenset({"go", "helm", "helm_validate"})),
            # Reality corpus / signals / schema
            ("reality-corpus/k8s/sample.yaml", frozenset({"go", "signal_fidelity"})),
            ("signals/k8s.md", frozenset({"go"})),
            ("BLUEPRINT-SCHEMA.md", frozenset({"go"})),
            # E2E
            ("e2e/lab/validate.sh", frozenset({"go", "helm"})),
            ("e2e/receiver/receiver.go", frozenset({"go", "e2e", "helm"})),
            ("e2e/e2e_test.go", frozenset({"go", "e2e"})),
            ("e2e/fixtures/ai-factory-hgx.yaml", frozenset({"go", "e2e"})),
            (
                "e2e/acceptance/datadog-host-native-envelope-2026-09-09.json",
                frozenset({"go", "e2e"}),
            ),
            # Docker / Compose
            ("Dockerfile", frozenset({"docker", "e2e"})),
            (".dockerignore", frozenset({"docker", "e2e"})),
            ("Dockerfile.skcapture", frozenset({"docker"})),
            ("docker-compose.build.yml", frozenset({"docker"})),
            ("docker-compose.yml", frozenset({"go", "docker"})),
            ("scripts/synthkit-deploy.py", frozenset({"go", "docker"})),
            ("scripts/lib/private-paths.sh", frozenset({"go", "docker"})),
            # Go-only tooling and test-input files
            ("scripts/race_split.py", frozenset({"go"})),
            ("scripts/test_ci_scope.py", frozenset({"go"})),
            ("dashboards/internal/build_selfobs_dashboard.py", frozenset({"go"})),
            ("dashboards/showcase/coding/grot-coding.json", frozenset({"go"})),
            ("plugins/synthkit/README.md", frozenset({"go"})),
            (".golangci.yml", frozenset({"go"})),
            (".github/python/ruff.toml", frozenset({"go"})),
            (".github/workflows/chart-e2e.yml", frozenset({"go", "e2e"})),
            ("docs/blueprints.md", frozenset({"go"})),
            ("docs/fault-catalogue.md", frozenset({"go"})),
            ("examples/chat/backend-latency.chat.yaml", frozenset({"go"})),
            ("examples/chat/bindings.example.yaml", frozenset({"go"})),
            # Explicit non-app allowlist
            ("docs/getting-started.md", NONE),
            ("docs.toml", NONE),
            ("README.md", NONE),
            ("AGENTS.md", NONE),
            ("LICENSE", NONE),
            ("control-state.example.json", NONE),
            ("design/control-ui-v2/support.js", NONE),
            ("examples/chat/slack-app-manifest.yaml", NONE),
            ("deploy/skcapture/job.yaml", NONE),
            ("provisioning/provision.sh", NONE),
            ("quickstart/compose.yaml", NONE),
            (".agents/skills/repo-conventions/SKILL.md", NONE),
            (".claude/skills/repo-conventions", NONE),
            (".claude-plugin/marketplace.json", NONE),
            (".forgejo/workflows/ci.yml", NONE),
            (".grafana/Dockerfile", NONE),
            (".betterleaks.toml", NONE),
            (".gitignore", NONE),
            (".gitattributes", NONE),
            (".vended.json", NONE),
            (".worktreeinclude", NONE),
            ("orca.yaml", NONE),
            ("renovate.json", NONE),
            ("release-please-config.json", NONE),
            (".release-please-manifest.json", NONE),
            (".github/ISSUE_TEMPLATE/bug_report.yml", NONE),
            (".github/actionlint.yaml", NONE),
            (".github/docs-style.md", NONE),
            (".github/privacy/sweep", NONE),
            (".github/pull_request_template.md", NONE),
            (".github/tracker/id-map.json", NONE),
            (".github/workflows/codeql.yml", NONE),
            (".github/workflows/actionlint.yml", NONE),
        ]
        for path, want in cases:
            with self.subTest(path=path):
                self.set_files([{"filename": path, "status": "modified"}])
                got, _ = self.run_scope({"CHANGED_FILES": "1"})
                self.assertEqual(got, expected_map(want))
        self.assertIn(
            f"/repos/rknightion/synthkit/compare/{BASE_SHA}...{HEAD_SHA}",
            _CompareHandler.seen_paths,
        )
        self.assertEqual(_CompareHandler.seen_auth[-1], "Bearer test-token")

    def test_unions_multiple_files_and_rename_previous_filename(self) -> None:
        self.set_files(
            [
                {"filename": "docs/getting-started.md", "status": "modified"},
                {"filename": "charts/synthkit/values.yaml", "status": "modified"},
                {
                    "filename": "docs/moved.md",
                    "previous_filename": "internal/control/ui/dist/app.js",
                    "status": "renamed",
                },
            ]
        )
        got, _ = self.run_scope({"CHANGED_FILES": "3"})
        self.assertEqual(
            got,
            expected_map(frozenset({"go", "ui", "docker", "e2e", "helm", "helm_validate"})),
        )

    def test_every_tracked_file_matches_an_explicit_rule(self) -> None:
        module = load_scope_module()
        classify = module.classify_path
        tracked = subprocess.run(
            ["git", "ls-files"],
            cwd=ROOT,
            capture_output=True,
            text=True,
            check=True,
        ).stdout.splitlines()
        unmatched = [path for path in tracked if classify(path) is None]
        self.assertEqual(unmatched, [], msg=f"unclassified tracked files: {unmatched}")

    def test_fail_closed_conditions(self) -> None:
        self.set_files([{"filename": "docs/getting-started.md", "status": "modified"}])
        env_cases: list[tuple[str, dict[str, str]]] = [
            ("push event", {"EVENT_NAME": "push"}),
            ("workflow_dispatch event", {"EVENT_NAME": "workflow_dispatch"}),
            ("missing token", {"GH_TOKEN": ""}),
            ("invalid repo", {"REPO": "bad/repo/extra"}),
            ("short base sha", {"BASE_SHA": "a" * 39}),
            ("uppercase head sha", {"HEAD_SHA": "B" * 40}),
            ("non-numeric changed_files", {"CHANGED_FILES": "one"}),
            ("zero changed_files", {"CHANGED_FILES": "0"}),
            ("changed_files mismatch", {"CHANGED_FILES": "2"}),
            ("remote non-https api url", {"GITHUB_API_URL": "http://example.invalid"}),
        ]
        for label, overrides in env_cases:
            with self.subTest(case=label):
                got, log = self.run_scope(overrides)
                self.assertEqual(got, expected_map(ALL), msg=log)

        with self.subTest(case="300 changed files cap"):
            files = [{"filename": "docs/getting-started.md"} for _ in range(300)]
            self.set_files(files)
            got, log = self.run_scope({"CHANGED_FILES": "300"})
            self.assertEqual(got, expected_map(ALL), msg=log)

        with self.subTest(case="http 500"):
            self.set_files([{"filename": "docs/getting-started.md"}], status=500)
            got, log = self.run_scope()
            self.assertEqual(got, expected_map(ALL), msg=log)

        with self.subTest(case="invalid json"):
            _CompareHandler.status_code = 200
            _CompareHandler.payload = b"not-json"
            got, log = self.run_scope()
            self.assertEqual(got, expected_map(ALL), msg=log)

        with self.subTest(case="missing files array"):
            _CompareHandler.status_code = 200
            _CompareHandler.payload = json.dumps({"status": "ahead"}).encode("utf-8")
            got, log = self.run_scope()
            self.assertEqual(got, expected_map(ALL), msg=log)

        with self.subTest(case="empty files array"):
            self.set_files([])
            got, log = self.run_scope({"CHANGED_FILES": "1"})
            self.assertEqual(got, expected_map(ALL), msg=log)

        bad_entries: list[tuple[str, Any]] = [
            ("non-dict entry", "docs/getting-started.md"),
            ("empty filename", {"filename": ""}),
            ("empty previous_filename", {"filename": "docs/a.md", "previous_filename": ""}),
            ("non-string previous_filename", {"filename": "docs/a.md", "previous_filename": 123}),
            ("unknown filename", {"filename": "mystery.txt"}),
            (
                "unknown previous_filename",
                {"filename": "docs/a.md", "previous_filename": "mystery.txt"},
            ),
            ("nested workflow", {"filename": ".github/workflows/nested/foo.yml"}),
            ("yaml workflow", {"filename": ".github/workflows/foo.yaml"}),
            ("unknown github file", {"filename": ".github/unknown.yml"}),
            ("traversal path", {"filename": "docs/../cmd/main.go"}),
            ("leading slash", {"filename": "/docs/a.md"}),
            ("double slash", {"filename": "docs//a.md"}),
            ("backslash path", {"filename": r"docs\a.md"}),
            ("dot segment", {"filename": "docs/./a.md"}),
            ("nul byte", {"filename": "docs/\x00a.md"}),
        ]
        for label, entry in bad_entries:
            with self.subTest(case=label):
                self.set_files([entry])
                got, log = self.run_scope({"CHANGED_FILES": "1"})
                self.assertEqual(got, expected_map(ALL), msg=log)


class CISuccessGateTest(unittest.TestCase):
    def setUp(self) -> None:
        self.script = extract_ci_success_gate_script()

    def run_gate(self, overrides: dict[str, str] | None = None) -> subprocess.CompletedProcess[str]:
        env = {
            "PATH": os.environ.get("PATH", ""),
            "EVENT": "pull_request",
            "TESTED": "false",
            "COVERAGE": "skipped",
            "CHANGES": "success",
            "APP": "true",
            "SCOPE_RESULT": "success",
            "SCOPE_GO": "false",
            "SCOPE_UI": "false",
            "SCOPE_DOCKER": "false",
            "SCOPE_E2E": "false",
            "SCOPE_SIGNAL_FIDELITY": "false",
            "SCOPE_HELM": "false",
            "SCOPE_HELM_VALIDATE": "false",
            "GO_RESULT": "skipped",
            "GO_COVER_RESULT": "skipped",
            "GO_RACE_RESULT": "skipped",
            "UI_RESULT": "skipped",
            "DOCKER_RESULT": "skipped",
            "E2E_RESULT": "skipped",
            "SIGNAL_FIDELITY_RESULT": "skipped",
            "HELM_RESULT": "skipped",
            "HELM_VALIDATE_RESULT": "skipped",
            "HELM_VALIDATE_HA_RESULT": "skipped",
        }
        if overrides:
            env.update(overrides)
        return subprocess.run(
            ["bash", "-euo", "pipefail", "-c", self.script],
            env=env,
            text=True,
            capture_output=True,
            check=False,
            timeout=10,
        )

    def test_accepts_and_rejects_expected_verdicts(self) -> None:
        cases: list[tuple[str, dict[str, str], int]] = [
            ("pr non-app allowlist all skipped", {}, 0),
            (
                "pr ui-only passes",
                {"SCOPE_UI": "true", "UI_RESULT": "success"},
                0,
            ),
            (
                "pr app false skips scope",
                {
                    "APP": "false",
                    "SCOPE_RESULT": "skipped",
                    "SCOPE_GO": "",
                    "SCOPE_UI": "",
                },
                0,
            ),
            (
                "push tested_tree skips suites and scope",
                {
                    "EVENT": "push",
                    "TESTED": "true",
                    "SCOPE_RESULT": "skipped",
                    "SCOPE_GO": "",
                },
                0,
            ),
            (
                "push must_run requires all suites and coverage",
                {
                    "EVENT": "push",
                    "COVERAGE": "success",
                    "SCOPE_GO": "true",
                    "SCOPE_UI": "true",
                    "SCOPE_DOCKER": "true",
                    "SCOPE_E2E": "true",
                    "SCOPE_SIGNAL_FIDELITY": "true",
                    "SCOPE_HELM": "true",
                    "SCOPE_HELM_VALIDATE": "true",
                    "GO_RESULT": "success",
                    "GO_COVER_RESULT": "success",
                    "GO_RACE_RESULT": "success",
                    "UI_RESULT": "success",
                    "DOCKER_RESULT": "success",
                    "E2E_RESULT": "success",
                    "SIGNAL_FIDELITY_RESULT": "success",
                    "HELM_RESULT": "success",
                    "HELM_VALIDATE_RESULT": "success",
                    "HELM_VALIDATE_HA_RESULT": "success",
                },
                0,
            ),
            ("changes failure rejected", {"CHANGES": "failure"}, 1),
            ("tested_tree missing rejected", {"TESTED": ""}, 1),
            ("pr scope skipped rejected", {"SCOPE_RESULT": "skipped"}, 1),
            ("pr scope failure rejected", {"SCOPE_RESULT": "failure"}, 1),
            ("pr invalid scope flag rejected", {"SCOPE_GO": "yes"}, 1),
            ("pr empty scope flag rejected", {"SCOPE_HELM": ""}, 1),
            ("pr go true but go skipped rejected", {"SCOPE_GO": "true"}, 1),
            (
                "pr go true but go-cover skipped rejected",
                {"SCOPE_GO": "true", "GO_RESULT": "success", "GO_RACE_RESULT": "success"},
                1,
            ),
            (
                "pr go true but go-race skipped rejected",
                {"SCOPE_GO": "true", "GO_RESULT": "success", "GO_COVER_RESULT": "success"},
                1,
            ),
            (
                "pr helm_validate true but ha skipped rejected",
                {"SCOPE_HELM_VALIDATE": "true", "HELM_VALIDATE_RESULT": "success"},
                1,
            ),
            (
                "pr ui true and failed rejected",
                {"SCOPE_UI": "true", "UI_RESULT": "failure"},
                1,
            ),
            (
                "push scope skipped rejected",
                {
                    "EVENT": "push",
                    "SCOPE_RESULT": "skipped",
                    "COVERAGE": "success",
                    "GO_RESULT": "success",
                    "GO_COVER_RESULT": "success",
                    "GO_RACE_RESULT": "success",
                    "UI_RESULT": "success",
                    "DOCKER_RESULT": "success",
                    "E2E_RESULT": "success",
                    "SIGNAL_FIDELITY_RESULT": "success",
                    "HELM_RESULT": "success",
                    "HELM_VALIDATE_RESULT": "success",
                    "HELM_VALIDATE_HA_RESULT": "success",
                },
                1,
            ),
            (
                "push missing coverage rejected",
                {
                    "EVENT": "push",
                    "COVERAGE": "skipped",
                    "SCOPE_GO": "true",
                    "SCOPE_UI": "true",
                    "SCOPE_DOCKER": "true",
                    "SCOPE_E2E": "true",
                    "SCOPE_SIGNAL_FIDELITY": "true",
                    "SCOPE_HELM": "true",
                    "SCOPE_HELM_VALIDATE": "true",
                    "GO_RESULT": "success",
                    "GO_COVER_RESULT": "success",
                    "GO_RACE_RESULT": "success",
                    "UI_RESULT": "success",
                    "DOCKER_RESULT": "success",
                    "E2E_RESULT": "success",
                    "SIGNAL_FIDELITY_RESULT": "success",
                    "HELM_RESULT": "success",
                    "HELM_VALIDATE_RESULT": "success",
                    "HELM_VALIDATE_HA_RESULT": "success",
                },
                1,
            ),
            (
                "push missing go-cover rejected",
                {
                    "EVENT": "push",
                    "COVERAGE": "success",
                    "SCOPE_GO": "true",
                    "SCOPE_UI": "true",
                    "SCOPE_DOCKER": "true",
                    "SCOPE_E2E": "true",
                    "SCOPE_SIGNAL_FIDELITY": "true",
                    "SCOPE_HELM": "true",
                    "SCOPE_HELM_VALIDATE": "true",
                    "GO_RESULT": "success",
                    "GO_COVER_RESULT": "skipped",
                    "GO_RACE_RESULT": "success",
                    "UI_RESULT": "success",
                    "DOCKER_RESULT": "success",
                    "E2E_RESULT": "success",
                    "SIGNAL_FIDELITY_RESULT": "success",
                    "HELM_RESULT": "success",
                    "HELM_VALIDATE_RESULT": "success",
                    "HELM_VALIDATE_HA_RESULT": "success",
                },
                1,
            ),
            (
                "push ignores false scope flag and rejects skipped suite",
                {
                    "EVENT": "push",
                    "COVERAGE": "success",
                    "SCOPE_GO": "true",
                    "SCOPE_UI": "false",
                    "SCOPE_DOCKER": "true",
                    "SCOPE_E2E": "true",
                    "SCOPE_SIGNAL_FIDELITY": "true",
                    "SCOPE_HELM": "true",
                    "SCOPE_HELM_VALIDATE": "true",
                    "GO_RESULT": "success",
                    "GO_COVER_RESULT": "success",
                    "GO_RACE_RESULT": "success",
                    "UI_RESULT": "skipped",
                    "DOCKER_RESULT": "success",
                    "E2E_RESULT": "success",
                    "SIGNAL_FIDELITY_RESULT": "success",
                    "HELM_RESULT": "success",
                    "HELM_VALIDATE_RESULT": "success",
                    "HELM_VALIDATE_HA_RESULT": "success",
                },
                1,
            ),
        ]
        for label, overrides, want_rc in cases:
            with self.subTest(case=label):
                proc = self.run_gate(overrides)
                self.assertEqual(
                    proc.returncode,
                    want_rc,
                    msg=f"stdout={proc.stdout!r}\nstderr={proc.stderr!r}",
                )


if __name__ == "__main__":
    unittest.main()
