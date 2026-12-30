#!/usr/bin/env -S uv run --script
# /// script
# requires-python = ">=3.15"
# dependencies = []
# ///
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
                     With --coverprofile (show takes it too) the race-nocover.txt
                     packages still run under -race, in their own invocations
                     without coverage: -race with atomic coverage pushes them past
                     go test's default 600 s timeout.
  norace             run the tests behind //go:build !race (the race tier cannot compile them) without -race
  plaincover         coverage of the race-nocover.txt packages without -race
  check              prove the split, and that `just race` calls this script and no !race test drops out
"""

import argparse
import os
import re
import subprocess
import sys
import tempfile
from itertools import pairwise
from pathlib import Path

import covermerge

ROOT = Path(__file__).resolve().parent.parent
CONFIG = Path(__file__).with_name("race-isolated.txt")
WEIGHTS = Path(__file__).with_name("race-weights.txt")
NOCOVER = Path(__file__).with_name("race-nocover.txt")
DEFAULT_WEIGHT = 5
# go test kills a test binary after 600 s by default, and no race invocation here
# overrides it. A recorded weight (the slowest hosted run of that invocation, see
# race-weights.txt) must stay below 75% of it: past that, a slower runner turns the
# margin into a "test timed out" failure.
DEFAULT_TIMEOUT = 600
HEADROOM_LIMIT = DEFAULT_TIMEOUT * 3 // 4
# go test runs this many packages at once on a hosted ubuntu-latest runner (4 vCPUs,
# -p defaults to GOMAXPROCS); only shard balancing uses it.
PARALLEL = 4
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


def load_nocover(path=NOCOVER):
    """Package directories, in file order, that the race tier runs without coverage."""
    packages = []
    for number, raw in enumerate(path.read_text().splitlines(), 1):
        line = raw.split("#", 1)[0].strip()
        if not line:
            continue
        fields = line.split()
        if len(fields) != 1:
            raise SystemExit(f"{path}:{number}: want '<package dir>', got {raw!r}")
        if fields[0] in packages:
            raise SystemExit(f"{path}:{number}: {fields[0]} is listed twice")
        if not any((ROOT / fields[0]).glob("*_test.go")):
            raise SystemExit(f"{path}:{number}: {fields[0]} has no test files")
        packages.append(fields[0])
    return packages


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
    return [
        ["go", "test", "-race", "-v", "-run", anchored(names), "./" + package]
        for package, names in config.items()
    ]


NO_RACE_BUILD = re.compile(r"^//go:build\b.*!race\b", re.MULTILINE)


def norace_tests():
    """{package dir: [Test names]} for every test file whose //go:build line excludes the race detector.

    -race never compiles these files, so the race tier cannot run them; `just cover-nonrace`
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
    out = subprocess.run(
        ["go", "list", "./..."], cwd=ROOT, check=True, capture_output=True, text=True
    ).stdout.split()
    return [p for p in out if not re.search(exclude, p)]


def weight_lines(path=WEIGHTS):
    """(package, seconds, isolated, race-only) per weight line; '#' starts a comment."""
    lines = []
    for number, raw in enumerate(path.read_text().splitlines(), 1):
        line = raw.split("#", 1)[0].strip()
        if not line:
            continue
        fields = line.split()
        flags = fields[2:]
        if (
            len(fields) < 2
            or not fields[1].isdigit()
            or len(set(flags)) != len(flags)
            or not set(flags) <= {"isolated", "race-only"}
        ):
            raise SystemExit(
                f"{path}:{number}: want '<package dir> <seconds> [isolated] "
                f"[race-only]', got {raw!r}"
            )
        entry = (fields[0], int(fields[1]), "isolated" in flags, "race-only" in flags)
        lines.append(entry)
    return lines


def load_weights(path=WEIGHTS):
    """Return ({package: seconds}, {package: isolated seconds})."""
    sweep, isolated = {}, {}
    for package, seconds, is_isolated, _ in weight_lines(path):
        (isolated if is_isolated else sweep)[package] = seconds
    return sweep, isolated


def sweep_cost(weights):
    """Modelled seconds of one go test invocation over packages of these weights."""
    return max(max(weights), sum(weights) / PARALLEL) if weights else 0


