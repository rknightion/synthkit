#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""Race tier with an isolated invocation for timing-sensitive tests (SKT-0162).

The names in race-isolated.txt are skipped by the parallel race sweep and run once,
afterwards, one package per `go test -race` invocation. `check` proves that split
selects every test exactly once, and that every test whose own body calls the
deadline-margin probe is isolated. Modes:

  run --exclude RE   sweep every package not matching RE, then the isolated invocations (with -v)
  show --exclude RE  print those commands without running them
                     Both take --shard K --shards N to run one balanced slice (every package and
                     isolated invocation lands in exactly one slice), and run takes
                     --coverprofile FILE to write a merged atomic coverage profile of what it ran.
  norace             run the tests behind //go:build !race (the race tier cannot compile them) without -race
  check              prove the split, and that `just race` calls this script and no !race test drops out
"""
import argparse
import os
import re
import subprocess
import sys
import tempfile
from pathlib import Path

import covermerge

ROOT = Path(__file__).resolve().parent.parent
CONFIG = Path(__file__).with_name("race-isolated.txt")
WEIGHTS = Path(__file__).with_name("race-weights.txt")
DEFAULT_WEIGHT = 5
TEST_NAME = re.compile(r"^Test[A-Za-z0-9_]+$")
TEST_DEF = re.compile(r"^func (Test[A-Za-z0-9_]+)\(", re.MULTILINE)
FUNC_START = re.compile(r"^func ", re.MULTILINE)
# A test whose own body calls this probes its caller budgets (internal/agento11yprovision/
# lifecycle_test.go). Only the isolated -v invocation puts those margins in the hosted log, so
# such a test must be isolated. Helpers that call it (the fixture apply) are not tests and
# also log for sweep tests that call them, visible only when one fails; that is deliberate.
MARGIN_PROBE = re.compile(r"\bdeadlineMargin\(")
PRUNE = {".git", "node_modules", "codex", "vendor", "dist"}


def load_config(path=CONFIG):
    """Return {package directory: [test names]} in file order."""
    config = {}
    seen = set()
    for number, raw in enumerate(path.read_text().splitlines(), 1):
        line = raw.split("#", 1)[0].strip()
        if not line:
            continue
        fields = line.split()
        if len(fields) != 2 or not TEST_NAME.match(fields[1]):
            raise SystemExit(f"{path}:{number}: want '<package dir> <TestName>', got {raw!r}")
        package, name = fields
        if name in seen:
            raise SystemExit(f"{path}:{number}: {name} is listed twice")
        if not any((ROOT / package).glob("*_test.go")):
            raise SystemExit(f"{path}:{number}: {package} has no test files")
        seen.add(name)
        config.setdefault(package, []).append(name)
    return config


def anchored(names):
    return "^(" + "|".join(names) + ")$"


def sweep_command(config, packages):
    names = [n for ns in config.values() for n in ns]
    command = ["go", "test", "-race"]
    if names:
        command += ["-skip", anchored(names)]
    return command + packages


def isolated_commands(config):
    # -v prints each isolated test's duration in the hosted log; the sweep stays quiet.
    return [["go", "test", "-race", "-v", "-run", anchored(names), "./" + package] for package, names in config.items()]


NO_RACE_BUILD = re.compile(r"^//go:build\b.*!race\b", re.MULTILINE)


def norace_tests():
    """{package dir: [Test names]} for every test file whose //go:build line excludes the race detector.

    -race never compiles these files, so the race tier cannot run them; `just cover-integration`
    runs them without -race (`norace` mode) and the check proves none is dropped.
    """
    found = {}
    for directory, subdirs, files in os.walk(ROOT):
        subdirs[:] = [d for d in subdirs if d not in PRUNE]
        for file in sorted(files):
            if not file.endswith("_test.go"):
                continue
            text = (Path(directory) / file).read_text(errors="replace")
            if NO_RACE_BUILD.search(text.split("\npackage ", 1)[0]):
                names = TEST_DEF.findall(text)
                if names:
                    found.setdefault(os.path.relpath(directory, ROOT), []).extend(names)
    return found


def norace_commands(tests, coverprofile=None):
    commands = []
    for number, (package, names) in enumerate(sorted(tests.items())):
        command = ["go", "test", "-run", anchored(sorted(names)), "./" + package]
        if coverprofile:
            command[2:2] = ["-covermode=atomic", "-coverprofile", f"{coverprofile}.{number}"]
        commands.append(command)
    return commands


def norace(args):
    """Run the tests that -race cannot compile, once, without -race; merge their profiles into --coverprofile."""
    tests = norace_tests()
    if not tests:
        print("race-split: no !race tests")
        return 0
    commands = norace_commands(tests, args.coverprofile)
    status = 0
    for command in commands:
        print("+ " + " ".join(command[:5]) + " ...", flush=True)
        status = status or subprocess.run(command, cwd=ROOT, check=False).returncode
    if args.coverprofile:
        parts = [f"{args.coverprofile}.{n}" for n in range(len(commands))]
        written = [p for p in parts if os.path.exists(p)]
        if written:
            covermerge.write_merged(args.coverprofile, written)
        for part in written:
            os.remove(part)
    return status


def module_packages(exclude):
    out = subprocess.run(["go", "list", "./..."], cwd=ROOT, check=True, capture_output=True, text=True).stdout.split()
    return [p for p in out if not re.search(exclude, p)]


def load_weights(path=WEIGHTS):
    """Return ({package: seconds}, {package: isolated seconds}); '#' starts a comment."""
    sweep, isolated = {}, {}
    for number, raw in enumerate(path.read_text().splitlines(), 1):
        line = raw.split("#", 1)[0].strip()
        if not line:
            continue
        fields = line.split()
        if len(fields) not in (2, 3) or not fields[1].isdigit() or (len(fields) == 3 and fields[2] != "isolated"):
            raise SystemExit(f"{path}:{number}: want '<package dir> <seconds> [isolated]', got {raw!r}")
        (isolated if len(fields) == 3 else sweep)[fields[0]] = int(fields[1])
    return sweep, isolated


def plan(config, packages, shards, weights=None):
    """Split the work into shards: a list of (sweep packages, isolated package dirs).

    Longest-processing-time-first over the sweep packages and the isolated invocations, so the
    split is deterministic and balanced by the recorded weights. Every package and every isolated
    package directory lands in exactly one shard.
    """
    sweep_w, isolated_w = weights if weights is not None else load_weights()
    prefix = module_prefix(packages)
    items = []
    for package in packages:
        items.append((sweep_w.get(package[len(prefix):], DEFAULT_WEIGHT), "sweep", package))
    for package in config:
        items.append((isolated_w.get(package, DEFAULT_WEIGHT), "isolated", package))
    load = [0] * shards
    slices = [([], []) for _ in range(shards)]
    for weight, kind, name in sorted(items, key=lambda i: (-i[0], i[1], i[2])):
        target = min(range(shards), key=lambda s: (load[s], s))
        load[target] += weight
        slices[target][0 if kind == "sweep" else 1].append(name)
    return slices


def module_prefix(packages):
    """The module path plus slash, taken from the shortest import path (the root package or its parent)."""
    if not packages:
        return ""
    module = subprocess.run(["go", "list", "-m"], cwd=ROOT, check=True, capture_output=True, text=True).stdout.strip()
    return module + "/"


def build_commands(config, packages, shard, shards):
    """Commands this shard runs: its sweep (if any packages) then its isolated invocations."""
    sweep_packages, isolated_packages = plan(config, packages, shards)[shard - 1]
    commands = []
    if sweep_packages:
        commands.append(sweep_command(config, sorted(sweep_packages)))
    commands += isolated_commands({p: config[p] for p in config if p in isolated_packages})
    return commands


def with_coverprofile(command, path):
    # -coverprofile defaults to -covermode=atomic under -race; say so to keep the profile mode explicit.
    return command[:2] + ["-covermode=atomic", "-coverprofile", str(path)] + command[2:]


def run(args):
    config = load_config()
    if not 1 <= args.shard <= args.shards:
        raise SystemExit(f"--shard {args.shard} is outside 1..{args.shards}")
    commands = build_commands(config, module_packages(args.exclude), args.shard, args.shards)
    if args.mode == "show":
        for command in commands:
            print(" ".join(command))
        return 0
    parts = tempfile.TemporaryDirectory(prefix="race-cover-") if args.coverprofile else None
    profiles = []
    if parts:
        for number, command in enumerate(commands):
            profiles.append(Path(parts.name) / f"part{number}.out")
            commands[number] = with_coverprofile(command, profiles[-1])
    status = 0
    for command in commands:
        print("+ " + " ".join(command[:6]) + (" ..." if len(command) > 6 else ""), flush=True)
        code = subprocess.run(command, cwd=ROOT, check=False).returncode
        if code < 0:  # killed by a signal (an OOM kill): never let it read as success
            code = 128 - code
        status = status or code
    if parts:
        # A failed run can leave a partial or missing profile; the status already says it failed.
        written = [p for p in profiles if p.exists()]
        if written:
            covermerge.write_merged(args.coverprofile, [str(p) for p in written])
        elif not status:
            raise SystemExit("race-split: no coverage profile was written")
        parts.cleanup()
    return status


def selected(names, run_pattern=None, skip_pattern=None):
    """Apply go test's -run and -skip to top-level names (patterns are unanchored searches)."""
    return {
        n for n in names
        if (run_pattern is None or re.search(run_pattern, n)) and (skip_pattern is None or not re.search(skip_pattern, n))
    }


