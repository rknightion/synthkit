#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-only
"""One-shot O6 diagnostic. Use Go's events; do not wrap the nested Go command."""

import argparse
import datetime as dt
import importlib.util
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time

PACKAGE = "github.com/rknightion/synthkit/charts/synthkit/tests"
TEST = "TestSMRenderedCLIUsesNamedState"
CASES = {f"{TEST}/lost-check-response={lost}" for lost in ("false", "true")}


def shard_plan(planning_cache):
    # Load the verified tree's planner, not a copy of the schedule or skip list.
    scripts = Path.cwd() / "scripts"
    sys.path.insert(0, str(scripts))
    spec = importlib.util.spec_from_file_location("race_split", scripts / "race_split.py")
    split = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(split)
    runtime_cache = os.environ["GOCACHE"]
    try:
        os.environ["GOCACHE"] = str(planning_cache)
        packages = split.module_packages(r"/internal/integration$")
        plan = split.build_commands(split.load_config(), packages, 3, 4, split.load_nocover())
    finally:
        os.environ["GOCACHE"] = runtime_cache
    sweep, covered = plan[0]
    prefix = PACKAGE.split("/charts/", 1)[0] + "/"
    skip = sweep[sweep.index("-skip") + 1]
    if (not covered or len(plan) != 2 or sweep.count(PACKAGE) != 1
            or sum(a.startswith(prefix) for a in sweep) != 78
            or any(PACKAGE in command for command, _ in plan[1:])
            or re.search(skip, TEST)):
        raise SystemExit("not the historical shard-3 selection")
    return split, plan


class ChartEvidence:
    def __init__(self):
        self.starts = []
        self.ends = []
        self.case_starts = []
        self.case_passes = []
        self.assertions = set()
        self.build_killed = False

    def event(self, raw):
        try:
            event = json.loads(raw)
        except json.JSONDecodeError:
            print("non-JSON Go output:", repr(raw.rstrip()))
            return
        action, name = event.get("Action"), event.get("Test", "")
        chart = event.get("Package") == PACKAGE and (name == TEST or name in CASES)
        if chart or (not name and action in {"pass", "fail", "skip", "build-fail"}):
            print(json.dumps(event))
        if not chart:
            return
        if name == TEST:
            if action == "run":
                self.starts.append(event)
            elif action in {"pass", "fail", "skip"}:
                self.ends.append(event)
            elif action == "output" and "build accepted CLI helper: signal: killed" in event["Output"]:
                self.build_killed = True
        elif action == "run":
            self.case_starts.append(event)
        elif action == "pass":
            self.case_passes.append(name)
        elif action == "output" and "rendered Job -> actual CLI parser -> accepted production CLI subprocess" in event["Output"]:
            self.assertions.add(name)

    def report(self):
        if len(self.starts) != 1 or len(self.ends) != 1:
            print(f"chart verdict=missing-or-duplicate starts={len(self.starts)} ends={len(self.ends)}")
            return False
        end = self.ends[0]
        starts = [case["Test"] for case in self.case_starts]
        passed_assertions = (
            sorted(starts) == sorted(CASES)
            and sorted(self.case_passes) == sorted(CASES)
            and self.assertions == CASES
        )
        print(f"chart verdict={end['Action']} test_elapsed_s={end.get('Elapsed')} "
              f"passed_both_assertions={passed_assertions} build_killed_signature={self.build_killed}")
        if self.case_starts:
            begin = dt.datetime.fromisoformat(self.starts[0]["Time"])
            first = dt.datetime.fromisoformat(self.case_starts[0]["Time"])
            interval = (first - begin).total_seconds()
            print(f"chart start_to_post_build_subtest_s={interval:.3f} (event proxy, not subprocess timing)")
            if interval < 0:
                return False
        elif self.build_killed:
            print("chart helper did not get to assertions; use parent test elapsed as failure proxy; kill sender unknown")
        return end["Action"] == "pass" and passed_assertions


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("arm", choices=["shard-3", "isolated"])
    parser.add_argument("planning_cache", type=Path)
    args = parser.parse_args()
    began = time.monotonic()
    split, plan = shard_plan(args.planning_cache)
    if args.arm == "isolated":
        plan = [(["go", "test", "-race", "-run", f"^{TEST}$", PACKAGE], True)]
    cache = Path(os.environ["GOCACHE"])
    if not cache.is_dir() or any(cache.iterdir()):
        raise SystemExit("measurement requires an existing empty build cache")
    print(f"arm={args.arm} build_cache=empty plan_wall_s={time.monotonic() - began:.3f}")
    observer = ChartEvidence()
    status = 0
    with tempfile.TemporaryDirectory(prefix="d9-cover-") as parts:
        commands, profiles = split.with_coverage(plan, parts)
        for number, command in enumerate(commands, 1):
            command[2:2] = ["-json", "-count=1"]
            print("command:", json.dumps(command))
            start = time.monotonic()
            with subprocess.Popen(command, text=True, stdout=subprocess.PIPE) as child:
                for line in child.stdout:
                    observer.event(line)
                code = child.wait()
            print(f"phase={number} exit={code} wall_s={time.monotonic() - start:.3f}")
            status = status or (128 - code if code < 0 else code)
        written = [str(p) for p in profiles if p.exists()]
        if written:
            split.covermerge.write_merged(Path(parts) / "merged.out", written)
        elif status == 0:
            raise SystemExit("successful command wrote no coverage profile")
    evidence_ok = observer.report()
    print(f"arm={args.arm} test_exit={status} evidence_pass={evidence_ok} wall_s={time.monotonic() - began:.3f}")
    # Never turn a red test into a green job. Missing/skipped assertions also fail.
    return status or (0 if evidence_ok else 1)


if __name__ == "__main__":
    sys.exit(main())
