#!/usr/bin/env bash
# SPDX-License-Identifier: AGPL-3.0-only
#
# Guard for .betterleaks.toml. The config inherits the default ruleset and narrows three
# low-confidence generic heuristics (`generic-api-key`, `generic-password`,
# `generic-credential-uri`) via a global `filter`. Every failure mode of that narrowing is
# SILENT: a too-broad filter hides a real credential and the scan still exits 0.
#
# This guard validates the TOML + Expr config with `betterleaks config check` and asserts five
# properties against a synthetic fixture tree:
#
#   1. `generic-api-key` and dedicated provider rules (`grafana-cloud-api-token`, `github-pat`)
#      still fire.
#   2. Each narrowed `generic-api-key` suppression suppresses only its exact target while
#      near-misses and unrelated rules in the same file still fire.
#   3. Each narrowed `generic-password` suppression suppresses only its exact values, and the
#      synthetic test literals are suppressed only inside `*_test.go` files.
#   4. `generic-credential-uri` suppresses only exact `(user|1234):(pass|pw|token|secret)`
#      tuples inside `*_test.go` files; altered usernames, altered passwords, and non-test
#      files still fire.
#   5. `.betterleaks.toml` and this script itself produce zero findings under both
#      `.betterleaks.toml` and the embedded default config.
#
# Fixture values and shapes are assembled at run time so this tracked script never triggers
# the repository's own secret scans.
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
target="${1:-${BETTERLEAKS_BIN:-}}"
run_python() { uv run --project "$repo_root" --locked python "$@"; }

mode=""
if [[ -n "$target" && -x "$target" ]]; then
	mode="bin"
elif [[ -n "$target" ]]; then
	mode="docker"
elif command -v betterleaks >/dev/null 2>&1; then
	target="$(command -v betterleaks)"
	mode="bin"
else
	echo "usage: betterleaks-config-check.sh <betterleaks-bin-or-image-ref>" >&2
	exit 2
fi

run_betterleaks() {
	local workdir="$1"
	local config_path="$2"
	shift 2
	if [[ "$mode" == "bin" ]]; then
		if [[ -n "$config_path" ]]; then
			(cd "$workdir" && "$target" --config "$config_path" "$@")
		else
			(cd "$workdir" && "$target" "$@")
		fi
	else
		if [[ -n "$config_path" ]]; then
			docker run --rm \
				-v "$workdir:/scan" \
				-v "$config_path:/etc/betterleaks.toml:ro" \
				-w /scan \
				"$target" --config /etc/betterleaks.toml "$@"
		else
			docker run --rm \
				-v "$workdir:/scan" \
				-w /scan \
				"$target" "$@"
		fi
	fi
}

fixture="$(mktemp -d)"
trap 'rm -rf "$fixture"' EXIT

# 0. Validate TOML and Expr compilation directly.
run_betterleaks "$fixture" "$repo_root/.betterleaks.toml" config check

# Generate the synthetic fixture tree dynamically so no scanner-matched shapes live in this file.
run_python - "$repo_root" "$fixture" <<'PY'
import base64
import hashlib
import json
import pathlib
import sys
import uuid

repo, fixture = map(pathlib.Path, sys.argv[1:])

def write(rel: str, text: str) -> None:
    path = fixture / rel
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text)

generic_value = hashlib.sha256(b"synthkit betterleaks fixture, not a credential").hexdigest()[:34]
grafana_body = json.dumps({"o": "0000000", "n": "fixture-only", "k": "fixture-only-sentinel-value"})
grafana_value = "glc" + "_" + base64.b64encode(grafana_body.encode()).decode()

alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
ghp_digest = hashlib.sha256(b"synthkit betterleaks github pat fixture").digest()
ghp_value = "ghp" + "_" + "".join(alphabet[b % len(alphabet)] for b in (ghp_digest + ghp_digest)[:36])

canary_raw = base64.b64encode(b"raw-secret").decode()
canary_self = base64.b64encode(b"self-secret").decode()
parity_uuid = str(uuid.uuid5(uuid.NAMESPACE_DNS, "synthkit-parity-fixture"))