def plan(config, packages, shards, weights=None, nocover=()):
    """Split the work into shards: a list of (sweep packages, isolated package dirs).

    Longest-processing-time-first over the sweep packages and the isolated invocations,
    each placed on the shard whose modelled time it raises least, so the split is
    deterministic and balanced by the recorded weights. A shard's modelled time is its
    covered sweep (the longer of its slowest package and its total over PARALLEL) plus,
    one after another, each race-nocover package's own invocation (given nocover) and
    each isolated invocation. Every package and every isolated package directory lands
    in exactly one shard.
    """
    sweep_w, isolated_w = weights if weights is not None else load_weights()
    prefix = module_prefix(packages)
    held = {prefix + p for p in nocover}
    items = []
    for package in packages:
        weight = sweep_w.get(package[len(prefix) :], DEFAULT_WEIGHT)
        items.append((weight, "sweep", package))
    for package in config:
        items.append((isolated_w.get(package, DEFAULT_WEIGHT), "isolated", package))
    loads = [([], [], []) for _ in range(shards)]  # covered, race-nocover, isolated
    slices = [([], []) for _ in range(shards)]

    def lane(kind, name):
        return 2 if kind == "isolated" else 1 if name in held else 0

    def cost(load, extra=None):
        lanes = [list(w) for w in load]
        if extra is not None:
            lanes[extra[0]].append(extra[1])
        return sweep_cost(lanes[0]) + sum(lanes[1]) + sum(lanes[2])

    for weight, kind, name in sorted(items, key=lambda i: (-i[0], i[1], i[2])):
        extra = (lane(kind, name), weight)
        target = min(range(shards), key=lambda s: (cost(loads[s], extra), s))
        loads[target][extra[0]].append(weight)
        slices[target][0 if kind == "sweep" else 1].append(name)
    return slices


def module_prefix(packages):
    """The module path plus slash, taken from the shortest import path (the root package or its parent)."""
    if not packages:
        return ""
    module = subprocess.run(
        ["go", "list", "-m"], cwd=ROOT, check=True, capture_output=True, text=True
    ).stdout.strip()
    return module + "/"


def build_commands(config, packages, shard, shards, nocover=()):
    """(command, takes coverage) for this shard: sweeps, then isolated invocations.

    nocover (package directories) is given only for a coverage run: each of those sweep
    packages moves to a -race sweep of its own that takes no coverage, because sharing
    the runner slows them past the timeout, and their isolated invocations take none
    either. Without it the shard is one sweep plus the isolated invocations.
    """
    sweep_packages, isolated_packages = plan(config, packages, shards, nocover=nocover)[shard - 1]
    held = {module_prefix(packages) + p for p in nocover}
    covered = sorted(p for p in sweep_packages if p not in held)
    bare = sorted(p for p in sweep_packages if p in held)
    commands = []
    if covered:
        commands.append((sweep_command(config, covered), True))
    for package in bare:
        commands.append((sweep_command(config, [package]), False))
    for package in config:
        if package in isolated_packages:
            command = isolated_commands({package: config[package]})[0]
            commands.append((command, package not in nocover))
    return commands


def with_coverprofile(command, path):
    # -coverprofile defaults to -covermode=atomic under -race; say so to keep the profile mode explicit.
    return command[:2] + ["-covermode=atomic", "-coverprofile", str(path)] + command[2:]


def with_coverage(planned, directory):
    """Give each command that takes coverage a profile: (commands, profiles)."""
    commands, profiles = [], []
    for number, (command, covered) in enumerate(planned):
        if covered:
            profiles.append(Path(directory) / f"part{number}.out")
            command = with_coverprofile(command, profiles[-1])
        commands.append(command)
    return commands, profiles


def plaincover_commands(config, packages, coverprofile):
    """Every test of the race-nocover packages, with atomic coverage, without -race.

    Shaped like the race tier, so bound-sensitive tests never share the runner with
    another package: one sweep, skipping the isolated names, over the packages with no
    race-isolated.txt tests; then, for each package with some, a sweep of that package
    alone followed by its isolated names alone (-v). Profiles go to coverprofile.N.
    """
    shared = [p for p in packages if p not in config]
    commands = [sweep_command(config, ["./" + p for p in shared])] if shared else []
    for package in packages:
        if package in config:
            commands.append(sweep_command(config, ["./" + package]))
            commands.append(isolated_commands({package: config[package]})[0])
    for command in commands:
        command.remove("-race")
    return [
        c[:2] + ["-covermode=atomic", "-coverprofile", f"{coverprofile}.{n}"] + c[2:]
        for n, c in enumerate(commands)
    ]