def listed(package):
    # `go test -list` ignores -run and -skip, so it supplies the universe and the selection
    # is applied with the same patterns the recipe passes. Names are plain anchored
    # alternations, where Go (RE2) and Python regex semantics agree.
    out = subprocess.run(["go", "test", "-list", ".*", "./" + package], cwd=ROOT, capture_output=True, text=True, check=False)
    if out.returncode != 0:
        raise SystemExit(f"go test -list ./{package} failed:\n{out.stdout}{out.stderr}")
    return [line for line in out.stdout.splitlines() if re.match(r"^(Test|Benchmark|Example|Fuzz)\w*$", line)]


def definitions(names):
    """Directories defining each top-level Test name, over every test file in the module."""
    found = {n: set() for n in names}
    for directory, subdirs, files in os.walk(ROOT):
        subdirs[:] = [d for d in subdirs if d not in PRUNE]
        for file in files:
            if file.endswith("_test.go"):
                for name in TEST_DEF.findall((Path(directory) / file).read_text(errors="replace")):
                    if name in found:
                        found[name].add(os.path.relpath(directory, ROOT))
    return found


def margin_tests():
    """(directory, Test name) for every top-level test whose own body calls the margin probe."""
    found = []
    for directory, subdirs, files in os.walk(ROOT):
        subdirs[:] = [d for d in subdirs if d not in PRUNE]
        for file in sorted(files):
            if not file.endswith("_test.go"):
                continue
            text = (Path(directory) / file).read_text(errors="replace")
            starts = [m.start() for m in FUNC_START.finditer(text)] + [len(text)]
            for begin, end in zip(starts, starts[1:]):
                name = TEST_DEF.match(text, begin)
                if name and MARGIN_PROBE.search(text, begin, end):
                    found.append((os.path.relpath(directory, ROOT), name.group(1)))
    return found