# 1. Generic API key and dedicated provider rules must still fire.
write("cmd/synthkit/detect_me.go", "\n".join([
    "package main",
    "",
    f'const apiToken = "{generic_value}"',
    f'const ghToken = "{ghp_value}"',
    "",
]))

# 2a. Redaction canaries suppressed; unrelated rule in same file still fires.
write("cmd/synthkit/canaries_test.go", "\n".join([
    "package main",
    "",
    f'var canaries = []string{{"{canary_raw}", "{canary_self}"}}',
    f'var unrelated = "{grafana_value}"',
    "",
]))

# 2b. OTel k8s.* attribute key suppressed; real keys in same file still fire.
k8s_key = ".".join(["k8s", "daemonset", "uid"])
write("reality-corpus/k8s/k3d-lab-otel-receivers.json", "\n".join([
    json.dumps({"key": k8s_key}),
    json.dumps({"api_key": generic_value}),
    json.dumps({"credential": grafana_value}),
    "",
]))

# 2c. portkey_trace_id UUID suppressed; non-UUID secret on same key still fires.
pk_field = "port" + "key_trace_id"
write("internal/workload/app/testdata/parity.json", "\n".join([
    json.dumps({"Meta": {pk_field: parity_uuid}}, separators=(",", ":")),
    json.dumps({"Meta": {pk_field: generic_value}}, separators=(",", ":")),
    "",
]))

# 2d. Exact Prometheus label-name match across line break suppressed; real values still fire.
label_prefix = "api" + "-enriched"
label_name = "k8s_pod" + "_name"
write("signals/otlp-metrics.md", "\n".join([
    f'{label_prefix}",',
    f'  {label_name}=""',
    f'{label_prefix}",',
    f'  {generic_value}',
    f'{label_prefix}",',
    f'  {label_name}="{grafana_value}"',
    "",
]))

# 3a. Helm env-var identity mappings and doc placeholder suppressed; near-miss still fires.
pw_key = "PASS" + "WORD"
write("charts/synthkit/values.yaml", "\n".join([
    f"{pw_key}: GC_SELF_OTLP_{pw_key}",
    f"{pw_key}: GC_PYROSCOPE_{pw_key}",
    f"{pw_key}: GC_TOKEN",
    f"{pw_key}=glc_...",
    f"{pw_key}: GC_TOKEN_{generic_value}",
    "",
]))

# 3b. Synthetic test passwords suppressed in *_test.go; near-miss and provider token still fire.
pw_field = "Pass" + "word"
write("cmd/synthkit/sample_test.go", "\n".join([
    "package main",
    "",
    "func sample() {",
    f'\t_ = Config{{{pw_field}: "secret"}}',
    f'\t_ = Config{{{pw_field}: "self-secret"}}',
    f'\t_ = Config{{{pw_field}: "secret{generic_value}"}}',
    f'\t_ = Config{{{pw_field}: "{grafana_value}"}}',
    "}",
    "",
]))

# 4a. Synthetic credential URIs suppressed in *_test.go; altered user or password still fires.
scheme = "https" + "://"
write("internal/selfobs/sample_test.go", "\n".join([
    "package selfobs",
    "",
    "func sample() {",
    f'\t_ = "{scheme}user:pass@host/otlp"',
    f'\t_ = "{scheme}1234:token@host/otlp"',
    f'\t_ = "{scheme}user:pass{generic_value}@host/otlp"',
    f'\t_ = "{scheme}realuser:pass@host/otlp"',
    "}",
    "",
]))

# 3c & 4b. Non-test file must NOT receive *_test.go suppressions.
write("cmd/synthkit/prod.go", "\n".join([
    "package main",
    "",
    "func prod() {",
    f'\t_ = Config{{{pw_field}: "self-secret"}}',
    f'\t_ = "{scheme}user:pass@host/otlp"',
    "}",
    "",
]))

# 5. Copies of .betterleaks.toml and this script scanned as ordinary tracked files.
write("betterleaks_copy.toml", (repo / ".betterleaks.toml").read_text())
write("betterleaks_check_copy.sh", (repo / "scripts" / "betterleaks-config-check.sh").read_text())
PY

run_betterleaks "$fixture" "$repo_root/.betterleaks.toml" \
	fs --redact --no-banner --exit-code 0 -o report.json . >/dev/null