def plaincover(args):
    packages = load_nocover()
    if not packages:
        print("race-split: no race-nocover packages")
        Path(args.coverprofile).write_text("mode: atomic\n")
        return 0
    commands = plaincover_commands(load_config(), packages, args.coverprofile)
    status = 0
    for command in commands:
        print("+ " + " ".join(command[:6]) + " ...", flush=True)
        code = subprocess.run(command, cwd=ROOT, check=False).returncode
        status = status or (128 - code if code < 0 else code)
    parts = [f"{args.coverprofile}.{n}" for n in range(len(commands))]
    written = [p for p in parts if os.path.exists(p)]
    if written:
        covermerge.write_merged(args.coverprofile, written)
    elif not status:
        raise SystemExit("race-split: plaincover wrote no coverage profile")
    for part in written:
        os.remove(part)
    return status


def run(args):
    config = load_config()
    if not 1 <= args.shard <= args.shards:
        raise SystemExit(f"--shard {args.shard} is outside 1..{args.shards}")
    nocover = load_nocover() if args.coverprofile else ()
    packages = module_packages(args.exclude)
    planned = build_commands(config, packages, args.shard, args.shards, nocover)
    plain = [c for c, _ in planned]
    if args.mode == "show":
        commands = with_coverage(planned, "$PARTS")[0] if args.coverprofile else plain
        for command in commands:
            print(" ".join(command))
        return 0
    parts = tempfile.TemporaryDirectory(prefix="race-cover-") if args.coverprofile else None
    commands, profiles = with_coverage(planned, parts.name) if parts else (plain, [])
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
        elif not profiles:
            # Every command here is a race-nocover one; plaincover covers them.
            Path(args.coverprofile).write_text("mode: atomic\n")
        elif not status:
            raise SystemExit("race-split: no coverage profile was written")
        parts.cleanup()
    return status


def selected(names, run_pattern=None, skip_pattern=None):
    """Apply go test's -run and -skip to top-level names (patterns are unanchored searches)."""
    return {
        n
        for n in names
        if (run_pattern is None or re.search(run_pattern, n))
        and (skip_pattern is None or not re.search(skip_pattern, n))
    }


def listed(package):
    # `go test -list` ignores -run and -skip, so it supplies the universe and the selection
    # is applied with the same patterns the recipe passes. Names are plain anchored
    # alternations, where Go (RE2) and Python regex semantics agree.
    out = subprocess.run(
        ["go", "test", "-list", ".*", "./" + package],
        cwd=ROOT,
        capture_output=True,
        text=True,
        check=False,
    )
    if out.returncode != 0:
        raise SystemExit(f"go test -list ./{package} failed:\n{out.stdout}{out.stderr}")
    return [
        line
        for line in out.stdout.splitlines()
        if re.match(r"^(Test|Benchmark|Example|Fuzz)\w*$", line)
    ]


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
            for begin, end in pairwise(starts):
                name = TEST_DEF.match(text, begin)
                if name and MARGIN_PROBE.search(text, begin, end):
                    found.append((os.path.relpath(directory, ROOT), name.group(1)))
    return found


def workflow_job(workflow_text, name):
    match = re.search(
        r"^  " + re.escape(name) + r":\n(.*?)(?=^  [a-z][a-z0-9-]*:\n|\Z)",
        workflow_text,
        re.MULTILINE | re.DOTALL,
    )
    return match.group(1) if match else None