def check(_args):
    config = load_config()
    problems = []

    # Tests behind //go:build !race never compile under -race, so the sweep cannot run them. They must
    # run without -race in CI: the cover-integration recipe delegates to `norace`, the go job runs that
    # recipe, and every such test must be listed and selected by the command `norace` builds.
    tests = norace_tests()
    if tests:
        recipe_text = subprocess.run(["just", "--show", "cover-integration"], cwd=ROOT, capture_output=True, text=True, check=False).stdout
        if "scripts/race_split.py norace" not in recipe_text:
            problems.append("the cover-integration recipe does not call scripts/race_split.py norace, so !race tests never run in CI")
        job = re.search(r"^  go:\n(.*?)(?=^  [a-z][a-z0-9-]*:\n)", (ROOT / ".github/workflows/ci.yml").read_text(), re.MULTILINE | re.DOTALL)
        if not job or not re.search(r"^\s*- run: just cover-integration\s*$", job.group(1), re.MULTILINE):
            problems.append("the ci.yml go job does not run `just cover-integration`, so !race tests never run in CI")
        for package, names in tests.items():
            universe = listed(package)
            command = norace_commands({package: names})[0]
            chosen = selected(universe, run_pattern=command[command.index("-run") + 1])
            missing = sorted(set(names) - set(universe))
            if missing:
                problems.append(f"{package}: !race tests that a plain go test does not list: {missing}")
            if not set(names) <= chosen:
                problems.append(f"{package}: the norace command skips {sorted(set(names) - chosen)}")

    recipe = subprocess.run(["just", "--show", "race"], cwd=ROOT, capture_output=True, text=True, check=False)
    if recipe.returncode != 0:
        problems.append(f"just --show race failed: {recipe.stderr.strip()}")
    else:
        if "scripts/race_split.py run" not in recipe.stdout:
            problems.append("the race recipe does not call scripts/race_split.py run, so nothing is split")
        if "/internal/integration$" not in recipe.stdout:
            problems.append("the race recipe no longer excludes /internal/integration")
        if re.search(r"^\s*go test", recipe.stdout, re.MULTILINE):
            problems.append("the race recipe runs go test itself instead of delegating to the split")

    cover_recipe = subprocess.run(["just", "--show", "race-cover"], cwd=ROOT, capture_output=True, text=True, check=False)
    if cover_recipe.returncode != 0:
        problems.append(f"just --show race-cover failed: {cover_recipe.stderr.strip()}")
    else:
        if "scripts/race_split.py run" not in cover_recipe.stdout or "--coverprofile" not in cover_recipe.stdout:
            problems.append("the race-cover recipe does not call scripts/race_split.py run --coverprofile")
        if "/internal/integration$" not in cover_recipe.stdout:
            problems.append("the race-cover recipe no longer excludes /internal/integration")
        if re.search(r"^\s*go test", cover_recipe.stdout, re.MULTILINE):
            problems.append("the race-cover recipe runs go test itself instead of delegating to the split")

    # CI runs the race tier with coverage through `just race-cover`, sharded: the shard matrix must
    # cover 1..N exactly, because a missing shard silently drops its packages from the race tier.
    workflow = (ROOT / ".github/workflows/ci.yml").read_text()
    runs = re.findall(r"^\s*- run: just race-cover (\$\{\{ [^}]+\}\}) (\$\{\{ [^}]+\}\})\s*$", workflow, re.MULTILINE)
    if len(runs) != 1:
        problems.append(".github/workflows/ci.yml must run the race tier once, through `just race-cover <shard> <shards>` (positional: just reads `shard=1` after a recipe name as the value of the first parameter)")
    else:
        matrix = re.search(r"^\s*shard: \[([0-9, ]+)\]\s*$", workflow, re.MULTILINE)
        shards = sorted(int(s) for s in matrix.group(1).split(",")) if matrix else []
        total = re.search(r"^\s*SHARDS: '?(\d+)'?\s*$", workflow, re.MULTILINE)
        if not matrix or not total or shards != list(range(1, int(total.group(1)) + 1)):
            problems.append("the ci.yml race-cover shard matrix is not exactly 1..SHARDS")
        if (runs[0][0], runs[0][1]) != ("${{ matrix.shard }}", "${{ env.SHARDS }}"):
            problems.append("ci.yml race-cover must pass ${{ matrix.shard }} ${{ env.SHARDS }} positionally")

    # Every shard count from 1 to 6 must place every package and every isolated package exactly once.
    packages = module_packages("/internal/integration$")
    for shards in range(1, 7):
        slices = plan(config, packages, shards)
        swept = sorted(p for s, _ in slices for p in s)
        isolated = sorted(p for _, i in slices for p in i)
        if swept != sorted(packages):
            problems.append(f"{shards} shard(s): the sweep packages are not placed exactly once")
        if isolated != sorted(config):
            problems.append(f"{shards} shard(s): the isolated packages are not placed exactly once")

    sweep = sweep_command(config, [])
    sweep_skip = sweep[sweep.index("-skip") + 1] if "-skip" in sweep else None
    if sweep_skip is None:
        problems.append("the sweep command carries no -skip, so isolated tests would run twice")
    for package, names in config.items():
        universe = listed(package)
        missing = [n for n in names if n not in universe]
        if missing:
            problems.append(f"{package}: isolated names that no longer exist (they would run zero times): {missing}")
        sweep_run = selected(universe, skip_pattern=sweep_skip) if sweep_skip else set(universe)
        command = isolated_commands({package: names})[0]
        isolated_run = selected(universe, run_pattern=command[command.index("-run") + 1])
        both = sweep_run & isolated_run
        neither = set(universe) - sweep_run - isolated_run
        if both:
            problems.append(f"{package}: runs twice (sweep and isolated): {sorted(both)}")
        if neither:
            problems.append(f"{package}: runs zero times: {sorted(neither)}")
        if isolated_run != set(names):
            problems.append(f"{package}: isolated invocation selects {sorted(isolated_run)}, want {sorted(names)}")
        if sweep_run & set(names):
            problems.append(f"{package}: the sweep still runs {sorted(sweep_run & set(names))}")

    for name, directories in definitions([n for ns in config.values() for n in ns]).items():
        owners = {p for p, ns in config.items() if name in ns}
        if directories - owners:
            problems.append(f"{name} is also defined in {sorted(directories - owners)}; the sweep skip would hide it there")

    for package, name in margin_tests():
        if name not in config.get(package, []):
            problems.append(f"{package}: {name} calls the deadline-margin probe but is not isolated: the quiet sweep hides its margins and contends its caller budget")

    for problem in problems:
        print("race-split: " + problem, file=sys.stderr)
    if not problems:
        total = sum(len(ns) for ns in config.values())
        print(f"race-split: {total} isolated tests across {len(config)} package(s) run exactly once")
    return 1 if problems else 0


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    sub = parser.add_subparsers(dest="mode", required=True)
    for mode in ("run", "show"):
        p = sub.add_parser(mode)
        p.add_argument("--exclude", required=True, help="regexp of package import paths left out of the sweep")
        p.add_argument("--shard", type=int, default=1, help="1-based slice to run (default 1)")
        p.add_argument("--shards", type=int, default=1, help="number of slices (default 1)")
        if mode == "run":
            p.add_argument("--coverprofile", help="write a merged atomic coverage profile of the commands run")
        p.set_defaults(func=run)
    nr = sub.add_parser("norace")
    nr.add_argument("--coverprofile", help="write a merged atomic coverage profile of what it ran")
    nr.set_defaults(func=norace)
    sub.add_parser("check").set_defaults(func=check)
    args = parser.parse_args()
    return args.func(args)


if __name__ == "__main__":
    sys.exit(main())