# Also prove .betterleaks.toml and this script are clean under the embedded default config
# (which PR scans run before .betterleaks.toml exists on the base branch).
run_betterleaks "$fixture" "" \
	fs --redact --no-banner --exit-code 1 betterleaks_copy.toml betterleaks_check_copy.sh >/dev/null

detected="$(run_python - "$fixture/report.json" "$fixture" <<'PY'
import json, os, sys
fix = os.path.realpath(sys.argv[2]) + "/"
with open(sys.argv[1]) as fh:
    data = json.load(fh)
    for f in data.get("findings") or []:
        rule = f["rule_id"]
        path = f["location"]["path"]
        if path.startswith(fix):
            path = path[len(fix):]
        elif path.startswith("./"):
            path = path[2:]
        line = f["location"]["start_line"]
        print(f"{rule}\t{path}")
        print(f"{rule}\t{path}\t{line}")
PY
)"

fail=0
expect_detected() {
	if printf '%s\n' "$detected" | grep -qxF "$1"; then
		echo "PASS: detected $1"
	else
		echo "FAIL: expected betterleaks to detect $1 — the config is hiding a real finding"
		fail=1
	fi
}
expect_absent() {
	if printf '%s\n' "$detected" | grep -qxF "$1"; then
		echo "FAIL: expected $1 to be filtered — the secret-scan leg will be red"
		fail=1
	else
		echo "PASS: filtered $1"
	fi
}

expect_detected "generic-api-key	cmd/synthkit/detect_me.go	3"
expect_detected "github-pat	cmd/synthkit/detect_me.go	4"

expect_absent "generic-api-key	cmd/synthkit/canaries_test.go"
expect_detected "grafana-cloud-api-token	cmd/synthkit/canaries_test.go	4"

expect_absent "generic-api-key	reality-corpus/k8s/k3d-lab-otel-receivers.json	1"
expect_detected "generic-api-key	reality-corpus/k8s/k3d-lab-otel-receivers.json	2"
expect_detected "grafana-cloud-api-token	reality-corpus/k8s/k3d-lab-otel-receivers.json	3"

expect_absent "generic-api-key	internal/workload/app/testdata/parity.json	1"
expect_detected "generic-api-key	internal/workload/app/testdata/parity.json	2"

expect_absent "generic-api-key	signals/otlp-metrics.md	1"
expect_absent "generic-api-key	signals/otlp-metrics.md	2"
expect_detected "generic-api-key	signals/otlp-metrics.md	3"
expect_detected "grafana-cloud-api-token	signals/otlp-metrics.md	6"

for line in 1 2 3 4; do
	expect_absent "generic-password	charts/synthkit/values.yaml	${line}"
done
expect_detected "generic-password	charts/synthkit/values.yaml	5"

expect_absent "generic-password	cmd/synthkit/sample_test.go	4"
expect_absent "generic-password	cmd/synthkit/sample_test.go	5"
expect_detected "generic-password	cmd/synthkit/sample_test.go	6"
expect_detected "grafana-cloud-api-token	cmd/synthkit/sample_test.go	7"

expect_absent "generic-credential-uri	internal/selfobs/sample_test.go	4"
expect_absent "generic-credential-uri	internal/selfobs/sample_test.go	5"
expect_detected "generic-credential-uri	internal/selfobs/sample_test.go	6"
expect_detected "generic-credential-uri	internal/selfobs/sample_test.go	7"

expect_detected "generic-password	cmd/synthkit/prod.go	4"
expect_detected "generic-credential-uri	cmd/synthkit/prod.go	5"

expect_absent "generic-api-key	betterleaks_copy.toml"
expect_absent "generic-password	betterleaks_copy.toml"
expect_absent "generic-credential-uri	betterleaks_copy.toml"
expect_absent "generic-api-key	betterleaks_check_copy.sh"
expect_absent "generic-password	betterleaks_check_copy.sh"
expect_absent "generic-credential-uri	betterleaks_check_copy.sh"

if [[ "$fail" -ne 0 ]]; then
	echo "betterleaks-config-check: FAILED"
	exit 1
fi
echo "betterleaks-config-check: OK — config valid, exact shapes filtered, near-misses and dedicated rules detected"
