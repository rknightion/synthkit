#!/usr/bin/env -S uv run --script
# /// script
# requires-python = ">=3.15"
# dependencies = []
# ///
# SPDX-License-Identifier: AGPL-3.0-only
"""Merge Go coverage profiles into one.

Every input must use the same cover mode. A block that appears in several profiles (the same
package run by the race sweep and again by an isolated invocation) has its counts added, which
is what `go tool cover` and codecov-style merges do; "set" mode keeps the maximum (1 if any run hit it).

  covermerge.py -o coverage.out part1.out part2.out ...
"""

import argparse
import sys


def merge(paths):
    """Return (mode, {block: [statements, count]}) for the profiles in paths."""
    mode = None
    blocks = {}
    for path in paths:
        with open(path) as handle:
            lines = handle.read().splitlines()
        if not lines or not lines[0].startswith("mode: "):
            raise SystemExit(f"{path}: not a Go coverage profile (no 'mode:' header)")
        this = lines[0][len("mode: ") :]
        if mode is not None and this != mode:
            raise SystemExit(f"{path}: cover mode {this} differs from {mode}")
        mode = this
        for number, line in enumerate(lines[1:], 2):
            if not line:
                continue
            try:
                block, statements, count = line.rsplit(" ", 2)
                statements, count = int(statements), int(count)
            except ValueError:
                raise SystemExit(f"{path}:{number}: malformed profile line {line!r}")
            seen = blocks.get(block)
            if seen is None:
                blocks[block] = [statements, count]
            elif seen[0] != statements:
                raise SystemExit(
                    f"{path}:{number}: block {block} changed statement count ({seen[0]} vs {statements})"
                )
            elif mode == "set":
                seen[1] = max(seen[1], count)
            else:
                seen[1] += count
    return mode, blocks


def render(mode, blocks):
    return (
        "mode: " + mode + "\n" + "".join(f"{b} {s} {c}\n" for b, (s, c) in sorted(blocks.items()))
    )


def write_merged(output, paths):
    if not paths:
        raise SystemExit("covermerge: no input profiles")
    mode, blocks = merge(paths)
    with open(output, "w") as handle:
        handle.write(render(mode, blocks))
    return len(blocks)


def main():
    parser = argparse.ArgumentParser(
        description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter
    )
    parser.add_argument("-o", "--output", required=True)
    parser.add_argument("profiles", nargs="+")
    args = parser.parse_args()
    count = write_merged(args.output, args.profiles)
    print(f"covermerge: {count} blocks from {len(args.profiles)} profile(s) -> {args.output}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