def check(_args):
    config = load_config()
    problems = []
    workflow_text = (ROOT / ".github/workflows/ci.yml").read_text()

    # ./internal/integration stays out of -race (OOMs a 16 GB runner); `just cover-integration`
    # in the go job measures its coverage and uploads coverage-integration.out for `coverage`.
    integration_recipe = subprocess.run(
        ["just", "--show", "cover-integration"],
        cwd=ROOT,
        capture_output=True,
        text=True,
        check=False,
    ).stdout
    integration_profile = re.search(
        r"go test -covermode=atomic -coverprofile=(\S+) \./internal/integration",
        integration_recipe,
    )
    go_job = workflow_job(workflow_text, "go")
    if not integration_profile:
        problems.append(
            "the cover-integration recipe does not run ./internal/integration with -coverprofile, "
            "so integration coverage is dropped"
        )
    elif not go_job or not re.search(
        r"^\s*- run: just cover-integration\s*$", go_job, re.MULTILINE
    ):
        problems.append(
            "the ci.yml go job does not run `just cover-integration`, so ./internal/integration "
            "never runs in CI"
        )
    elif not re.search(
        r"^\s+(?:path:\s+)?" + re.escape(integration_profile.group(1)) + r"\s*$",
        go_job,
        re.MULTILINE,
    ):
        problems.append(
            f"the ci.yml go job does not upload {integration_profile.group(1)}, so the "
            "coverage job never merges ./internal/integration"
        )

    # Tests behind //go:build !race never compile under -race, so the sweep cannot run them. They
    # run without -race in CI: `just cover-nonrace` delegates to `norace`, the go-cover job runs
    # that recipe and uploads its profile, and every such test must be listed and selected by the
    # command `norace` builds.
    nonrace_recipe = subprocess.run(
        ["just", "--show", "cover-nonrace"],
        cwd=ROOT,
        capture_output=True,
        text=True,
        check=False,
    ).stdout
    go_cover_job = workflow_job(workflow_text, "go-cover")
    runs_nonrace = bool(
        go_cover_job and re.search(r"^\s*- run: just cover-nonrace\s*$", go_cover_job, re.MULTILINE)
    )
    tests = norace_tests()
    if tests:
        norace_profile = re.search(
            r"scripts/race_split\.py norace --coverprofile (\S+)", nonrace_recipe
        )
        if not norace_profile:
            problems.append(
                "the cover-nonrace recipe does not call scripts/race_split.py norace "
                "--coverprofile FILE, so !race tests never run in CI"
            )
        elif not runs_nonrace:
            problems.append(
                "the ci.yml go-cover job does not run `just cover-nonrace`, so !race tests "
                "never run in CI"
            )
        elif go_cover_job is None or not re.search(
            r"^\s+(?:path:\s+)?" + re.escape(norace_profile.group(1)) + r"\s*$",
            go_cover_job,
            re.MULTILINE,
        ):
            problems.append(
                f"the ci.yml go-cover job does not upload {norace_profile.group(1)}, so the "
                "coverage job never merges !race tests"
            )
        for package, names in tests.items():
            universe = listed(package)
            command = norace_commands({package: names})[0]
            chosen = selected(universe, run_pattern=command[command.index("-run") + 1])
            missing = sorted(set(names) - set(universe))
            if missing:
                problems.append(
                    f"{package}: !race tests that a plain go test does not list: {missing}"
                )
            if not set(names) <= chosen:
                problems.append(
                    f"{package}: the norace command skips {sorted(set(names) - chosen)}"
                )

    # race-nocover.txt packages take no coverage in the race tier (a coverage run only),
    # so their coverage must come from `plaincover`, run without -race by the
    # cover-nonrace recipe in the go-cover job, whose artifact must carry that profile to
    # the coverage job.
    nocover = load_nocover()
    packages = module_packages("/internal/integration$")
    prefix = module_prefix(packages)
    if nocover:
        profile = re.search(
            r"scripts/race_split\.py plaincover --coverprofile (\S+)", nonrace_recipe
        )
        if not profile:
            problems.append(
                "the cover-nonrace recipe does not call scripts/race_split.py "
                "plaincover --coverprofile FILE, so the race-nocover packages lose "
                "their coverage"
            )
        elif not runs_nonrace:
            problems.append(
                "the ci.yml go-cover job does not run `just cover-nonrace`, so the "
                "race-nocover packages lose their coverage"
            )
        elif go_cover_job is None or not re.search(
            r"^\s+(?:path:\s+)?" + re.escape(profile.group(1)) + r"\s*$",
            go_cover_job,
            re.MULTILINE,
        ):
            problems.append(
                f"the ci.yml go-cover job does not upload {profile.group(1)}, so the "
                "coverage job never merges the race-nocover packages"
            )

    coverage_job = workflow_job(workflow_text, "coverage")
    coverage_needs = (
        re.search(r"^\s+needs:\s*\[([^\]]+)\]\s*$", coverage_job, re.MULTILINE)
        if coverage_job
        else None
    )
    coverage_deps = (
        {item.strip() for item in coverage_needs.group(1).split(",")} if coverage_needs else set()
    )
    if not {"go", "go-cover", "go-race"} <= coverage_deps:
        problems.append(
            "the ci.yml coverage job must need go, go-cover and go-race so every split "
            "coverage profile is merged"
        )
    for package in nocover:
        if prefix + package not in packages:
            problems.append(
                f"{package}: listed in race-nocover.txt but not a package of the race "
                "tier, so it never runs under -race"
            )
        if package in tests:
            problems.append(
                f"{package}: race-nocover.txt package with //go:build !race tests, "
                "which norace and plaincover would both run"
            )
    # plaincover must run every test of each race-nocover package exactly once, and its
    # isolated names only in their own invocation.
    plain = plaincover_commands(config, nocover, "x")
    for command in plain:
        if "-race" in command or "-coverprofile" not in command:
            problems.append(f"plaincover runs {' '.join(command[:6])} ...")
    for package in nocover:
        universe = set(listed(package))
        swept, alone, sweeps = set(), set(), []
        for command in plain:
            if "./" + package not in command:
                continue
            if "-run" in command:
                pattern = command[command.index("-run") + 1]
                alone |= selected(universe, run_pattern=pattern)
                continue
            sweeps.append(command)
            skip = command[command.index("-skip") + 1] if "-skip" in command else None
            swept |= selected(universe, skip_pattern=skip) if skip else universe
        if len(sweeps) != 1 or swept & alone or universe - swept - alone:
            problems.append(
                f"{package}: plaincover sweeps it {len(sweeps)} times, runs "
                f"{sorted(swept & alone)} twice and {sorted(universe - swept - alone)} "
                "never"
            )
        if package in config and any(len(c) - c.index("-skip") != 3 for c in sweeps):
            problems.append(
                f"{package}: plaincover sweeps it beside other packages, but it has "
                "bound-sensitive race-isolated.txt tests"
            )
        if alone != set(config.get(package, [])):
            problems.append(
                f"{package}: plaincover runs {sorted(alone)} alone, want its "
                "race-isolated.txt names"
            )

    recipe = subprocess.run(
        ["just", "--show", "race"], cwd=ROOT, capture_output=True, text=True, check=False
    )
    if recipe.returncode != 0:
        problems.append(f"just --show race failed: {recipe.stderr.strip()}")
    else:
        if "scripts/race_split.py run" not in recipe.stdout:
            problems.append(
                "the race recipe does not call scripts/race_split.py run, so nothing is split"
            )
        if "/internal/integration$" not in recipe.stdout:
            problems.append("the race recipe no longer excludes /internal/integration")
        if re.search(r"^\s*go test", recipe.stdout, re.MULTILINE):
            problems.append(
                "the race recipe runs go test itself instead of delegating to the split"
            )

    cover_recipe = subprocess.run(
        ["just", "--show", "race-cover"], cwd=ROOT, capture_output=True, text=True, check=False
    )
    if cover_recipe.returncode != 0:
        problems.append(f"just --show race-cover failed: {cover_recipe.stderr.strip()}")
    else:
        if (
            "scripts/race_split.py run" not in cover_recipe.stdout
            or "--coverprofile" not in cover_recipe.stdout
        ):
            problems.append(
                "the race-cover recipe does not call scripts/race_split.py run --coverprofile"
            )
        if "/internal/integration$" not in cover_recipe.stdout:
            problems.append("the race-cover recipe no longer excludes /internal/integration")
        if re.search(r"^\s*go test", cover_recipe.stdout, re.MULTILINE):
            problems.append(
                "the race-cover recipe runs go test itself instead of delegating to the split"
            )

    # CI runs the race tier with coverage through `just race-cover`, sharded: the shard matrix must
    # cover 1..N exactly, because a missing shard silently drops its packages from the race tier.
    workflow = (ROOT / ".github/workflows/ci.yml").read_text()
    runs = re.findall(
        r"^\s*- run: just race-cover (\$\{\{ [^}]+\}\}) (\$\{\{ [^}]+\}\})\s*$",
        workflow,
        re.MULTILINE,
    )
    if len(runs) != 1:
        problems.append(
            ".github/workflows/ci.yml must run the race tier once, through `just race-cover <shard> <shards>` (positional: just reads `shard=1` after a recipe name as the value of the first parameter)"
        )
    else:
        matrix = re.search(r"^\s*shard: \[([0-9, ]+)\]\s*$", workflow, re.MULTILINE)
        shards = sorted(int(s) for s in matrix.group(1).split(",")) if matrix else []
        total = re.search(r"^\s*SHARDS: '?(\d+)'?\s*$", workflow, re.MULTILINE)
        if not matrix or not total or shards != list(range(1, int(total.group(1)) + 1)):
            problems.append("the ci.yml race-cover shard matrix is not exactly 1..SHARDS")
        if (runs[0][0], runs[0][1]) != ("${{ matrix.shard }}", "${{ env.SHARDS }}"):
            problems.append(
                "ci.yml race-cover must pass ${{ matrix.shard }} ${{ env.SHARDS }} positionally"
            )

    # Every shard count from 1 to 6 must place every package and every isolated package
    # exactly once, and the coverage run's commands must run each of them once under
    # -race, with coverage exactly when the package is not in race-nocover.txt.
    for shards in range(1, 7):
        slices = plan(config, packages, shards, nocover=nocover)
        swept = sorted(p for s, _ in slices for p in s)
        isolated = sorted(p for _, i in slices for p in i)
        if swept != sorted(packages):
            problems.append(f"{shards} shard(s): the sweep packages are not placed exactly once")
        if isolated != sorted(config):
            problems.append(f"{shards} shard(s): the isolated packages are not placed exactly once")
        runs = {}
        for shard in range(1, shards + 1):
            for command, covered in build_commands(config, packages, shard, shards, nocover):
                if "-race" not in command:
                    problems.append(
                        f"{shards} shard(s): a coverage-run command has no -race: "
                        + " ".join(command[:4])
                    )
                kind = "isolated" if "-run" in command else "sweep"
                targets = [a for a in command if a.startswith((prefix, "./"))]
                if not covered and kind == "sweep" and len(targets) != 1:
                    shared = [t[len(prefix) :] for t in targets]
                    problems.append(
                        f"{shards} shard(s): race-nocover packages {shared} share one "
                        "-race invocation; each needs its own (sharing the runner took "
                        "internal/workload/app past the 600 s timeout)"
                    )
                for target in command:
                    if target.startswith(prefix):
                        name = target[len(prefix) :]
                    elif target.startswith("./"):
                        name = target[2:]
                    else:
                        continue
                    runs.setdefault((kind, name), []).append(covered)
        want = {("sweep", p[len(prefix) :]) for p in packages}
        want |= {("isolated", p) for p in config}
        if set(runs) != want:
            problems.append(
                f"{shards} shard(s): the coverage run does not reach exactly the race "
                f"tier: missing {sorted(want - set(runs))}, "
                f"extra {sorted(set(runs) - want)}"
            )
        for (kind, package), flags in sorted(runs.items()):
            if len(flags) != 1:
                problems.append(
                    f"{shards} shard(s): {package} ({kind}) runs {len(flags)} times "
                    "in the coverage run"
                )
            elif flags[0] == (package in nocover):
                state = "takes" if flags[0] else "lacks"
                problems.append(
                    f"{shards} shard(s): {package} ({kind}) {state} coverage under "
                    "-race, against race-nocover.txt"
                )

    # Headroom: every recorded weight is the slowest hosted run of that invocation
    # (race with coverage, or race alone for a race-nocover package), and must stay
    # under HEADROOM_LIMIT.
    sweep_w, isolated_w = load_weights()
    race_only = {(p, i) for p, _, i, r in weight_lines() if r}
    limit = f"at or past {HEADROOM_LIMIT} s (75% of go test's default {DEFAULT_TIMEOUT} s timeout)"
    for kind, weights in (("sweep", sweep_w), ("isolated", isolated_w)):
        for package, seconds in sorted(weights.items()):
            if seconds < HEADROOM_LIMIT:
                continue
            if package in nocover:
                problems.append(
                    f"{package}: its race-only {kind} run is recorded at {seconds} s, "
                    f"{limit}; split the package or isolate its slowest tests"
                )
            else:
                problems.append(
                    f"{package}: its race-with-coverage {kind} run is recorded at "
                    f"{seconds} s, {limit}; list it in race-nocover.txt with its "
                    "race-only seconds"
                )
    # A race-nocover package records its race-only seconds, marked race-only, for its
    # sweep and for its isolated invocation when it has one; any other package records
    # its race-with-coverage seconds. Dropping a package from race-nocover.txt without
    # recording its race-with-coverage seconds therefore fails here.
    for package in nocover:
        wanted = [False, True] if package in config else [False]
        if any((package, i) not in race_only for i in wanted):
            problems.append(
                f"{package}: race-nocover.txt package without its race-only seconds "
                "in race-weights.txt (a sweep line, and an isolated line when it has "
                "isolated tests, each marked race-only), so its headroom is unchecked"
            )
    for package, is_isolated in sorted(race_only):
        if package not in nocover:
            kind = "isolated" if is_isolated else "sweep"
            problems.append(
                f"{package}: its {kind} weight is marked race-only, but the package "
                "takes coverage under -race; record its race-with-coverage seconds "
                "or list it in race-nocover.txt"
            )

    sweep = sweep_command(config, [])
    sweep_skip = sweep[sweep.index("-skip") + 1] if "-skip" in sweep else None
    if sweep_skip is None:
        problems.append("the sweep command carries no -skip, so isolated tests would run twice")
    for package, names in config.items():
        universe = listed(package)
        missing = [n for n in names if n not in universe]
        if missing:
            problems.append(
                f"{package}: isolated names that no longer exist (they would run zero times): {missing}"
            )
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
            problems.append(
                f"{package}: isolated invocation selects {sorted(isolated_run)}, want {sorted(names)}"
            )
        if sweep_run & set(names):
            problems.append(f"{package}: the sweep still runs {sorted(sweep_run & set(names))}")

    for name, directories in definitions([n for ns in config.values() for n in ns]).items():
        owners = {p for p, ns in config.items() if name in ns}
        if directories - owners:
            problems.append(
                f"{name} is also defined in {sorted(directories - owners)}; the sweep skip would hide it there"
            )

    for package, name in margin_tests():
        if name not in config.get(package, []):
            problems.append(
                f"{package}: {name} calls the deadline-margin probe but is not isolated: the quiet sweep hides its margins and contends its caller budget"
            )

    for problem in problems:
        print("race-split: " + problem, file=sys.stderr)
    if not problems:
        total = sum(len(ns) for ns in config.values())
        print(
            f"race-split: {total} isolated tests across {len(config)} package(s) run exactly once"
        )
        print(
            f"race-split: {len(nocover)} race-nocover package(s) run once under -race "
            f"without coverage, plaincover covers them; every weight is under "
            f"{HEADROOM_LIMIT} s"
        )
    return 1 if problems else 0


def main():
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    sub = parser.add_subparsers(dest="mode", required=True)
    for mode in ("run", "show"):
        p = sub.add_parser(mode)
        p.add_argument(
            "--exclude", required=True, help="regexp of package import paths left out of the sweep"
        )
        p.add_argument("--shard", type=int, default=1, help="1-based slice to run (default 1)")
        p.add_argument("--shards", type=int, default=1, help="number of slices (default 1)")
        p.add_argument(
            "--coverprofile",
            help="write a merged atomic coverage profile of the commands run",
        )
        p.set_defaults(func=run)
    nr = sub.add_parser("norace")
    nr.add_argument("--coverprofile", help="write a merged atomic coverage profile of what it ran")
    nr.set_defaults(func=norace)
    pc = sub.add_parser("plaincover")
    pc.add_argument("--coverprofile", required=True, help="atomic coverage profile")
    pc.set_defaults(func=plaincover)
    sub.add_parser("check").set_defaults(func=check)
    args = parser.parse_args()
    return args.func(args)


if __name__ == "__main__":
    sys.exit(main())
